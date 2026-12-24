package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

func TestInstalledNoAnswerDisposableMTLS(t *testing.T) {
	cloneID := os.Getenv("V2_NO_ANSWER_MTLS_CLONE_ID")
	if cloneID == "" {
		t.Skip("requires an exact disposable no-answer PostgreSQL clone")
	}
	ctx := t.Context()
	ownerConfig, err := pgx.ParseConfig(os.Getenv("V2_CALL_LATER_CHROME_BOOTSTRAP_DSN"))
	if err != nil || ownerConfig.Host != "127.0.0.1" || ownerConfig.Port != 29348 || ownerConfig.Database != "poutine_v2" || ownerConfig.User != "v2_bootstrap" {
		t.Fatal("expected the exact isolated no-answer PostgreSQL endpoint")
	}
	owner := stdlib.OpenDB(*ownerConfig)
	defer owner.Close()
	var exact bool
	err = owner.QueryRowContext(ctx, `SELECT system_identifier::text=$1 AND system_identifier<>7714077369538420775 FROM pg_control_system()`, cloneID).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("refusing a database outside the exact disposable clone", err)
	}
	openRole := func(role, passwordEnv string) *sql.DB {
		t.Helper()
		config := ownerConfig.Copy()
		config.User, config.Password = role, os.Getenv(passwordEnv)
		if config.Password == "" || config.Password == ownerConfig.Password {
			t.Fatal("each fixture actor requires its own credential")
		}
		db := stdlib.OpenDB(*config)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	routing := openRole("v2_routing", "V2_CALL_LATER_CHROME_ROUTING_PASSWORD")
	if err := requireCallbackNoAnswerReceiptCatalog(ctx, routing, true); err != nil {
		t.Fatal(err)
	}
	root, roots, issue := newPreflightTestPKI(t)
	transport := &callbackNoAnswerReceiptTransport{clientCA: root, apply: true}
	var clients [len(callbackNoAnswerLanes)]*http.Client
	for index, lane := range callbackNoAnswerLanes {
		transport.dbs[index] = openRole(lane.role, "V2_NO_ANSWER_MTLS_"+lane.actor+"_PASSWORD")
		cert := issue(lane.purpose, x509.ExtKeyUsageClientAuth)
		transport.leaves[index] = sha256.Sum256(cert.Certificate[0])
		clients[index] = &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{cert},
		}}}
		defer clients[index].CloseIdleConnections()
	}
	seed, err := os.ReadFile(os.Getenv("V2_NO_ANSWER_MTLS_SEED"))
	if err != nil {
		t.Fatal("read the scope-pinned disposable no-answer fixture", err)
	}
	fixtureSQL := string(seed)
	native, stationProof, recipientProof := readDisposableNativeNoAnswerEvidence(t)
	if native != nil {
		const placeholder = "decode('','hex')"
		if strings.Count(fixtureSQL, placeholder) != 1 {
			t.Fatal("disposable fixture has no unique native witness parameter")
		}
		fixtureSQL = strings.Replace(fixtureSQL, placeholder, "decode('"+hex.EncodeToString(native)+"','hex')", 1)
	}
	for index, marker := range []byte{'1', '2', '3'} {
		old := strings.Repeat(string(marker), 64)
		if !strings.Contains(fixtureSQL, old) {
			t.Fatal("disposable fixture did not supply one pin per purpose")
		}
		fixtureSQL = strings.ReplaceAll(fixtureSQL, old, hex.EncodeToString(transport.leaves[index][:]))
	}
	if _, err := owner.ExecContext(ctx, fixtureSQL); err != nil {
		t.Fatal("seed the exact disposable no-answer fixture", err)
	}
	var stationBody, recipientBody []byte
	if err := owner.QueryRowContext(ctx, `SELECT station_body,recipient_body FROM public.callback_no_answer_test_payload`).Scan(&stationBody, &recipientBody); err != nil {
		t.Fatal("read outbound no-answer receipt fixture bodies", err)
	}
	var station voicewire.CallbackNoAnswerStation
	var recipient voicewire.CallbackNoAnswerRecipient
	if json.Unmarshal(stationBody, &station) != nil || json.Unmarshal(recipientBody, &recipient) != nil ||
		!station.Valid() || !recipient.Valid() || station.CallbackNoAnswerScope != recipient.CallbackNoAnswerScope {
		t.Fatal("malformed scoped receipt fixture")
	}
	transport.scope = callbackPhysicalEndScope{tenant: station.Tenant, runtime: station.Runtime}
	app := &application{callbackNoAnswerReceipts: transport}
	server := httptest.NewUnstartedServer(app.privateVoiceHandler(http.NotFoundHandler()))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots,
		Certificates: []tls.Certificate{issue("127.0.0.1", x509.ExtKeyUsageServerAuth)}, VerifyConnection: app.verifyPrivateVoiceTLS}
	server.StartTLS()
	defer server.Close()
	if native != nil {
		if !bytes.Equal(stationBody, stationProof) || !bytes.Equal(recipientBody, recipientProof) ||
			!bytes.Equal(stationBody, marshalNoAnswerFixture(t, station)) || !bytes.Equal(recipientBody, marshalNoAnswerFixture(t, recipient)) {
			t.Fatal("the seeded wire bodies differ from the exact canonical native receipts")
		}
	} else {
		stationBody = marshalNoAnswerFixture(t, station)
		recipientBody = marshalNoAnswerFixture(t, recipient)
	}
	stationHash, recipientHash := sha256.Sum256(stationBody), sha256.Sum256(recipientBody)
	input := voicewire.CallbackNoAnswerApply{Tenant: station.Tenant, Attempt: station.Attempt, Runtime: station.Runtime,
		StationDigest: hex.EncodeToString(stationHash[:]), RecipientDigest: hex.EncodeToString(recipientHash[:])}
	applyBody := marshalNoAnswerFixture(t, input)
	post := func(index int, path string, body []byte, status int, out any) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Host = voicewire.ServerName
		request.Header.Set("Content-Type", "application/json")
		reply, err := clients[index].Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer reply.Body.Close()
		if reply.StatusCode != status || reply.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: expected %d and no-store, got %d", path, status, reply.StatusCode)
		}
		if out != nil {
			if err := json.NewDecoder(reply.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	post(0, voicewire.CallbackNoAnswerApplyPath, applyBody, 403, nil)
	post(2, voicewire.CallbackNoAnswerApplyPath, applyBody, 403, nil)
	var stationAck, recipientAck voicewire.CallbackNoAnswerReceipt
	post(0, voicewire.CallbackNoAnswerStationPath, stationBody, 200, &stationAck)
	post(2, voicewire.CallbackNoAnswerApplyPath, applyBody, 403, nil)
	post(1, voicewire.CallbackNoAnswerRecipientPath, recipientBody, 200, &recipientAck)
	if stationAck.Outcome != "stored" || recipientAck.Outcome != "stored" || !stationAck.Matches(stationBody) || !recipientAck.Matches(recipientBody) {
		t.Fatal("the two witness acknowledgments did not match their original bodies")
	}
	var stored, replay voicewire.CallbackNoAnswerApplyReceipt
	post(2, voicewire.CallbackNoAnswerApplyPath, applyBody, 200, &stored)
	post(2, voicewire.CallbackNoAnswerApplyPath, applyBody, 200, &replay)
	if !stored.Valid() || !replay.Valid() || stored.Outcome != "stored" || replay.Outcome != "replayed" ||
		stored.State != "callback_deferred" || stored.CustomerAttemptCount != 1 || replay.InteractionID != stored.InteractionID ||
		replay.Revision != stored.Revision || replay.CustomerAttemptCount != stored.CustomerAttemptCount ||
		!replay.OccurredAt.Equal(stored.OccurredAt) || replay.DueAt == nil || !replay.DueAt.Equal(*stored.DueAt) {
		t.Fatal("a unique durable customer deferral and its exact replay were not returned")
	}
	verifyInstalledNoAnswerDeferral(t, owner, input, stored)
	if native != nil {
		t.Logf("native station/recipient attempt %s committed through separate witnesses and applier on the original receipt bytes", input.Attempt)
	}
}

func readDisposableNativeNoAnswerEvidence(t *testing.T) (envelope, station, recipient []byte) {
	t.Helper()
	path := os.Getenv("V2_NO_ANSWER_MTLS_NATIVE_EVIDENCE")
	if path == "" {
		return nil, nil, nil
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("read native proof export:", err)
	}
	if bytes.HasPrefix(contents, []byte{0xff, 0xfe}) {
		// Windows PowerShell writes its redirected fixture log as UTF-16LE.
		contents = contents[2:]
		if len(contents)%2 != 0 {
			t.Fatal("incomplete UTF-16LE native proof export")
		}
		codeUnits := make([]uint16, len(contents)/2)
		for index := range codeUnits {
			codeUnits[index] = binary.LittleEndian.Uint16(contents[2*index:])
		}
		contents = []byte(string(utf16.Decode(codeUnits)))
	}
	const marker = "PHYSICAL_NO_ANSWER_EVIDENCE "
	for _, line := range bytes.Split(contents, []byte{'\n'}) {
		if record, ok := bytes.CutPrefix(line, []byte(marker)); ok {
			if envelope != nil {
				t.Fatal("native proof export has multiple receipt pairs")
			}
			envelope = bytes.TrimSuffix(record, []byte{'\r'})
		}
	}
	var payload struct {
		Station   json.RawMessage `json:"station"`
		Recipient json.RawMessage `json:"recipient"`
	}
	if json.Unmarshal(envelope, &payload) != nil || len(payload.Station) == 0 || len(payload.Recipient) == 0 {
		t.Fatal("native proof export lacks a complete station and recipient pair")
	}
	return envelope, payload.Station, payload.Recipient
}

func marshalNoAnswerFixture(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func verifyInstalledNoAnswerDeferral(t *testing.T, owner *sql.DB, input voicewire.CallbackNoAnswerApply, result voicewire.CallbackNoAnswerApplyReceipt) {
	t.Helper()
	var exact bool
	err := owner.QueryRowContext(t.Context(), `SELECT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes a
		JOIN v2_voice.callback_local_deferral_episodes e USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_local_deferral_due d ON (d.tenant_id,d.interaction_id,d.revision)=(e.tenant_id,e.interaction_id,e.deferred_revision)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.revision)=(e.tenant_id,e.interaction_id,e.deferred_revision)
		WHERE (a.tenant_id,a.attempt_id,a.interaction_id,a.revision,a.due_at)=($1,$2,$3,$4,$5) AND e.source_kind='no_answer'
		AND a.customer_attempt_count=1 AND i.assigned_agent_id IS NULL AND i.enqueued_at=e.original_enqueued_at
		AND (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipts r WHERE (r.tenant_id,r.attempt_id)=(a.tenant_id,a.attempt_id))=2
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision)=(i.tenant_id,i.id,i.revision))=1)`,
		input.Tenant, input.Attempt, result.InteractionID, result.Revision, result.DueAt).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("independent readback did not confirm the two receipts, one outbox event, deferred rank and capacity release", err)
	}
}
