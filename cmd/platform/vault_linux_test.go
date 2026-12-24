package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/statebackup"
)

// Only disposable, socket-only PostgreSQL fixtures are eligible. This directory
// is private tmpfs in the runner and never shared with a serving application.
const vaultDir = "/tmp/joint/"
const vaultMax = 16 << 20
const vaultLedger = "vault-v1:purge:recording-2:revoke:sessions"

var vaultNumber atomic.Int32

type vaultPair struct {
	Checkpoint                    string
	Dump, State, Config, StateKey []byte
	Files                         map[string][32]byte
	Media                         map[string][]byte
}

func vaultCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func vaultIsolated(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := os.Stat("/.dockerenv")
	vaultCheck(t, err)
	var ok bool
	vaultCheck(t, db.QueryRowContext(t.Context(), "select current_setting('listen_addresses')='' and not exists(select from pg_stat_activity where datname=current_database() and backend_type='client backend' and pid<>pg_backend_pid())").Scan(&ok))
	if !ok || os.TempDir() != "/tmp/joint" {
		t.Fatal("requires isolated vault runner")
	}
}

func vaultSeed(t *testing.T, db *sql.DB) int {
	if os.Getenv("V2_VAULT") != "1" {
		return 0
	}
	n := int(vaultNumber.Add(1))
	if n > 2 {
		return 0
	}
	vaultIsolated(t, db)
	_, err := db.ExecContext(t.Context(), `create schema if not exists v2_vault;
 create table if not exists v2_vault.sample(id int primary key, payload text not null);
 truncate v2_vault.sample;`)
	vaultCheck(t, err)
	_, err = db.ExecContext(t.Context(), `insert into v2_vault.sample select i, repeat('sample-'||$1::text||'-'||i,32) from generate_series(1,10000) i`, fmt.Sprint(n))
	vaultCheck(t, err)
	return n
}

func vaultRead(t *testing.T, path string, max int) []byte {
	t.Helper()
	stat, err := os.Lstat(path)
	vaultCheck(t, err)
	if !stat.Mode().IsRegular() || stat.Size() < 1 || stat.Size() > int64(max) {
		t.Fatal("invalid vault input size or type")
	}
	f, err := os.Open(path)
	vaultCheck(t, err)
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	vaultCheck(t, err)
	if int64(len(b)) != stat.Size() {
		t.Fatal("vault input changed")
	}
	return b
}

func vaultWrite(t *testing.T, name string, b []byte) {
	t.Helper()
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	vaultCheck(t, err)
	_, err = f.Write(b)
	vaultCheck(t, err)
	vaultCheck(t, f.Close())
}

func vaultFiles(t *testing.T, root string) map[string][32]byte {
	files := map[string][32]byte{}
	vaultCheck(t, fs.WalkDir(os.DirFS(root), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("nonregular state entry")
		}
		b, err := os.ReadFile(filepath.Join(root, name))
		files[name] = sha256.Sum256(b)
		return err
	}))
	return files
}

func vaultCipher(t *testing.T, key []byte) cipher.AEAD {
	if len(key) != 32 {
		t.Fatal("invalid vault key")
	}
	block, err := aes.NewCipher(key)
	vaultCheck(t, err)
	aead, err := cipher.NewGCMWithRandomNonce(block)
	vaultCheck(t, err)
	return aead
}
func vaultAAD(n int) []byte  { return []byte(fmt.Sprintf("ppv2-vault-v1/g%d", n)) }
func vaultBase(n int) string { return fmt.Sprintf("%sg%d", vaultDir, n) }

func vaultCapture(t *testing.T, n int, source, archive, config, checkpoint string, stateKey []byte) {
	pair := vaultPair{
		Checkpoint: checkpoint, Dump: vaultRead(t, archive+".pg", 8<<20),
		State: vaultRead(t, archive, 2<<20), Config: vaultRead(t, config, 1<<20),
		StateKey: stateKey, Files: vaultFiles(t, source), Media: vaultMedia(t),
	}
	data, err := json.Marshal(pair)
	vaultCheck(t, err)
	key := make([]byte, 32)
	rand.Read(key)
	sealed := vaultCipher(t, key).Seal(nil, nil, data, vaultAAD(n))
	if len(sealed) > vaultMax {
		t.Fatal("oversized vault capture")
	}
	vaultWrite(t, vaultBase(n)+".key", key)
	vaultWrite(t, vaultBase(n)+".bin", sealed)
}

func vaultOpen(t *testing.T, n int, key, data []byte) ([]byte, error) {
	if len(data) > vaultMax || len(data) < 29 {
		return nil, fmt.Errorf("vault size")
	}
	return vaultCipher(t, key).Open(nil, nil, data, vaultAAD(n))
}

