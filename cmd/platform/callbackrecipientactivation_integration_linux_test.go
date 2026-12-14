//go:build callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

func TestCallbackRecipientActivationPrivatePostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_RECIPIENT_ACTIVATION_QA") != "1" {
		t.Skip("requires an isolated copy of the installed Station activation catalog")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	owner := recipientActivationQAOwner(t, ctx)
	openRole := func(role string, login bool) string {
		t.Helper()
		var sealed bool
		if err := owner.QueryRowContext(ctx, `SELECT NOT rolcanlogin AND rolpassword IS NULL FROM pg_authid WHERE rolname=$1`, role).Scan(&sealed); err != nil || !sealed {
			t.Fatalf("unexpected sealed role preimage for %s: %v", role, err)
		}
		random := sha256.Sum256([]byte(stationServiceFixtureUUID(t) + stationServiceFixtureUUID(t)))
		secret := hex.EncodeToString(random[:])
		stationServiceFixtureExec(t, ctx, owner, "ALTER ROLE "+role+" PASSWORD '"+secret+"'")
		if login {
			stationServiceFixtureExec(t, ctx, owner, "ALTER ROLE "+role+" LOGIN")
		}
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, err := owner.ExecContext(cleanup, "ALTER ROLE "+role+" NOLOGIN PASSWORD NULL"); err != nil {
				t.Errorf("reseal disposable actor %s: %v", role, err)
			}
		})
		return "postgres://" + role + ":" + secret + "@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
	}
	controlDSN := openRole(callbackBrowserLinkControlRole, true)
	database, err := pgx.ParseConfig(controlDSN)
	if err != nil {
		t.Fatal("could not use the exact control profile")
	}
	control := stdlib.OpenDB(*database)
	t.Cleanup(func() { _ = control.Close() })

	tenant, runtime := stationServiceFixtureUUID(t), stationServiceFixtureUUID(t)
	link := &callbackBrowserLinkService{tenant: tenant, control: control, activation: &callbackBrowserActivation{runtime: runtime}}
	station := &callbackStationService{browserLink: link, activation: &callbackStationActivation{tenant: tenant, runtime: runtime}}
	dedicated, wrongRoot := newBrowserLinkFixturePKI(t), newBrowserLinkFixturePKI(t)
	pemPath := filepath.Join(t.TempDir(), "recipient-root.pem")
	if err := os.WriteFile(pemPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: dedicated.issuer.Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(recipientActivationProfileEnv, "installed-local")
	t.Setenv(recipientActivationCAEnv, pemPath)
	t.Setenv(callbackBrowserBindingDBEnv, controlDSN)
	t.Setenv(browserActivationDBEnv, openRole(callbackBrowserLinkRuntimeRole, false))
	t.Setenv(stationActivationClaimDBEnv, openRole(callbackStationServiceExecutor, false))
	t.Setenv(stationActivationWitnessDBEnv, openRole(callbackStationServiceWitness, false))

	var leaves [len(callbackRecipientActivationLanes)]tls.Certificate
	var addresses [len(callbackRecipientActivationLanes)]string
	for index, lane := range callbackRecipientActivationLanes {
		leaves[index] = dedicated.issue(lane.purpose, x509.ExtKeyUsageClientAuth)
		pin := sha256.Sum256(leaves[index].Certificate[0])
		addresses[index] = openRole(lane.role, false)
		t.Setenv(recipientActivationActorEnv(lane.actor, "DB"), addresses[index])
		t.Setenv(recipientActivationActorEnv(lane.actor, "LEAF_SHA256"), hex.EncodeToString(pin[:]))
	}
	activation, err := configuredCallbackRecipientActivation(ctx, link, station)
	if err != nil || activation == nil {
		t.Fatalf("recipient startup with all four actor logins sealed: %v", err)
	}
	t.Cleanup(activation.close)
	if err := activation.addClientCA(wrongRoot.ca, nil); err != nil {
		t.Fatal(err)
	}
	dedicated.ca.AddCert(wrongRoot.issuer)
	app := &application{callbackRecipientActivation: activation}
	server := startBrowserLinkFixturePrivate(t, wrongRoot, app.privateVoiceHandler(http.NotFoundHandler()), app.verifyPrivateVoiceTLS, nil)

	post := func(leaf tls.Certificate, path string, value any) (browserLinkFixtureResponse, error) {
		return browserLinkFixturePost(ctx, dedicated.client(t, leaf), server, voicewire.ServerName, path, nil, value, false)
	}
	for index, lane := range callbackRecipientActivationLanes {
		stationServiceFixtureExec(t, ctx, owner, "ALTER ROLE "+lane.role+" LOGIN")
		var exact bool
		err := activation.dbs[index].QueryRowContext(ctx, `SELECT current_user=$1 AND session_user=$1
			AND inet_server_addr()='127.0.0.1' AND has_function_privilege(current_user,$2,'EXECUTE')
			AND NOT has_table_privilege(current_user,'v2_voice.callback_custody_preparations','SELECT')`,
			lane.role, lane.procedure).Scan(&exact)
		if err != nil || !exact {
			t.Fatalf("%s did not use its own PostgreSQL procedure and SCRAM login: %v", lane.actor, err)
		}
		for other, peer := range callbackRecipientActivationLanes {
			if index == other {
				continue
			}
			err := activation.dbs[index].QueryRowContext(ctx, "SELECT has_function_privilege(current_user,$1,'EXECUTE')", peer.procedure).Scan(&exact)
			if err != nil || exact {
				t.Fatalf("%s reached the %s procedure: %v", lane.actor, peer.actor, err)
			}
			reply, err := post(leaves[other], lane.path, struct{}{})
			if err != nil || reply.code != http.StatusForbidden || len(reply.body) != 0 {
				t.Fatalf("%s leaf reached %s: HTTP %d, %v", peer.actor, lane.actor, reply.code, err)
			}
		}
		for _, pki := range []browserLinkFixturePKI{dedicated, wrongRoot} {
			reply, err := post(pki.issue(lane.purpose, x509.ExtKeyUsageClientAuth), lane.path, struct{}{})
			if err == nil && (reply.code != http.StatusForbidden || len(reply.body) != 0) {
				t.Fatalf("%s accepted an unpinned or wrong-root leaf: HTTP %d", lane.actor, reply.code)
			}
		}
		reply, err := post(leaves[index], lane.path, struct{}{})
		if err != nil || reply.code != http.StatusBadRequest {
			t.Fatalf("the exact %s caller did not reach request validation: HTTP %d, %v", lane.actor, reply.code, err)
		}
	}
	reply, err := post(leaves[3], voicewire.CallbackCustodyTransferPath, struct{}{})
	if err != nil || reply.code != http.StatusForbidden || len(reply.body) != 0 {
		t.Fatal("physical transfer leaf reached the generic custody transfer route")
	}
	t.Run("browser-linked Park to lost physical transfer and exact replay", func(t *testing.T) {
		config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_RECIPIENT_QA_DSN"))
		if err != nil {
			t.Fatal("could not reopen the already-proven scratch database")
		}
		for _, role := range []string{callbackBrowserLinkRuntimeRole, callbackStationServiceExecutor, callbackStationServiceWitness} {
			stationServiceFixtureExec(t, ctx, owner, "ALTER ROLE "+role+" LOGIN")
		}
		// Only the setup stage uses legacy test-only browser grants. The four
		// recipient actor procedures and grants retain their captured preimage.
		stationServiceFixtureExec(t, ctx, owner, `GRANT EXECUTE ON FUNCTION
			v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) TO v2_routing`)
		stationServiceFixtureExec(t, ctx, owner, `GRANT EXECUTE ON FUNCTION
			v2_voice.advance_callback_browser_link_epoch(uuid) TO v2_callback_browser_link_control`)
		stationServiceFixtureExec(t, ctx, owner, `GRANT EXECUTE ON FUNCTION
			v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)
			TO v2_callback_browser_link_runtime`)
		f := newRecipientEligibilityFixture(t, ctx, owner, config, callbackParkCheckpointRole, callbackRecipientEligibilityRole,
			voicewire.CallbackStationParkWitnessName, voicewire.CallbackRecipientEligibilityName)
		f.private.Close()
		for _, index := range []int{0, 1} {
			login, err := pgx.ParseConfig(addresses[index])
			if err != nil {
				t.Fatal("could not restore the recipient actor credential after browser fixture setup")
			}
			stationServiceFixtureExec(t, ctx, owner, "ALTER ROLE "+login.User+" PASSWORD '"+login.Password+"'")
		}
		testActivation := *activation
		testActivation.scope = callbackPhysicalEndScope{tenant: f.station.tenant, runtime: f.station.runtime}
		recipientApp := &application{callbackRecipientActivation: &testActivation}
		f.pki = dedicated
		f.private = startBrowserLinkFixturePrivate(t, wrongRoot, recipientApp.privateVoiceHandler(http.NotFoundHandler()), recipientApp.verifyPrivateVoiceTLS, f.lost)
		recipientActivationQAFlow(t, f, leaves)
	})
}

