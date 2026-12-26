package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/routing"
)

// INT-4/5, EVT-3. Called only from TestRouterJSON's disposable --history
// fixture. Exercise the shipping binaries, broker permissions and durable
// consumer across an unacknowledged publish and actual process replacement.
func testReceiptHistory(t *testing.T, password string, role func(string) *sql.DB,
	call func(string, string, int, any), tenant string, first routing.IntakeReceipt,
	submitOther func() routing.IntakeReceipt) func() {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wait := func(what string, ready func() bool) {
		t.Helper()
		until := time.Now().Add(12 * time.Second)
		for !ready() {
			if time.Now().After(until) {
				t.Fatal("timed out waiting for " + what)
			}
			time.Sleep(75 * time.Millisecond)
		}
	}
	start := func(cmd *exec.Cmd) func() {
		check(cmd.Start())
		stop := func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		t.Cleanup(stop)
		return stop
	}

	const url = "nats://127.0.0.1:4222"
	dir := t.TempDir()
	broker := func() func() {
		return start(exec.CommandContext(ctx, "/tmp/nats-server", "-c", "/tmp/nats.conf", "-a", "127.0.0.1", "-js", "-sd", dir))
	}
	connect := func() jetstream.JetStream {
		var nc *nats.Conn
		wait("JetStream", func() bool {
			var err error
			nc, err = nats.Connect(url, nats.UserInfo("foundation", "FOUNDATION"+password), nats.NoReconnect(), nats.Timeout(time.Second))
			return err == nil
		})
		t.Cleanup(nc.Close)
		js, err := jetstream.New(nc)
		check(err)
		return js
	}
	client := &http.Client{Timeout: time.Second}
	health := func(port, status int) bool {
		res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == status
	}
	worker := func(mode string, port int) func() {
		user := "history_" + mode
		secret := strings.ToUpper(mode)
		if mode == "bootstrap" {
			user, secret = "foundation", "FOUNDATION"
		}
		addr := fmt.Sprintf("127.0.0.1:%d", port)
		cmd := exec.CommandContext(ctx, "/tmp/events")
		cmd.Env = []string{"EVENT_MODE=" + mode, "EVENT_HEALTH_ADDR=" + addr, "NATS_URL=" + url, "NATS_USER=" + user,
			"NATS_PASSWORD=" + secret + password, "EVENT_DB=host=/var/run/postgresql dbname=ppv2_taskrouter_qa user=v2_event_" + mode + " sslmode=disable"}
		if mode == "bootstrap" {
			check(cmd.Run())
			return nil
		}
		stop := start(cmd)
		wait(mode+" readiness", func() bool { return health(port, http.StatusNoContent) })
		return stop
	}

	stopBroker := broker()
	js := connect()
	worker("bootstrap", 0)
	owner := role("postgres")
	guard, err := os.ReadFile("/tmp/Require-IntakeDrained.sql")
	check(err)
	assertGuard := func(reason string) {
		t.Helper()
		tx, err := owner.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		check(err)
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, string(guard))
		if reason == "" {
			check(err)
		} else if err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("unexpected intake release guard result: %v", err)
		}
	}
	assertGuard("pending intake to reach the Router")
	reporting := operations.New(nil, nil, role("v2_ops_reporting"))
	assertStage := func(entered int64) {
		t.Helper()
		var rows struct{ Events []history.Event }
		wait("Admin History", func() bool {
			call("admin/history", "", 200, &rows)
			return len(rows.Events) >= int(entered)+1
		})
		if len(rows.Events) != int(entered)+1 {
			t.Fatal("unexpected history count")
		}
		r := rows.Events[entered]
		if r.InteractionID != first.ID || r.EventID != first.EventID || r.Kind != "task.received" || r.Revision != 0 || !r.OccurredAt.Equal(first.ReceivedAt) {
			t.Fatal("Admin History lost the committed receipt")
		}
		if e := rows.Events[0]; entered == 1 && (e.Kind != "interaction.enqueued" || e.Revision != 1 || e.InteractionID != first.ID) {
			t.Fatal("unexpected admission")
		}
		report, err := reporting.Report(ctx, tenant, first.ReceivedAt.Add(-time.Hour), first.ReceivedAt.Add(time.Hour))
		check(err)
		if report.Entered != entered || report.QueueVisits != entered || int64(len(report.Queues)) != entered || report.Wait.Measured != 0 || report.LatestReceivedAt == nil {
			t.Fatal("receipt changed reporting cohorts or freshness")
		}
		// HRP-3. Follow the same real intake through loss of the publish
		// acknowledgement and projector replacement. The receipt stays one
		// row and becomes linked only when admission has reached History.
		stamp := first.ReceivedAt.UTC()
		filter := operations.RecordFilter{View: "receipts", TaskID: first.ID, Zone: "UTC",
			From: stamp.Format(time.DateOnly), To: stamp.AddDate(0, 0, 2).Format(time.DateOnly)}
		receipts, err := reporting.Records(ctx, tenant, filter)
		check(err)
		if len(receipts.Rows) != 1 || !receipts.Rows[0].At.Equal(stamp) || (receipts.Rows[0].AdmittedAt != nil) != (entered == 1) {
			t.Fatal("receipt search lost identity or inferred admission")
		}
		filter.View = "visits"
		visits, err := reporting.Records(ctx, tenant, filter)
		check(err)
		if int64(len(visits.Rows)) != entered || (entered == 1 && visits.Rows[0].QueueID != first.QueueID) {
			t.Fatal("queue visit search disagrees with admission")
		}
	}
	// Lose the ACK after the broker has accepted the real event. No delivery
	// marker can survive that error. The next worker must publish the same ID.
	lost := errors.New("simulated uncertain publish")
	var sequence uint64
	_, err = history.RelayOne(ctx, role("v2_event_relay"), tenant, func(ctx context.Context, e history.Event) (int64, error) {
		body, err := json.Marshal(e)
		check(err)
		want, err := json.Marshal(history.Event{Version: 1, TenantID: tenant, InteractionID: first.ID, EventID: first.EventID,
			Kind: "task.received", OccurredAt: first.ReceivedAt.UTC(), Revision: 0})
		check(err)
		if !bytes.Equal(body, want) || e.Subject() != "tenant."+tenant+".routing.task.received" {
			t.Fatal("incorrect receipt envelope")
		}
		ack, err := js.Publish(ctx, e.Subject(), body, jetstream.WithMsgID(e.EventID), jetstream.WithExpectStream(history.Stream))
		check(err)
		sequence = ack.Sequence
		return 0, lost
	})
	if !errors.Is(err, lost) || sequence == 0 {
		t.Fatal("uncertain receipt was not retried")
	}
	marked := func(id string) int64 {
		var seq int64
		check(owner.QueryRowContext(ctx, "SELECT coalesce(history_sequence,0) FROM v2_routing.intake_outbox WHERE event_id=$1", id).Scan(&seq))
		return seq
	}
	if marked(first.EventID) != 0 {
		t.Fatal("premature acknowledgement")
	}
	stopProjector := worker("projector", 8181)
	stopRelay := worker("relay", 8182)
	wait("deduplicated receipt ACK", func() bool { return marked(first.EventID) == int64(sequence) })
	assertStage(0)

	// A second tenant reuses the same external ID while the broker is down.
	// Lose the projector, reconnect the first relay and add another replica.
	stopProjector()
	stopBroker()
	wait("relay disconnect", func() bool { return health(8182, http.StatusServiceUnavailable) })
	second := submitOther()
	if second.ID == first.ID || second.EventID == first.EventID || marked(second.EventID) != 0 {
		t.Fatal("broker outage changed intake isolation or acknowledgement")
	}
	return func() {
		assertGuard("pending intake history publication")
		// Hold both tenants' relay fences until both replicas have connected.
		// Their backlog must include the enqueue accepted during the outage.
		tx, err := owner.BeginTx(ctx, nil)
		check(err)
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(id::text,817534)) FROM v2_identity.tenants")
		check(err)
		broker()
		js = connect()
		worker("relay", 8183)
		wait("first relay reconnect", func() bool { return health(8182, http.StatusNoContent) })
		check(tx.Commit())
		wait("broker recovery", func() bool { return marked(second.EventID) > 0 })
		stopRelay()
		worker("projector", 8181)
		assertStage(1)
		wait("both tenants projected", func() bool {
			var n int
			check(owner.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.intake_outbox i
 JOIN v2_history.events r ON r.tenant_id=i.tenant_id AND r.event_id=i.event_id AND r.interaction_id=i.id
    AND r.kind='task.received' AND r.revision=0 AND r.stream_sequence=i.history_sequence
 JOIN v2_history.events e ON e.tenant_id=i.tenant_id AND e.interaction_id=i.id AND e.kind='interaction.enqueued'
    AND e.revision=1 AND e.stream_sequence>r.stream_sequence
 WHERE i.history_required AND i.delivered_at IS NOT NULL`).Scan(&n))
			return n == 2
		})
		stream, err := js.Stream(ctx, history.Stream)
		check(err)
		info, err := stream.Info(ctx)
		check(err)
		if info.State.Msgs != 4 {
			t.Fatal("expected one receipt and one enqueue per tenant")
		}
		message, err := stream.GetMsg(ctx, uint64(marked(second.EventID)))
		check(err)
		var event history.Event
		check(json.Unmarshal(message.Data, &event))
		safe, err := json.Marshal(history.Event{Version: 1, TenantID: event.TenantID, InteractionID: second.ID,
			EventID: second.EventID, OccurredAt: second.ReceivedAt.UTC(), Kind: "task.received", Revision: 0})
		check(err)
		if event.TenantID == tenant || !bytes.Equal(message.Data, safe) || message.Subject != event.Subject() || message.Header.Get("Nats-Msg-Id") != second.EventID {
			t.Fatal("unexpected receipt identity, fields or message ID on the broker")
		}
		assertGuard("")
		t.Log("INT-4/5 EVT-3: 2 tenants, 4 ordered events, lost ACK, broker restart, 1-2-1 relay workers, projector replacement and report counts verified")
	}
}
