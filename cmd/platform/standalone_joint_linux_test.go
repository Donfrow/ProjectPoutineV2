package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/statebackup"
)

// Test-only. The approved runner uses an isolated, socket-only cluster with a
// fresh data directory and no other applications. Its lifetime owns all clones.
// The protected register lives in this process, outside the files under test.
type jointRegister struct {
	checkpoint            string
	dump, archive, config [32]byte
}

func registerPair(t *testing.T, checkpoint, dump, archive, config string) jointRegister {
	hash := func(name string) [32]byte {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		h := sha256.New()
		n, err := io.Copy(h, f)
		if err != nil || n == 0 {
			t.Fatal("invalid joint input")
		}
		return [32]byte(h.Sum(nil))
	}
	return jointRegister{checkpoint, hash(dump), hash(archive), hash(config)}
}
func (j *jointFixture) capture(t *testing.T, source, archive, checkpoint string, key []byte) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const socket = "/var/run/postgresql"
	const base = "ppv2_offer_qa_next"
	if os.Getenv("V2_CALLBACK_OFFER_TEST_DSN") != "host="+socket+" dbname="+base+" user=postgres sslmode=disable" || j.cfg.Host != socket || j.cfg.User != "postgres" || j.cfg.Database != base && !strings.HasPrefix(j.cfg.Database, "ppv2_joint_") {
		t.Fatal("requires disposable V2 runner")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Fatal("Docker only")
	}
	check((*j.work).Close())
	check((*j.login).Close())
	db := *j.db
	generation := vaultSeed(t, db)
	tx, err := db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	var isolated bool
	check(tx.QueryRowContext(ctx, `select current_setting('listen_addresses')='' and current_database()=$1 and not exists(select from pg_stat_activity where datname=current_database() and backend_type='client backend' and pid<>pg_backend_pid())`, j.cfg.Database).Scan(&isolated))
	if !isolated {
		t.Fatal("shared database")
	}
	_, err = tx.ExecContext(ctx, `DO $lock$ DECLARE r record; BEGIN
FOR r IN SELECT schemaname, tablename FROM pg_tables WHERE left(schemaname,3)='v2_' ORDER BY 1,2 LOOP
EXECUTE format('LOCK TABLE %I.%I IN SHARE MODE NOWAIT',r.schemaname,r.tablename);
END LOOP; END $lock$`)
	check(err)
	run := func(program string, args ...string) {
		cmd := exec.CommandContext(ctx, program, append([]string{"-h", socket, "-U", "postgres", "-w"}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
		cmd.Stderr = os.Stderr
		check(cmd.Run())
	}
	dump := archive + ".pg"
	run("pg_dump", "-Fc", "-f", dump, j.cfg.Database)
	check(statebackup.Backup(source, archive, checkpoint, key))
	register := registerPair(t, checkpoint, dump, archive, j.file)
	if generation != 0 {
		vaultCapture(t, generation, source, archive, j.file, checkpoint, key)
	}
	check(tx.Commit())
	// Capture a post-checkpoint revocation on the disposable source.
	if j.denied != "" {
		var removed string
		check(db.QueryRowContext(ctx, "update v2_identity.users set active=false where id=$1 and active returning id", j.denied).Scan(&removed))
		if removed != j.denied {
			t.Fatal("wrong denial")
		}
	}
	matches := func(id, sqlFile, stateFile, config string) bool {
		return registerPair(t, id, sqlFile, stateFile, config) == register
	}
	damaged := dump + ".partial"
	check(os.WriteFile(damaged, []byte("PGDMP"), 0600))
	if matches(strings.Repeat("0", 64), dump, archive, j.file) ||
		matches(checkpoint, damaged, archive, j.file) ||
		matches(checkpoint, dump, damaged, j.file) ||
		matches(checkpoint, dump, archive, damaged) {
		t.Fatal("stale or mismatched joint inputs accepted")
	}
	if !matches(checkpoint, dump, archive, j.file) {
		t.Fatal("joint inputs changed")
	}
	target := "ppv2_joint_" + checkpoint[:24]
	_, err = db.ExecContext(ctx, "CREATE DATABASE "+pgx.Identifier{target}.Sanitize()+" TEMPLATE template0")
	check(err)
	check(db.Close())
	run("pg_restore", "--single-transaction", "--exit-on-error", "-d", target, dump)
	j.cfg.Database = target
	*j.db = stdlib.OpenDB(*j.cfg)
}

func (j *jointFixture) promote(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db := *j.db
	tx, err := db.BeginTx(ctx, nil)
	check(err)
	defer tx.Rollback()
	var count int
	check(tx.QueryRowContext(ctx, `select count(*) from pg_class where relrowsecurity and oid in ('v2_voice.callback_local_deferral_episodes'::regclass,'v2_voice.callback_local_deferral_due'::regclass,'v2_voice.callback_local_deferral_transitions'::regclass)`).Scan(&count))
	if count != 3 {
		t.Fatal("missing deferral fences")
	}
	if j.denied != "" {
		var removed string
		check(tx.QueryRowContext(ctx, "update v2_identity.users set active=false where id=$1 and active returning id", j.denied).Scan(&removed))
		if removed != j.denied {
			t.Fatal("denial replay failed")
		}
	}
	old := make([]string, len(j.sessions))
	users := make([]string, len(old))
	for i, s := range j.sessions {
		old[i] = *s
		hash := sha256.Sum256([]byte(*s))
		check(tx.QueryRowContext(ctx, "select user_id from v2_identity.sessions where token_hash=$1", hash[:]).Scan(&users[i]))
	}
	_, err = tx.ExecContext(ctx, "delete from v2_identity.sessions")
	check(err)
	for i, s := range j.sessions {
		var raw [32]byte
		rand.Read(raw[:])
		tenant := strings.SplitN(*s, ".", 2)[0]
		*s = tenant + "." + base64.RawURLEncoding.EncodeToString(raw[:])
		hash := sha256.Sum256([]byte(*s))
		// A synthetic session probe for the denied user must also fail.
		_, err = tx.ExecContext(ctx, "insert into v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) values($1,$2,$3,now()+interval '1 hour')", tenant, users[i], hash[:])
		check(err)
	}
	check(tx.Commit())
	role := func(name string) *sql.DB {
		return stdlib.OpenDB(*j.cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, err := c.Exec(ctx, "SET ROLE "+name); return err }))
	}
	*j.login = role("v2_identity")
	*j.work = role("v2_routing")
	store := identity.New(*j.login)
	for i, s := range j.sessions {
		if _, err := store.Session(ctx, old[i]); err != identity.ErrSession {
			t.Fatal("old session accepted")
		}
		who, err := store.Session(ctx, *s)
		if users[i] == j.denied {
			if err != identity.ErrSession {
				t.Fatal("removed user authenticated")
			}
		} else if err != nil || who.UserID != users[i] {
			t.Fatal("fresh session failed")
		}
	}
	fmt.Println("JOINT_OK")
}