func recipientActivationQAFlow(t *testing.T, f *recipientEligibilityFixture,
	leaves [len(callbackRecipientActivationLanes)]tls.Certificate) {
	t.Helper()
	lanes := callbackRecipientActivationLanes
	f.parkLeaf, f.eligibleLeaf = leaves[0], leaves[1]
	park, eligible := f.prepareRecipient()
	plan := sha256.Sum256([]byte(stationServiceFixtureUUID(t)))
	proof := sha256.Sum256([]byte(stationServiceFixtureUUID(t)))
	ready := sha256.Sum256(proof[:])
	nonce := stationServiceFixtureUUID(t)
	witness, transfer := sha256.Sum256(leaves[2].Certificate[0]), sha256.Sum256(leaves[3].Certificate[0])
	stationServiceFixtureExec(t, f.ctx, f.owner, `INSERT INTO v2_voice.callback_custody_preparations
		(tenant_id,attempt_id,runtime_id,request_id,recipient_id,plan_digest,challenge,witness_leaf_fingerprint,
		 transfer_leaf_fingerprint,witness_role_oid,transfer_role_oid,proof_source,readiness_nonce,readiness_digest,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,pg_catalog.to_regrole($10)::oid,pg_catalog.to_regrole($11)::oid,
		 'physical-admission-v1',$12,$13,true,clock_timestamp(),clock_timestamp()+interval '1 minute')`,
		park.Tenant, park.Attempt, park.Runtime, eligible.Request, eligible.Recipient, plan[:], park.Challenge,
		witness[:], transfer[:], lanes[2].role, lanes[3].role, nonce, ready[:])
	park.ObservedAt = stationServiceFixtureClock(t, f.ctx, f.owner)
	wrongPark := park
	wrongPark.Runtime = stationServiceFixtureUUID(t)
	f.privatePost(leaves[0], lanes[0].path, wrongPark, http.StatusForbidden)
	eligible.ParkDigest = f.parkRecord(park).Digest
	var eligibility voicewire.CallbackRecipientEligibilityResponse
	if err := json.Unmarshal(f.privatePost(leaves[1], lanes[1].path, eligible, http.StatusOK), &eligibility); err != nil || eligibility.Outcome != "stored" || !voicewire.IsUUID(eligibility.EligibilityID) || eligibility.ExpiresAt == nil {
		t.Fatal("exact Park checkpoint did not produce a live recipient eligibility")
	}
	attestation := voicewire.CallbackCustodyAttestation{Tenant: park.Tenant, Attempt: park.Attempt, Runtime: park.Runtime,
		SwitchCore: park.SwitchCore, AdapterBoot: park.AdapterBoot, ObservationID: park.ObservationID, Station: park.Leg,
		Recipient: eligible.Recipient, ParkSequence: park.Sequence, ParkRawAt: park.RawAt, ParkCommitAt: park.CommitAt,
		PlanDigest: hex.EncodeToString(plan[:]), Challenge: park.Challenge, ParkDigest: eligible.ParkDigest,
		EligibilityID: eligibility.EligibilityID, BoundAt: stationServiceFixtureClock(t, f.ctx, f.owner)}
	var report voicewire.CallbackCustodyAttestationResponse
	if err := json.Unmarshal(f.privatePost(leaves[2], lanes[2].path, attestation, http.StatusOK), &report); err != nil || report.Outcome != "stored" || report.RecordedAt == nil {
		t.Fatal("the physical witness did not commit the exact Park and live eligibility")
	}
	request := voicewire.CallbackPhysicalTransferRequest{Tenant: park.Tenant, Runtime: park.Runtime, Attempt: park.Attempt,
		Request: eligible.Request, EligibilityID: eligibility.EligibilityID, CustodyDigest: report.Digest,
		ReadinessNonce: nonce, ReadinessProof: hex.EncodeToString(proof[:])}
	var admitted voicewire.CallbackPhysicalTransferResponse
	if err := json.Unmarshal(f.privateDrop(leaves[3], lanes[3].path, request), &admitted); err != nil || !admitted.Matches(request) || admitted.SwitchCore != park.SwitchCore ||
		admitted.AdapterBoot != park.AdapterBoot || admitted.Station != park.Leg || admitted.Recipient != eligible.Recipient {
		t.Fatal("the transfer response loss did not follow one exact physical admission")
	}
	if replay := f.privatePost(leaves[3], lanes[3].path, request, http.StatusOK); string(replay) != custodyReplayOnly {
		t.Fatal("exact transfer replay returned execution authority")
	}
	f.countRows("callback_custody_attestations", 1)
	f.countRows("callback_custody_transfers", 1)
	f.countRows("callback_custody_execution_grants", 1)
	f.countRows("callback_custody_transfer_legs", 2)
	f.countRows("callback_joined_attempts", 1)
}

