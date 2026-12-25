package main

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
)

// REP-2, INV-3/5. The disposable core-services fixture starts this check
// with an empty snapshot store. Exercise the real restricted login.
func testExportStorage(t *testing.T, owner *sql.DB) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) { t.Helper(); coreCheck(t, err) }
	exec := func(stmt string, args ...any) {
		t.Helper()
		_, err := owner.ExecContext(ctx, stmt, args...)
		check(err)
	}
	cfg, err := coreDBConfig(coreFixtureDSN+"v2_report_export", "v2_report_export")
	check(err)
	cfg.RuntimeParams["application_name"] = "export-storage-fixture"
	db := newCorePool(cfg, "report-exports", coreDomainPool)
	defer db.Close()
	if !db.ready(ctx) {
		t.Fatal("restricted export pool unavailable")
	}
	for _, stmt := range []string{
		"SELECT * FROM v2_exports.slots", "SELECT payload FROM v2_exports.snapshots",
		"SELECT * FROM v2_exports.audit", "SELECT digest FROM v2_history.events",
		"SELECT * FROM v2_identity.sessions", "DELETE FROM v2_exports.slots",
	} {
		if _, err := db.ExecContext(ctx, stmt); err == nil {
			t.Fatalf("unexpected access to %s", stmt)
		}
	}
	// One synthetic analyst per tenant with multiple independent sessions.
	var analysts [9]identity.Session
	hash := func(i int) [32]byte { return sha256.Sum256([]byte(fmt.Sprintf("synthetic-%d", i))) }
	for i := range analysts {
		s := &analysts[i]
		s.Role = "reporting"
		check(owner.QueryRowContext(ctx, `INSERT INTO v2_identity.tenants(slug,name,provision_digest)
   VALUES($1,'Export fixture',decode('00','hex')) RETURNING id`, fmt.Sprintf("export-%d", i)).Scan(&s.TenantID))
		check(owner.QueryRowContext(ctx, `INSERT INTO v2_identity.users(tenant_id,email,display_name,role,salt,password_hash)
   VALUES($1,'exports@fixture.invalid','Reporting','reporting',decode('00','hex'),decode('00','hex')) RETURNING id`, s.TenantID).Scan(&s.UserID))
		for j := range 9 {
			fingerprint := hash(j)
			exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
    VALUES($1,$2,$3,now()+interval '1 hour')`, s.TenantID, s.UserID, fingerprint[:])
		}
	}
	ticket, next := hash(100), hash(101)
	content := []byte("Scoped test CSV")
	issue := func(tenant, index int) error {
		return issueExport(ctx, db.DB, analysts[tenant], hash(index), ticket, content)
	}
	for j := range 7 {
		check(issue(0, j))
	}
	// At the boundary two requests for different sessions must share one slot.
	outcomes := make(chan error, 2)
	for _, i := range []int{7, 8} {
		go func() { outcomes <- issue(0, i) }()
	}
	a, b := <-outcomes, <-outcomes
	if !(a == nil && errors.Is(b, errExportCapacity) || b == nil && errors.Is(a, errExportCapacity)) {
		t.Fatalf("tenant quota race returned %v and %v", a, b)
	}
	for i := 1; i < 8; i++ {
		for j := range 8 {
			check(issue(i, j))
		}
	}
	if !errors.Is(issue(8, 0), errExportCapacity) {
		t.Fatal("ninth tenant exceeded global capacity")
	}
	// A replacement consumes no additional slot, even at both quotas.
	s := analysts[0]
	check(issueExport(ctx, db.DB, s, hash(0), next, content))
	if issueExport(ctx, db.DB, s, hash(0), ticket, make([]byte, (256<<10)+1)) == nil {
		t.Fatal("oversized replacement accepted")
	}
	if data, err := claimExport(ctx, db.DB, s, hash(0), ticket); !errors.Is(err, operations.ErrNotFound) || data != nil {
		t.Fatal("superseded ticket accepted")
	}
	// Simulate an audit sink rejecting delivery. The delete must roll back.
	exec("ALTER TABLE v2_exports.audit ADD CONSTRAINT reject_claim CHECK(action<>'claim') NOT VALID")
	data, claimErr := claimExport(ctx, db.DB, s, hash(0), next)
	exec("ALTER TABLE v2_exports.audit DROP CONSTRAINT reject_claim")
	if claimErr == nil || data != nil {
		t.Fatal("claim released data before audit committed")
	}
	data, err = claimExport(ctx, db.DB, s, hash(0), next)
	check(err)
	if !bytes.Equal(data, content) {
		t.Fatal("audit failure lost the original snapshot")
	}
	check(issue(8, 0))

	// The session deadline wins over the one-minute limit. Even a request
	// authenticated before a role change must now be rejected by the store.
	short := hash(0)
	exec("UPDATE v2_identity.sessions SET expires_at=now()+interval '30 seconds' WHERE tenant_id=$1 AND token_hash=$2", s.TenantID, short[:])
	exec("UPDATE v2_identity.users SET role='agent' WHERE tenant_id=$1", s.TenantID)
	if !errors.Is(issue(0, 0), identity.ErrSession) {
		t.Fatal("stale reporting role authorized a write")
	}
	exec("UPDATE v2_identity.users SET role='reporting' WHERE tenant_id=$1", s.TenantID)
	// Release one slot first so issuance can reach its commit boundary.
	_, err = claimExport(ctx, db.DB, analysts[8], short, ticket)
	check(err)
	check(issue(0, 0))
	var capped bool
	check(owner.QueryRowContext(ctx, `SELECT s.expires_at=i.expires_at
		FROM v2_exports.slots s JOIN v2_identity.sessions i ON i.tenant_id=s.tenant_id AND i.token_hash=s.session_hash
		WHERE s.tenant_id=$1 AND s.session_hash=$2`, s.TenantID, short[:]).Scan(&capped))
	if !capped {
		t.Fatal("snapshot outlives session")
	}

	// Hold each revocation open until the concurrent claim waits in SQL.
	key := hash(1)
	raceRevocation := func(statement string, args ...any) {
		t.Helper()
		tx, err := owner.BeginTx(ctx, nil)
		check(err)
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, statement, args...)
		check(err)
		go func() {
			_, err := claimExport(ctx, db.DB, s, key, ticket)
			outcomes <- err
		}()
		until := time.Now().Add(800 * time.Millisecond)
		for {
			var waiting bool
			check(owner.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE
				application_name='export-storage-fixture' AND wait_event_type='Lock' AND query LIKE '%v2_exports.claim%')`).Scan(&waiting))
			if waiting {
				break
			}
			if time.Now().After(until) {
				t.Fatal("claim did not wait for revocation")
			}
			time.Sleep(5 * time.Millisecond)
		}
		check(tx.Commit())
		if !errors.Is(<-outcomes, identity.ErrSession) || !errors.Is(issue(0, 1), identity.ErrSession) {
			t.Fatal("revoked session retained export access")
		}
	}
	raceRevocation("UPDATE v2_identity.users SET active=false WHERE tenant_id=$1", s.TenantID)
	exec("UPDATE v2_identity.users SET active=true WHERE tenant_id=$1", s.TenantID)
	raceRevocation("DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2", s.TenantID, key[:])
	var count int
	check(owner.QueryRowContext(ctx, "SELECT count(*) FROM v2_exports.snapshots WHERE tenant_id=$1 AND session_hash=$2", s.TenantID, key[:]).Scan(&count))
	if count != 0 {
		t.Fatal("logout left a snapshot")
	}

	// Force expiry without waiting a minute. Sweeping must include suspended
	// tenants while leaving a different tenant's current download untouched.
	exec("UPDATE v2_identity.tenants SET active=false WHERE id=$1", s.TenantID)
	if _, err = claimExport(ctx, db.DB, s, hash(2), ticket); !errors.Is(err, identity.ErrSession) {
		t.Fatal("suspended tenant retained export access")
	}
	exec("UPDATE v2_exports.slots SET expires_at=now()-interval '1 second' WHERE tenant_id=$1", s.TenantID)
	_, err = db.ExecContext(ctx, "SELECT v2_exports.sweep()")
	check(err)
	check(owner.QueryRowContext(ctx, "SELECT count(*) FROM v2_exports.snapshots WHERE tenant_id=$1", s.TenantID).Scan(&count))
	if count != 0 {
		t.Fatal("suspended tenant missed expiry cleanup")
	}
	_, err = claimExport(ctx, db.DB, analysts[1], hash(0), ticket)
	check(err)
	purge := func(s identity.Session) error {
		return tenantTx(ctx, owner, s.TenantID, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "SELECT v2_exports.purge_tenant($1)", s.TenantID)
			return err
		})
	}
	if purge(analysts[1]) == nil {
		t.Fatal("purged an active tenant")
	}
	for _, s := range analysts {
		exec("UPDATE v2_identity.tenants SET active=false WHERE id=$1", s.TenantID)
		check(purge(s))
		exec("DELETE FROM v2_identity.users WHERE tenant_id=$1", s.TenantID)
		exec("DELETE FROM v2_identity.tenants WHERE id=$1", s.TenantID)
	}
	check(owner.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM v2_exports.slots)
  +(SELECT count(*) FROM v2_exports.snapshots)+(SELECT count(*) FROM v2_exports.audit)`).Scan(&count))
	if count != 0 {
		t.Fatal("export purge left records")
	}
	t.Log("REP-2 INV-3/5 export quotas, logout race, atomic audit, cleanup and purge passed")
}
