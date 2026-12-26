//go:build callbackstationqa

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/identity"
)

// This adapter only exists in the disposable qualification binary. It never
// opens a socket and cannot be selected by any installation setting.
type dialFixture struct {
	resolve func([32]byte, identity.DialDecision) identity.ManualBinding
	submit  func(identity.ManualBinding, string, string) (string, error)
}

func (f dialFixture) Resolve(_ context.Context, key [32]byte, d identity.DialDecision, _, _ string) (identity.ManualBinding, error) {
	return f.resolve(key, d), nil
}
func (f dialFixture) Submit(_ context.Context, b identity.ManualBinding, id, destination string) (string, error) {
	return f.submit(b, id, destination)
}

// DPL-3/4, VOX-3/4. Test the actual workspace routes under the Identity
// runtime role. Seed and inspect the database separately as fixture owner.
func TestDialAuthorityPostgres(t *testing.T) {
	owner := telephonyDB(t, "postgres")
	id := func() string { return stationServiceFixtureUUID(t) }
	tenant, agent, admin, lease, route, leg := id(), id(), id(), id(), id(), id()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES($1,'dial-qa','Dial QA','qa')`, tenant)
	sign := func(user, role string) string {
		exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
   VALUES($1,$2,$3,'Dial QA',$4,'a','b')`, tenant, user, user+"@example.invalid", role)
		var key [32]byte
		rand.Read(key[:])
		token := tenant + "." + base64.RawURLEncoding.EncodeToString(key[:])
		fp := sha256.Sum256([]byte(token))
		exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
  VALUES($1,$2,$3,now()+interval '2 minutes')`, tenant, user, fp[:])
		return token
	}
	user, boss := sign(agent, "agent"), sign(admin, "admin")
	app := application{identity: identity.New(telephonyDB(t, "v2_identity")), host: "localhost", origin: "https://localhost"}
	handler := app.routes()
	post := func(token, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest("POST", "https://localhost/api/"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", app.origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s returned %d want %d", path, w.Code, want)
		}
		if strings.Contains(w.Body.String(), `"2222"`) {
			t.Fatal("phone number in response")
		}
		return strings.TrimSpace(w.Body.String())
	}
	check := func(want string) {
		t.Helper()
		if post(user, "agent/dial/check", `{"digits":"2222"}`, 200) != `{"allowed":`+want+`}` {
			t.Fatal("wrong decision")
		}
	}
	const manual = "agent/dial/manual"
	op := id()
	attempt := `{"digits":"2222","operationId":"` + op + `","countryCode":"1"}`
	check("false")
	post(user, manual, attempt, 403)
	post(user, "agent/dial/check", `{"digits":"2222","userId":"`+agent+`"}`, 400)
	post(user, "admin/dial/check", `{"digits":"2222","userId":"`+agent+`"}`, 403)
	post(boss, "admin/dial/check", `{"digits":"2222","userId":"`+id()+`"}`, 403)
	post(boss, manual, attempt, 403)
	for _, bad := range []string{
		strings.Replace(attempt, "2222", "sip:2222@example.invalid", 1),
		strings.Replace(attempt, "2222", "+12222", 1),
		strings.Replace(attempt, `"1"`, `"0"`, 1),
		strings.Replace(attempt, `"digits"`, `"allowed":true,"digits"`, 1),
		strings.Replace(attempt, `"digits"`, `"digits":"1","digits"`, 1),
	} {
		post(user, manual, bad, 400)
	}

	plan := `{"Dialing":{"Plans":[{"Name":"Allowed","Patterns":["22XX","+19999"],"Users":["` + agent + `"]}]}}`
	exec(`INSERT INTO v2_tenantadmin.setup(tenant_id,owner_id,revision,config) VALUES($1,$2,1,$3)`, tenant, admin, plan)
	setPlan := func(value string) {
		exec(`UPDATE v2_tenantadmin.setup SET config=$2,revision=revision+1 WHERE tenant_id=$1`, tenant, value)
	}
	check("true")
	if post(boss, "admin/dial/check", `{"userId":"`+agent+`","digits":"2222"}`, 200) != `{"allowed":true}` {
		t.Fatal("admin preview denied")
	}
	exec(`INSERT INTO v2_identity.console_tenants(tenant_id,quality,channels) VALUES($1,false,'[]')`, tenant)
	check("false")
	post(user, manual, attempt, 403)
	exec(`UPDATE v2_identity.console_tenants SET channels='["Voice"]' WHERE tenant_id=$1`, tenant)
	post(user, manual, attempt, 503)
	post(user, "agent/dial/transfer", `{"operationId":"`+op+`","digits":"2222"}`, 503)

	sent := 0
	var onResolve func(*identity.ManualBinding)
	var unknown bool
	app.manualPhone = dialFixture{
		resolve: func(key [32]byte, d identity.DialDecision) identity.ManualBinding {
			if key != sha256.Sum256([]byte(user)) || d.Tenant != tenant || d.Agent != agent || d.Station == "" || !d.Allowed {
				t.Fatal("untrusted identity")
			}
			b := identity.ManualBinding{Decision: d, Lease: lease, Route: route, CountryCode: "1", Expires: time.Now().Add(45 * time.Second)}
			if onResolve != nil {
				onResolve(&b)
			}
			return b
		},
		submit: func(b identity.ManualBinding, operation, destination string) (string, error) {
			sent++
			if destination != "+12222" || b.Lease != lease || b.Route != route {
				t.Fatal("incorrect switch handoff")
			}
			var pending bool
			if err := owner.QueryRow(`SELECT EXISTS(SELECT FROM v2_identity.manual_calls WHERE tenant_id=$1 AND operation_id=$2 AND state='pending')`, tenant, operation).Scan(&pending); err != nil || !pending {
				t.Fatal("intent must be durable before dispatch", err)
			}
			if unknown {
				return "", errors.New("unconfirmed")
			}
			return leg, nil
		},
	}
	// Browser tabs share a session. A generation alone cannot authorize
	// either a new operation or an idempotent replay.
	const phone = "agent/phone/lease"
	holder, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	control := func(action, tab, expected string, want int) string {
		t.Helper()
		var result identity.PhoneStatus
		body, _ := json.Marshal(identity.PhoneRequest{TenantID: tenant, UserID: agent, Action: action, Holder: tab, Generation: expected})
		reply := post(user, phone, string(body), want)
		if want == 200 && (json.Unmarshal([]byte(reply), &result) != nil || result.State != "mine" || result.Generation == "") {
			t.Fatal("missing phone ownership")
		}
		return result.Generation
	}
	lease = control("acquire", holder, "", 200)
	post(user, manual, attempt, 403)
	attempt = strings.TrimSuffix(attempt, "}") + `,"holder":"` + holder + `","generation":"` + lease + `"}`
	post(user, manual, strings.Replace(attempt, holder, second, 1), 403)
	post(user, manual, strings.Replace(attempt, lease, id(), 1), 403)
	// Takeover after route resolution invalidates the original binding.
	var stolen string
	onResolve = func(*identity.ManualBinding) { stolen = control("takeover", second, lease, 200) }
	post(user, manual, attempt, 403)
	onResolve = nil
	old := lease
	lease = control("takeover", holder, stolen, 200)
	attempt = strings.Replace(attempt, old, lease, 1)
	// Prefixing first would permit this prohibited raw destination.
	post(user, manual, strings.Replace(attempt, "2222", "9999", 1), 403)
	post(user, manual, strings.Replace(attempt, `"1"`, `"44"`, 1), 403)
	onResolve = func(b *identity.ManualBinding) { b.Expires = time.Now().Add(-time.Second) }
	post(user, manual, attempt, 403)
	onResolve = func(b *identity.ManualBinding) { b.Decision.Station = id() }
	post(user, manual, attempt, 403)
	onResolve = func(*identity.ManualBinding) { setPlan("{}") }
	post(user, manual, attempt, 403)
	setPlan(`{"Dialing":{"Plans":[{}]}}`)
	post(user, manual, attempt, 503)
	setPlan(plan)
	onResolve = nil
	if sent != 0 {
		t.Fatal("dial bypassed policy")
	}
	for range 2 {
		var reply map[string]string
		if json.Unmarshal([]byte(post(user, manual, attempt, 202)), &reply) != nil || reply["state"] != "submitted" || reply["setupLeg"] != leg {
			t.Fatal("missing setup correlation")
		}
	}
	post(user, manual, strings.Replace(attempt, "2222", "2233", 1), 409)
	post(user, manual, strings.Replace(attempt, holder, second, 1), 403)
	post(user, manual, strings.Replace(attempt, op, id(), 1), 409)
	control("release", holder, lease, 409)
	control("takeover", second, lease, 409)
	if sent != 1 {
		t.Fatal("manual call replayed")
	}
	// End the synthetic setup leg before the next independent submission.
	exec(`DELETE FROM v2_identity.manual_calls WHERE tenant_id=$1 AND operation_id=$2 AND state='submitted'`, tenant, op)
	unknown = true
	ambiguous := strings.Replace(attempt, op, id(), 1)
	post(user, manual, ambiguous, 409)
	post(user, manual, ambiguous, 409)
	post(user, manual, strings.Replace(attempt, op, id(), 1), 409)
	if sent != 2 {
		t.Fatal("uncertain outcome redialed")
	}
	if _, err := owner.Exec(`UPDATE v2_identity.users SET active=false WHERE tenant_id=$1 AND id=$2`, tenant, agent); err == nil {
		t.Fatal("retired a station with unresolved work")
	}
	exec(`UPDATE v2_identity.manual_calls SET state='rejected',settled_at=now() WHERE tenant_id=$1 AND state='pending'`, tenant)
	onResolve = func(*identity.ManualBinding) {
		exec(`DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND user_id=$2`, tenant, agent)
	}
	post(user, manual, strings.Replace(attempt, op, id(), 1), 403)
	post(user, manual, attempt, 401)
	if sent != 2 {
		t.Fatal("revoked session submitted")
	}
	exec(`UPDATE v2_identity.users SET active=false WHERE tenant_id=$1 AND id=$2`, tenant, agent)
}