func recipientActivationQAOwner(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_RECIPIENT_QA_DSN"))
	system, oid := os.Getenv("V2_CALLBACK_RECIPIENT_QA_SYSTEM"), os.Getenv("V2_CALLBACK_RECIPIENT_QA_OID")
	if err != nil || config.User != "v2_bootstrap" || config.Database != "poutine_v2" || config.Host != "127.0.0.1" ||
		config.Port != 5432 || config.TLSConfig != nil || len(config.Fallbacks) != 0 || config.RuntimeParams["role"] != "" ||
		!regexp.MustCompile(`^[1-9][0-9]{9,19}$`).MatchString(system) || system == "7714077369538420775" ||
		!regexp.MustCompile(`^[1-9][0-9]{0,9}$`).MatchString(oid) || oid == "16384" {
		t.Fatal("recipient tests require the isolated PostgreSQL clone")
	}
	owner := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = owner.Close() })
	var exact bool
	err = owner.QueryRowContext(ctx, `SELECT session_user='v2_bootstrap' AND current_user='v2_bootstrap'
		AND (SELECT system_identifier::text FROM pg_control_system())=$1
		AND (SELECT oid::text FROM pg_database WHERE datname=current_database())=$2
		AND inet_server_addr()='127.0.0.1' AND inet_server_port()=5432
		AND EXISTS (SELECT FROM v2_voice.callback_sealed_station_activation_install
			WHERE wrapper_sha256='2249bafef46506ae21d4905d96941bbeab09fa03ddf217adc43d1ca08093da17'
			AND inputs_sha256='a081d194a239539b81b5fee3e36c3cee1825c99bf8113f027cc9fa99e6e4d753')`, system, oid).Scan(&exact)
	if err != nil || !exact {
		t.Fatalf("recipient clone did not prove its isolated database and activation receipt: %v", err)
	}
	return owner
}