func TestVaultRestore(t *testing.T) {
	if os.Getenv("V2_VAULT") != "1" {
		t.Skip("isolated vault restore only")
	}
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn != "host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable" {
		t.Fatal("invalid vault runner")
	}
	cfg, err := pgx.ParseConfig(dsn)
	vaultCheck(t, err)
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	vaultIsolated(t, db)
	if string(vaultRead(t, vaultDir+"ledger", 128)) != vaultLedger {
		t.Fatal("missing or invalid deletion ledger")
	}
	var last string
	for n := 1; n <= 2; n++ {
		start := time.Now()
		base := vaultBase(n)
		data := vaultRead(t, base+".bin", vaultMax)
		key := vaultRead(t, base+".key", 32)
		wrong := bytes.Clone(key)
		wrong[0] ^= 1
		damaged := bytes.Clone(data)
		damaged[len(damaged)-1] ^= 1
		for _, bad := range []struct {
			n    int
			k, b []byte
		}{
			{n, wrong, data}, {n, key, damaged}, {3 - n, key, data}, {n, key, data[:len(data)/2]}, {n, key, make([]byte, vaultMax+1)},
		} {
			if _, err := vaultOpen(t, bad.n, bad.k, bad.b); err == nil {
				t.Fatal("invalid vault accepted")
			}
		}
		plain, err := vaultOpen(t, n, key, data)
		vaultCheck(t, err)
		var pair vaultPair
		vaultCheck(t, json.Unmarshal(plain, &pair))
		if !json.Valid(pair.Config) || !bytes.HasPrefix(pair.Dump, []byte("PGDMP")) || pair.Checkpoint == last {
			t.Fatal("invalid generation")
		}
		last = pair.Checkpoint
		dir := t.TempDir()
		vaultWrite(t, dir+"/state", pair.State)
		vaultWrite(t, dir+"/config.json", pair.Config)
		vaultCheck(t, statebackup.Restore(dir+"/state", dir+"/tree", pair.Checkpoint, pair.StateKey))
		if len(pair.Files) == 0 || !reflect.DeepEqual(pair.Files, vaultFiles(t, dir+"/tree")) {
			t.Fatal("state inventory mismatch")
		}
		vaultWrite(t, dir+"/dump", pair.Dump)
		target := fmt.Sprintf("ppv2_vault_restore_%d", n)
		_, err = db.ExecContext(t.Context(), "CREATE DATABASE "+pgx.Identifier{target}.Sanitize()+" TEMPLATE template0")
		vaultCheck(t, err)
		cmd := exec.CommandContext(t.Context(), "pg_restore", "-h", cfg.Host, "-U", "postgres", "-w", "--single-transaction", "--exit-on-error", "-d", target, dir+"/dump")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
		cmd.Stderr = os.Stderr
		vaultCheck(t, cmd.Run())
		clone := cfg.Copy()
		clone.Database = target
		restored := stdlib.OpenDB(*clone)
		defer restored.Close()
		var removed int64
		for pass := 0; pass < 2; pass++ {
			result, err := restored.ExecContext(t.Context(), "delete from v2_identity.sessions")
			vaultCheck(t, err)
			rows, err := result.RowsAffected()
			vaultCheck(t, err)
			if pass == 0 {
				removed = rows
			}
			if removed < 1 || pass == 1 && rows != 0 {
				t.Fatal("session revocation replay failed")
			}
		}
		var count int
		var valid bool
		vaultCheck(t, restored.QueryRowContext(t.Context(), `select count(*),bool_and(id between 1 and 10000 and payload=repeat('sample-'||$1::text||'-'||id,32)) and not exists(select from v2_identity.sessions) from v2_vault.sample`, fmt.Sprint(n)).Scan(&count, &valid))
		if count != 10000 || !valid {
			t.Fatal("SQL witness mismatch")
		}
		verifyVaultMedia(t, pair.Media)
		// Reopen under the ordinary service roles only after replaying deletions.
		role := func(name string) *sql.DB {
			return stdlib.OpenDB(*clone, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
				_, err := c.Exec(ctx, "SET ROLE "+name)
				return err
			}))
		}
		login, work := role("v2_identity"), role("v2_routing")
		defer login.Close()
		defer work.Close()
		app := &application{identity: identity.New(login), router: routing.New(work)}
		vaultCheck(t, app.loadConnectors(dir+"/config.json", dir+"/tree"))
		if len(app.connectors) != 2 {
			t.Fatal("missing restored bindings")
		}
		for _, c := range app.connectors {
			if c.inbox == nil || c.cycle(t.Context(), app) != "ready" {
				t.Fatal("restored inbox unavailable")
			}
			var tasks int
			vaultCheck(t, restored.QueryRowContext(t.Context(), "select count(*) from v2_routing.interactions where tenant_id=$1 and queue_id=$2 and external_id like lower($3::text)||':%'", c.tenant, c.queue, c.kind).Scan(&tasks))
			if tasks != 1 {
				t.Fatal("restored dispatch count", tasks)
			}
		}
		app.closeConnectors()
		summary, err := json.Marshal(map[string]any{"generation": n, "rows": count, "sessionsRemoved": removed, "files": len(pair.Files), "media": len(pair.Media), "bytes": len(data), "elapsedMs": time.Since(start).Milliseconds()})
		vaultCheck(t, err)
		fmt.Println("VAULT_OK", string(summary))
	}
}
