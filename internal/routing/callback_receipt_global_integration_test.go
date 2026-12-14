//go:build callbackstationqa

package routing

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"net/http"
	"os"
	"testing"

	"projectpoutinev2/internal/callbackreceipt"
)

func TestCallbackReceiptGlobalIdentityPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_RECEIPT_INGRESS") != "1" {
		t.Skip("requires the disposable authenticated callback receipt ingress")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	runtime := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	first := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, router, 0))
	first.begin(t)
	// The lab permits one enabled binding. The first recorded attempt remains
	// authoritative historical evidence after its binding is disabled.
	first.exec(t, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
		WHERE tenant_id=$1 AND generation=$2`, first.tenant, first.binding)
	second := startCallbackJoinFixture(t, newCallbackStationFixtureOnCore(t, ctx, owner, router, 0, first.scope.Station.SwitchCore))
	second.park.Sequence++
	second.begin(t)
	if first.tenant == second.tenant || first.scope.Station.SwitchCore != second.scope.Station.SwitchCore {
		t.Fatal("fixture did not create distinct tenants on the same switch boot")
	}

	ca := newCallbackReceiptTestCA(t)
	serverLeaf := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	srv := newCallbackReceiptTestServer(t, serverLeaf, ca.roots(), callbackreceipt.NewHandler(runtime, callbackreceipt.ReceiverName))
	newWitness := func(f callbackJoinFixture) (*http.Client, callbackreceipt.Receipt) {
		t.Helper()
		leaf := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
		fingerprint := sha256.Sum256(leaf.Leaf.Raw)
		f.exec(t, `INSERT INTO v2_voice.callback_receipt_pilot_registry
			(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
			SELECT oid,$1,$2,$3,true,$4,$5 FROM pg_catalog.pg_roles WHERE rolname=$6`,
			fingerprint[:], f.tenant, f.reservation.AttemptID, leaf.Leaf.NotBefore, leaf.Leaf.NotAfter, callbackReceiptRuntimeLogin)
		scope := callbackreceipt.Scope{
			Tenant: f.tenant, Binding: f.binding, Observation: f.scope.Station.ObservationID,
			Runtime: f.scope.Station.RuntimeID, AdapterBoot: f.scope.Station.AdapterBoot, SwitchCore: f.scope.Station.SwitchCore,
			Attempt: f.reservation.AttemptID, Station: f.scope.StationLeg, Recipient: f.scope.RecipientLeg,
			TokenDigest: hex.EncodeToString(f.scope.TokenDigest[:]), Deadline: f.reservation.Deadline,
			ParkAt: f.park.At, ParkSequence: uint64(f.park.Sequence),
		}
		receipt := callbackReceiptFixtureFact(t, f, scope, "station_terminal", 30, scope.Station, "")
		return newCallbackReceiptTestClient(t, srv, leaf, ca.roots()), receipt
	}
	firstClient, firstReceipt := newWitness(first)
	secondClient, secondReceipt := newWitness(second)
	firstBody := callbackReceiptFixtureBody(t, firstReceipt)
	secondBody := callbackReceiptFixtureBody(t, secondReceipt)
	assertCallbackReceiptSent(t, ctx, firstClient, firstReceipt, "stored")
	assertCallbackReceiptHTTPStatus(t, ctx, secondClient, firstBody, http.StatusForbidden, nil)
	assertCallbackReceiptHTTPStatus(t, ctx, firstClient, secondBody, http.StatusForbidden, nil)
	assertCallbackReceiptHTTPStatus(t, ctx, secondClient, secondBody, http.StatusConflict, nil)
	assertCallbackReceiptInboxCount(t, first, 1)
	assertCallbackReceiptInboxCount(t, second, 0)

	secondReceipt.Sequence++
	assertCallbackReceiptSent(t, ctx, secondClient, secondReceipt, "stored")
	assertCallbackReceiptSent(t, ctx, firstClient, firstReceipt, "replayed")
	assertCallbackReceiptInboxCount(t, first, 1)
	assertCallbackReceiptInboxCount(t, second, 1)
	first.assertCapacityHeld(t)
	second.assertCapacityHeld(t)
}
