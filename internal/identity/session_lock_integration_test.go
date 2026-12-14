package identity

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestAgentSessionLockPostgres(t *testing.T) {
	dsn := os.Getenv("V2_IDENTITY_SESSION_TEST_DSN")
	if dsn == "" {
		t.Skip("set V2_IDENTITY_SESSION_TEST_DSN to a migrated disposable V2 QA database")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("could not open disposable V2 QA database")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var database string
	if err := db.QueryRowContext(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		t.Fatal("could not identify disposable V2 QA database")
	}
	if !regexp.MustCompile(`^ppv2_[a-z0-9_]*qa[a-z0-9_]*$`).MatchString(database) {
		t.Fatal("session lock fixture requires a database named ppv2_...qa...")
	}
	fixture := sessionLockFixture{db: db, ctx: ctx}
	if err := db.QueryRowContext(ctx, `INSERT INTO v2_identity.tenants (slug,name,provision_digest)
		VALUES ('session-lock-' || gen_random_uuid(), 'Session lock QA', decode('00','hex')) RETURNING id`).Scan(&fixture.tenant); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		role string
		id   *string
	}{{"agent", &fixture.agent}, {"agent", &fixture.otherAgent}, {"admin", &fixture.admin}} {
		if err := db.QueryRowContext(ctx, `INSERT INTO v2_identity.users (tenant_id,email,display_name,role,salt,password_hash)
			VALUES ($1,gen_random_uuid() || '@example.invalid','Session lock QA',$2,decode('00','hex'),decode('00','hex')) RETURNING id`, fixture.tenant, entry.role).Scan(entry.id); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("validation and grants", func(t *testing.T) {
		fingerprint := fixture.insertSession(t, fixture.agent)
		adminFingerprint := fixture.insertSession(t, fixture.admin)
		routing, _ := fixture.begin(t, "SET LOCAL ROLE v2_routing")
		for _, c := range []struct {
			tenant, actor string
			fingerprint   []byte
		}{
			{fixture.tenant, fixture.otherAgent, fingerprint},
			{"00000000-0000-4000-8000-000000000001", fixture.agent, fingerprint},
			{fixture.tenant, fixture.agent, make([]byte, 32)},
			{fixture.tenant, fixture.agent, []byte{1}},
			{fixture.tenant, fixture.agent, nil},
			{fixture.tenant, fixture.admin, adminFingerprint},
		} {
			assertSessionLock(t, fixture.lock(routing, c.tenant, c.actor, c.fingerprint), false)
		}
		assertSessionLock(t, fixture.lock(routing, fixture.tenant, fixture.agent, fingerprint), true)
		var allowed, public bool
		if err := routing.QueryRowContext(ctx, `SELECT has_function_privilege(current_user, p.oid, 'EXECUTE'), EXISTS (
			SELECT FROM aclexplode(coalesce(p.proacl, acldefault('f',p.proowner))) AS acl
			WHERE acl.grantee=0 AND acl.privilege_type='EXECUTE')
			FROM pg_proc AS p WHERE p.oid='v2_identity.lock_agent_session(uuid,uuid,bytea)'::regprocedure`).Scan(&allowed, &public); err != nil {
			t.Fatal(err)
		}
		if !allowed || public {
			t.Fatalf("unexpected execute permissions: routing=%t PUBLIC=%t", allowed, public)
		}
		_, err := routing.ExecContext(ctx, `SELECT token_hash FROM v2_identity.sessions`)
		assertSessionPGCode(t, err, "42501")
	})

	t.Run("callback start then logout", func(t *testing.T) {
		first := fixture.insertSession(t, fixture.agent)
		second := fixture.insertSession(t, fixture.agent)
		start, startPID := fixture.begin(t, "SET LOCAL ROLE v2_routing")
		assertSessionLock(t, fixture.lock(start, fixture.tenant, fixture.agent, first), true)

		logout, logoutPID := fixture.begin(t, "SET LOCAL ROLE v2_identity")
		deleted := make(chan error, 1)
		go func() { deleted <- fixture.logout(logout, first) }()
		fixture.waitBlocked(t, logoutPID, startPID)

		other, _ := fixture.begin(t, "SET LOCAL ROLE v2_identity")
		if _, err := other.ExecContext(ctx, `SET LOCAL lock_timeout='500ms'`); err != nil {
			t.Fatal(err)
		}
		if err := fixture.logout(other, second); err != nil {
			t.Fatalf("independent session logout: %v", err)
		}
		commitSessionLock(t, other)
		commitSessionLock(t, start)
		select {
		case err := <-deleted:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		commitSessionLock(t, logout)
		routing, _ := fixture.begin(t, "SET LOCAL ROLE v2_routing")
		assertSessionLock(t, fixture.lock(routing, fixture.tenant, fixture.agent, first), false)
	})

	t.Run("logout then callback start", func(t *testing.T) {
		fingerprint := fixture.insertSession(t, fixture.agent)
		logout, logoutPID := fixture.begin(t, "SET LOCAL ROLE v2_identity")
		if err := fixture.logout(logout, fingerprint); err != nil {
			t.Fatal(err)
		}
		routing, routingPID := fixture.begin(t, "SET LOCAL ROLE v2_routing")
		result := fixture.lockAsync(routing, fingerprint)
		fixture.waitBlocked(t, routingPID, logoutPID)
		commitSessionLock(t, logout)
		assertSessionLock(t, fixture.awaitLock(t, result), false)
	})

	t.Run("expiry while waiting", func(t *testing.T) {
		fingerprint := fixture.insertSession(t, fixture.agent)
		writer, writerPID := fixture.begin(t, "")
		routing, routingPID := fixture.begin(t, "SET LOCAL ROLE v2_routing")
		if _, err := writer.ExecContext(ctx, `SELECT FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2 FOR UPDATE`, fixture.tenant, fingerprint); err != nil {
			t.Fatal(err)
		}
		var expiry time.Time
		if err := writer.QueryRowContext(ctx, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()+interval '150ms'
			WHERE tenant_id=$1 AND token_hash=$2 RETURNING expires_at`, fixture.tenant, fingerprint).Scan(&expiry); err != nil {
			t.Fatal(err)
		}
		result := fixture.lockAsync(routing, fingerprint)
		blockedAt := fixture.waitBlocked(t, routingPID, writerPID)
		if !blockedAt.Before(expiry) {
			t.Fatal("routing session lock was not witnessed waiting before expiry")
		}
		if _, err := db.ExecContext(ctx, `SELECT pg_sleep_until($1)`, expiry); err != nil {
			t.Fatal(err)
		}
		commitSessionLock(t, writer)
		assertSessionLock(t, fixture.awaitLock(t, result), false)
	})

	t.Run("bounded lock timeout", func(t *testing.T) {
		fingerprint := fixture.insertSession(t, fixture.agent)
		logout, logoutPID := fixture.begin(t, "SET LOCAL ROLE v2_identity")
		if err := fixture.logout(logout, fingerprint); err != nil {
			t.Fatal(err)
		}
		routing, routingPID := fixture.begin(t, "SET LOCAL ROLE v2_routing")
		started := time.Now()
		result := fixture.lockAsync(routing, fingerprint)
		fixture.waitBlocked(t, routingPID, logoutPID)
		assertSessionPGCode(t, fixture.awaitLock(t, result).err, "55P03")
		if elapsed := time.Since(started); elapsed < 200*time.Millisecond || elapsed > 2*time.Second {
			t.Fatalf("unexpected session lock timeout duration: %v", elapsed)
		}
	})
}

type sessionLockFixture struct {
	db                        *sql.DB
	ctx                       context.Context
	tenant, agent, otherAgent string
	admin                     string
}

type sessionLockResult struct {
	locked bool
	err    error
}

func (f sessionLockFixture) insertSession(t *testing.T, user string) []byte {
	t.Helper()
	fingerprint := make([]byte, 32)
	if _, err := rand.Read(fingerprint); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(f.ctx, `INSERT INTO v2_identity.sessions (tenant_id, token_hash, user_id, expires_at)
		VALUES ($1,$2,$3,clock_timestamp()+interval '1 hour')`, f.tenant, fingerprint, user); err != nil {
		t.Fatal(err)
	}
	return fingerprint
}

func (f sessionLockFixture) begin(t *testing.T, setRole string) (*sql.Tx, int) {
	t.Helper()
	tx, err := f.db.BeginTx(f.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if setRole != "" {
		if _, err := tx.ExecContext(f.ctx, setRole); err != nil {
			t.Fatal(err)
		}
	}
	var pid int
	if err := tx.QueryRowContext(f.ctx, `SELECT pg_backend_pid(), set_config('app.current_tenant',$1,true)`, f.tenant).Scan(&pid, new(string)); err != nil {
		t.Fatal(err)
	}
	return tx, pid
}

func (f sessionLockFixture) logout(tx *sql.Tx, fingerprint []byte) error {
	_, err := tx.ExecContext(f.ctx, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, fingerprint)
	return err
}

func (f sessionLockFixture) lock(tx *sql.Tx, tenant, actor string, fingerprint []byte) sessionLockResult {
	var result sessionLockResult
	result.err = tx.QueryRowContext(f.ctx, `SELECT v2_identity.lock_agent_session($1,$2,$3)`, tenant, actor, fingerprint).Scan(&result.locked)
	return result
}

func (f sessionLockFixture) lockAsync(tx *sql.Tx, fingerprint []byte) <-chan sessionLockResult {
	result := make(chan sessionLockResult, 1)
	go func() { result <- f.lock(tx, f.tenant, f.agent, fingerprint) }()
	return result
}

func (f sessionLockFixture) awaitLock(t *testing.T, result <-chan sessionLockResult) sessionLockResult {
	t.Helper()
	select {
	case outcome := <-result:
		return outcome
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
		return sessionLockResult{}
	}
}

func (f sessionLockFixture) waitBlocked(t *testing.T, waiter, blocker int) time.Time {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 600*time.Millisecond)
	defer cancel()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		var blocked bool
		var observedAt time.Time
		if err := f.db.QueryRowContext(ctx, `SELECT pg_blocking_pids($1) @> ARRAY[$2]::integer[], clock_timestamp()`, waiter, blocker).Scan(&blocked, &observedAt); err != nil {
			t.Fatalf("witness session row lock: %v", err)
		}
		if blocked {
			return observedAt
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiter %d never blocked on backend %d", waiter, blocker)
		case <-tick.C:
		}
	}
}

func assertSessionLock(t *testing.T, result sessionLockResult, want bool) {
	t.Helper()
	if result.err != nil || result.locked != want {
		t.Fatalf("session lock = %t, %v; want %t, nil", result.locked, result.err, want)
	}
}

func assertSessionPGCode(t *testing.T, err error, want string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != want {
		t.Fatalf("session statement error = %v; want SQLSTATE %s", err, want)
	}
}

func commitSessionLock(t *testing.T, tx *sql.Tx) {
	t.Helper()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
