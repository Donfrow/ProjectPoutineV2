package main

import (
	"database/sql"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func testOperatorServices(t *testing.T, f coreFixture, operator *sql.DB) {
	t.Helper()
	ctx := t.Context()
	app := &application{system: true, operatorServices: true, hashSlots: make(chan struct{}, 2)}
	app.systemAccounts.db = operator
	srv := httptest.NewUnstartedServer(app.routes())
	app.host = srv.Listener.Addr().String()
	app.origin = "https://" + app.host
	srv.StartTLS()
	defer srv.Close()
	client := srv.Client()
	pass := os.Getenv("V2_TASKROUTER_QA")
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.MinCost)
	coreCheck(t, err)
	makeLogin := func(user string) string {
		_, err := f.db.ExecContext(ctx, "INSERT INTO v2_identity.system_accounts(username,access_role,password_hash,must_change) VALUES($1,$1,$2,false)", user, string(hash))
		coreCheck(t, err)
		h := coreQAResponse(t, client, coreQARequest(srv.URL, "", "system/login", fmt.Sprintf(`{"username":"%s","password":"%s"}`, user, pass)), 200, nil)
		cookie, _, _ := strings.Cut(h.Get("Set-Cookie"), ";")
		return cookie
	}
	owner, auditor := makeLogin("owner"), makeLogin("auditor")
	path := "console/tenants/" + f.tenant + "/services"
	call := func(cookie, body string, status int, dst any) {
		t.Helper()
		coreQAResponse(t, client, coreQARequest(srv.URL, cookie, path, body), status, dst)
	}
	var id string
	coreCheck(t, f.db.QueryRowContext(ctx, `INSERT INTO v2_worker.jobs(tenant_id,id,interaction_id,kind,state,reason,attempts,cycle)
 VALUES($1,gen_random_uuid(),gen_random_uuid(),'interaction.completed','failed','unconfirmed',5,5) RETURNING id`, f.tenant).Scan(&id))
	defer func() {
		_, err := f.db.ExecContext(ctx, "DELETE FROM v2_worker.jobs WHERE tenant_id=$1 AND id=$2", f.tenant, id)
		coreCheck(t, err)
	}()
	const inspect = `{"action":"inspect"}`
	call(f.admin, inspect, 403, nil)
	call(auditor, inspect, 403, nil)
	var snapshot struct {
		Admins []struct {
			ID      string
			Allowed bool
		}
		Jobs []struct {
			ID       string
			Revision int64
		}
	}
	call(owner, inspect, 200, &snapshot)
	if len(snapshot.Admins) != 1 || !snapshot.Admins[0].Allowed || len(snapshot.Jobs) != 1 || snapshot.Jobs[0].ID != id {
		t.Fatalf("bad service snapshot %+v", snapshot)
	}
	access := func(action, target string) string {
		return fmt.Sprintf(`{"action":"%s","target":"%s"}`, action, target)
	}
	call(owner, access("revoke", snapshot.Admins[0].ID), 200, nil)
	f.call(f.admin, "admin/interaction-log/"+f.task, "", 403, nil)
	call(owner, access("grant", f.other), 409, nil)
	race := func(body string) {
		t.Helper()
		replies := make(chan int, 2)
		for range 2 {
			go func() {
				response, err := client.Do(coreQARequest(srv.URL, owner, path, body))
				if err != nil {
					replies <- 0
					return
				}
				response.Body.Close()
				replies <- response.StatusCode
			}()
		}
		a, b := <-replies, <-replies
		if !(a == 200 && b == 409 || a == 409 && b == 200) {
			t.Fatalf("operator change race %d %d", a, b)
		}
	}
	race(access("grant", snapshot.Admins[0].ID))
	f.call(f.admin, "admin/interaction-log/"+f.task, "", 200, nil)
	retry := fmt.Sprintf(`{"action":"retry","target":"%s","expected":%d}`, id, snapshot.Jobs[0].Revision)
	call(auditor, retry, 403, nil)
	call(owner, access("retry", id), 422, nil)
	race(retry)
	for _, action := range []string{"services.grant", "services.revoke", "services.retry"} {
		var n int
		coreCheck(t, f.db.QueryRowContext(ctx, "SELECT count(*) FROM v2_identity.console_audit WHERE tenant_id=$1 AND actor='owner' AND action=$2", f.tenant, action).Scan(&n))
		if n != 1 {
			t.Fatalf("%s audit missing or duplicated", action)
		}
	}
	_, err = f.db.ExecContext(ctx, "UPDATE v2_identity.system_accounts SET enabled=false,revision=revision+1 WHERE username='owner'")
	coreCheck(t, err)
	call(owner, inspect, 401, nil)
	t.Log("INV-3 BWP-2 owner login, grant revocation, concurrent recovery and atomic audit passed")
}
