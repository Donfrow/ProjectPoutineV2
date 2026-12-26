//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/identity"
	rec "projectpoutinev2/internal/recordingevidence"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	vm "projectpoutinev2/internal/voicemailreturn"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
	"projectpoutinev2/internal/workflowauthor"
)

// Test-CallbackNext.cjs --telephony owns this disposable, network-none DB.
func telephonyDB(t *testing.T, role string) *sql.DB {
	t.Helper()
	const dsn = "host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable"
	if os.Getenv("V2_VOICE_TEST_DSN") != dsn {
		t.Skip("requires the isolated telephony runner")
	}
	db, err := sql.Open("pgx", dsn+" role="+role)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// WF-4. Publish the actual Admin template before the operator pins it.
func TestTelephonyPublication(t *testing.T) {
	owner := telephonyDB(t, "postgres")
	var tenant, user string
	if err := owner.QueryRow(`SELECT tenant_id,id FROM v2_identity.users WHERE email='ivr@example.invalid' AND role='admin'`).Scan(&tenant, &user); err != nil {
		t.Fatal(err)
	}
	var graph workflow.Graph
	if err := json.Unmarshal([]byte(os.Getenv("V2_IVR_TEMPLATE")), &graph); err != nil {
		t.Fatal(err)
	}
	store := workflowauthor.New(telephonyDB(t, "v2_workflow"))
	draft, err := store.Create(t.Context(), tenant, user, "Combined IVR", graph)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PublishVoice(t.Context(), tenant, user, draft.ID, draft.Head, 0); err != nil {
		t.Fatal(err)
	}
}

// WF-4, CB-1. Use the production HTTP routes, role checks, sweep and claims.
// The client sends synthetic native events. It does not place a SIP call.
func TestTelephonyIngress(t *testing.T) {
	owner := telephonyDB(t, "postgres")
	var binding, tenant, queue string
	if err := owner.QueryRow(`SELECT generation,tenant_id,queue_id FROM v2_voice.bindings WHERE enabled AND local_mixed_ivr`).Scan(&binding, &tenant, &queue); err != nil {
		t.Fatal(err)
	}
	work := telephonyDB(t, "v2_routing")
	app := application{voice: voice.New(work), router: routing.New(work)}
	var key [32]byte
	rand.Read(key[:])
	if err := app.voice.ConfigureVoicemail(hex.EncodeToString(key[:])); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); app.voice.Run(ctx) }()
	defer func() { cancel(); <-done }()
	pki := newBrowserLinkFixturePKI(t)
	server := startBrowserLinkFixturePrivate(t, pki, app.voiceIngressHandler(), app.verifyPrivateVoiceTLS, nil)
	switchClient := pki.client(t, pki.issue(voicewire.SwitchName, x509.ExtKeyUsageClientAuth))
	browser := pki.client(t, pki.issue(voicewire.BrowserName, x509.ExtKeyUsageClientAuth))
	post := func(client *http.Client, path string, input, output any) int {
		t.Helper()
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(ctx, "POST", server.URL+path, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = voicewire.ServerName
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == 200 {
			if err := json.NewDecoder(resp.Body).Decode(output); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode
	}
	id := func() string { return stationServiceFixtureUUID(t) }
	addAgent := func() string {
		t.Helper()
		agent := id()
		if _, err := owner.Exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
			VALUES($1,$2,$3,'IVR agent','agent',sha256('a'::bytea),sha256('b'::bytea))`, tenant, agent, agent+"@example.invalid"); err != nil {
			t.Fatal(err)
		}
		if err := app.router.AddMember(ctx, tenant, queue, agent); err != nil {
			t.Fatal(err)
		}
		if _, err := app.router.SetAvailable(ctx, tenant, agent, true); err != nil {
			t.Fatal(err)
		}
		return agent
	}
	agent := addAgent()
	claim := voicewire.Claim{Version: voicewire.Version, Binding: binding, Observation: id(), Core: id()}
	event := voicewire.Event{Version: voicewire.Version, Binding: binding, Observation: claim.Observation, Kind: "open", At: time.Now().UTC()}
	if code := post(browser, voicewire.Path, event, &voicewire.Receipt{}); code != 403 {
		t.Fatalf("browser sent switch fact: %d", code)
	}
	send := func(e voicewire.Event) {
		t.Helper()
		var receipt voicewire.Receipt
		if code := post(switchClient, voicewire.Path, e, &receipt); code != 200 || receipt.Outcome != "accepted" || receipt.ID != e.ID() {
			t.Fatalf("%s %s returned %d %s", e.Kind, e.Reason, code, receipt.Outcome)
		}
	}
	send(event)
	for _, route := range []string{"enqueued", "callback_queued", "voicemail_ready"} {
		park := event
		park.Kind, park.Leg, park.Core, park.At = "park", id(), claim.Core, time.Now().UTC()
		send(park)
		send(park)
		next := func(kind string) voicewire.WorkflowCommand {
			t.Helper()
			var cmd voicewire.WorkflowCommand
			until := time.Now().Add(3 * time.Second)
			for {
				code := post(switchClient, voicewire.WorkflowClaimPath, claim, &cmd)
				if code == 200 && cmd.Valid() && cmd.Kind == kind && cmd.Caller == park.Leg {
					return cmd
				}
				if code != 204 || time.Now().After(until) {
					t.Fatalf("claim %s on %s: %d %s", kind, route, code, cmd.Kind)
				}
				time.Sleep(40 * time.Millisecond)
			}
		}
		fact := func(kind, operation, reason string) voicewire.Event {
			e := park
			e.Kind, e.Workflow, e.Reason, e.At = kind, operation, reason, time.Now().UTC()
			return e
		}
		selectKey := func(two bool, choice string) {
			t.Helper()
			menu := next("menu")
			if menu.TwoChoices != two {
				t.Fatal("wrong menu size")
			}
			send(fact("workflow_armed", menu.Operation, ""))
			e := fact("workflow_effect", menu.Operation, choice)
			send(e)
			send(e)
		}
		switch route {
		case "enqueued":
			selectKey(true, "chosen")
		case "callback_queued":
			selectKey(true, "alternative")
			selectKey(true, "chosen")
			selectKey(false, "chosen")
			next(voicewire.WorkflowCallbackRelease)
		case "voicemail_ready":
			selectKey(true, "alternative")
			selectKey(true, "alternative")
			send(fact("workflow_effect", next("audio").Operation, "played"))
			record := next("voicemail")
			time.Sleep(time.Second)
			upload := voicewire.VoicemailUpload{Binding: binding, Observation: claim.Observation, Core: claim.Core, Caller: park.Leg, Operation: record.Operation, At: time.Now().UTC(), PCMU: bytes.Repeat([]byte{0x8f, 0x0f}, 4000)}
			for range 2 {
				var reply struct{ Outcome string }
				if code := post(switchClient, voicewire.VoicemailUploadPath, upload, &reply); code != 200 || reply.Outcome != "accepted" {
					t.Fatalf("voicemail %d %s", code, reply.Outcome)
				}
			}
		}
		// A successful HTTP receipt alone is insufficient. Check the durable
		// outcome and the exclusively linked work item after the sweep.
		until := time.Now().Add(3 * time.Second)
		for {
			var status string
			var live, callbacks, assets int
			err := owner.QueryRow(`SELECT r.status,(c.interaction_id IS NOT NULL)::int,
			 (SELECT count(*) FROM v2_voice.callback_requests WHERE call_id=c.id AND recipient_kind='local_fixture'),
			 (SELECT count(*) FROM v2_voice.voicemail_assets WHERE call_id=c.id AND sealed IS NOT NULL AND interaction_id IS NOT NULL)
			 FROM v2_voice.calls c JOIN v2_voice.workflow_runs r ON r.call_id=c.id AND r.tenant_id=c.tenant_id
			 WHERE c.tenant_id=$1 AND c.queue_id=$2 AND c.id=$3`, tenant, queue, park.CallID()).Scan(&status, &live, &callbacks, &assets)
			if err != nil {
				t.Fatal(err)
			}
			if status == route && live+callbacks+assets == 1 && (route == "enqueued" && live == 1 || route == "callback_queued" && callbacks == 1 || route == "voicemail_ready" && assets == 1) {
				break
			}
			if time.Now().After(until) {
				t.Fatalf("wanted %s, got %s, links %d/%d/%d", route, status, live, callbacks, assets)
			}
			time.Sleep(40 * time.Millisecond)
		}
		// Exercise the ordinary manual matcher with the same exclusive
		// capacity rules used after a scripted route. The first agent will
		// still be wrapping when the second receives the voicemail.
		if route == "callback_queued" {
			send(fact("end", "", "caller_hangup"))
			agent = addAgent()
		}
		offer, err := app.router.Next(ctx, tenant, agent)
		if err != nil {
			t.Fatal(err)
		}
		if route == "callback_queued" {
			if offer.Work != nil || offer.CallbackOffer != nil {
				t.Fatal("fixture callback reached an uncommissioned station")
			}
			t.Log("verified", route, "without station delivery")
			continue
		}
		item := offer.Work
		if item == nil || item.QueueID != queue || item.State != "offered" {
			t.Fatalf("expected assigned %s offer", route)
		}
		if route == "enqueued" {
			var challenge [16]byte
			rand.Read(challenge[:])
			digest, _ := voicewire.StationDigest(hex.EncodeToString(challenge[:]))
			if !item.VoiceCanAnswer {
				t.Fatal("missing answer capability")
			}
			if err := app.voice.Answer(ctx, tenant, agent, item.ID, item.Revision, digest); err != nil {
				t.Fatal(err)
			}
			station := fact("station", "", "")
			station.Leg, station.TokenDigest = id(), digest
			send(station)
			var bridge voicewire.BridgeCommand
			if code := post(switchClient, voicewire.ClaimPath, claim, &bridge); code != 200 || bridge.Caller != park.Leg || bridge.Station != station.Leg {
				t.Fatalf("bridge claim %d", code)
			}
			proof := fact("bridged", "", "")
			proof.Peer = station.Leg
			send(proof)
			consent, err := app.voice.RecordingControl(ctx, tenant, agent, item.ID, "consent", 0)
			if err != nil || consent.Mode != "recording" || consent.Attempt != bridge.Attempt {
				t.Fatal("recording consent", err)
			}
			native := rec.NativeReport{Claim: claim, Caller: park.Leg, Station: station.Leg, Attempt: bridge.Attempt, Revision: consent.Revision, State: "recording"}
			report := func(want string) {
				t.Helper()
				var command rec.NativeCommand
				if code := post(switchClient, rec.NativePath, native, &command); code != 200 || command.Mode != want {
					t.Fatalf("recording %d %s", code, command.Mode)
				}
			}
			report("recording")
			send(fact("end", "", "caller_hangup"))
			native.State = "final"
			native.In, native.Out = bytes.Repeat([]byte{0x8f}, 1600), bytes.Repeat([]byte{0x0f}, 1600)
			report("saved")
			report("saved")
			status, err := app.router.Agent(ctx, tenant, agent)
			if err != nil || status.Work == nil || status.Work.State != "wrap_up" {
				t.Fatal("missing voice wrap-up", err)
			}
		} else {
			send(fact("end", "", "caller_hangup"))
			if item.Channel != "voicemail" || item.VoiceCanAnswer {
				t.Fatal("incorrect voicemail offer")
			}
			if _, err := app.voice.VoicemailAudio(ctx, tenant, agent, "agent", item.ID); err == nil {
				t.Fatal("unaccepted playback")
			}
			active, err := app.router.Transition(ctx, tenant, agent, item.ID, "accept", item.Revision)
			if err != nil || active.Work == nil {
				t.Fatal("voicemail acceptance", err)
			}
			wav, err := app.voice.VoicemailAudio(ctx, tenant, agent, "agent", item.ID)
			if err != nil || !bytes.HasPrefix(wav, []byte("RIFF")) {
				t.Fatal("accepted voicemail playback", err)
			}
			clear(wav)
			verifyVoicemailHandling(t, &app, owner, tenant, agent, active.Work, func() {
				// VOX-5. Only the private switch peer can claim this exact
				// recorded caller. A negative outcome cannot be redialed.
				req := vm.Exchange{Binding: binding, Observation: claim.Observation}
				var permit vm.Permit
				if post(browser, vm.Path, req, &permit) != 403 || post(switchClient, vm.Path, req, &permit) != 200 ||
					!permit.ValidDial(time.Now()) || permit.Recipient != park.CallID() {
					t.Fatal("incorrect return permit")
				}
				result := req
				result.Attempt, result.RecipientLeg, result.Result = permit.Attempt, permit.RecipientLeg, "no_answer"
				if post(switchClient, vm.Path, result, &permit) != 200 || permit.State != "no_answer" ||
					post(switchClient, vm.Path, req, &permit) != 204 {
					t.Fatal("voicemail no-answer settlement or duplicate")
				}
			})
		}
		t.Log("verified", route)
	}
	event.Kind, event.At = "retire", time.Now().UTC()
	send(event)
	if _, err := owner.Exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE generation=$1`, binding); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(3 * time.Second); ; {
		var drained bool
		if err := owner.QueryRow("SELECT drained FROM v2_voice.bindings WHERE generation=$1", binding).Scan(&drained); err != nil {
			t.Fatal(err)
		}
		if drained {
			break
		}
		if time.Now().After(until) {
			t.Fatal("route did not drain")
		}
		time.Sleep(40 * time.Millisecond)
	}
}

// Exercise the signed-in Agent, Admin and Quality routes against the same
// artifact the switch just finalized. No remote station or recipient exists.
func verifyVoicemailHandling(t *testing.T, app *application, db *sql.DB, tenant, agent string, work *routing.Interaction, noAnswer func()) {
	t.Helper()
	ctx := t.Context()
	auth := identity.New(telephonyDB(t, "v2_identity"))
	portal := (&application{identity: auth, voice: app.voice, router: app.router, host: "localhost", origin: "https://localhost"}).routes()
	signIn := func(role, id string) *http.Cookie {
		t.Helper()
		if id == "" {
			id = stationServiceFixtureUUID(t)
			if _, err := db.Exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
			VALUES($1,$2,$3,'Review',$4,'x','x')`, tenant, id, id+"@example.invalid", role); err != nil {
				t.Fatal(err)
			}
		}
		var key [32]byte
		rand.Read(key[:])
		token := tenant + "." + base64.RawURLEncoding.EncodeToString(key[:])
		fp := sha256.Sum256([]byte(token))
		if _, err := db.Exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
			VALUES($1,$2,$3,now()+interval '1 minute')`, tenant, id, fp[:]); err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: sessionCookie, Value: token}
	}
	agentSession, admin, reviewer := signIn("agent", agent), signIn("admin", ""), signIn("quality", "")
	quality, err := auth.Session(ctx, reviewer.Value)
	if err != nil {
		t.Fatal(err)
	}
	call := func(cookie *http.Cookie, path string, payload any, want int) []byte {
		t.Helper()
		method := "GET"
		var buf bytes.Buffer
		if payload != nil {
			method = "POST"
			if err := json.NewEncoder(&buf).Encode(payload); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, "https://localhost"+path, &buf)
		req.Header.Set("Origin", "https://localhost")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		reply := httptest.NewRecorder()
		portal.ServeHTTP(reply, req)
		if reply.Code != want {
			t.Fatalf("%s %s status %d, want %d", method, path, reply.Code, want)
		}
		return reply.Body.Bytes()
	}
	ret := "/api/agent/voicemail/" + work.ID + "/return"
	purge := "/api/admin/voicemail/" + work.ID + "/purge"
	audio := "/api/quality/voicemail/" + work.ID + "/audio"
	call(admin, purge, struct{}{}, 409)
	call(reviewer, audio, nil, 404)
	var challenge [16]byte
	rand.Read(challenge[:])
	request := map[string]any{"revision": work.Revision, "stationCode": hex.EncodeToString(challenge[:]), "destination": "5550100"}
	call(agentSession, ret, request, 400)
	delete(request, "destination")
	for range 2 {
		if !bytes.Contains(call(agentSession, ret, request, 200), []byte(`"requested"`)) {
			t.Fatal("missing return intent")
		}
	}
	request["revision"] = work.Revision - 1
	call(agentSession, ret, request, 404)
	noAnswer()
	if !bytes.Contains(call(agentSession, ret, nil, 200), []byte(`"no_answer"`)) {
		t.Fatal("missing return outcome")
	}
	wrap, err := app.router.Transition(ctx, tenant, agent, work.ID, "wrap", work.Revision)
	if err != nil || wrap.Work == nil {
		t.Fatal("wrap voicemail", err)
	}
	if _, err := app.router.Transition(ctx, tenant, agent, work.ID, "complete", wrap.Work.Revision); err != nil {
		t.Fatal(err)
	}
	call(agentSession, "/api/agent/voicemail/"+work.ID+"/audio", nil, 404)
	if err := app.voice.PurgeVoicemail(ctx, tenant, agent, work.ID); err != routing.ErrNotFound {
		t.Fatal("non-admin purge", err)
	}
	call(reviewer, audio, nil, 404)
	grant := func(allow bool) {
		call(admin, "/api/admin/voicemail/quality-queues", map[string]any{"queueId": work.QueueID, "reviewerId": quality.UserID, "allow": allow}, 204)
	}
	grant(true)
	if !bytes.Contains(call(reviewer, "/api/quality/voicemails", nil, 200), []byte(work.ID)) ||
		!bytes.HasPrefix(call(reviewer, audio, nil, 200), []byte("RIFF")) {
		t.Fatal("missing authorized review or audio")
	}
	grant(false)
	call(reviewer, audio, nil, 404)
	grant(true)
	for range 2 {
		call(admin, purge, struct{}{}, 204)
	}
	call(reviewer, audio, nil, 404)
	t.Log("verified recipient-only return, no-answer, wrap, completion, quality grant, revocation and purge")
}
