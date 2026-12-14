package operations

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// V2_VOICE_TEST_DSN must identify the isolated, migrated V2 database as its
// bootstrap role. All fixtures are uncommitted and rolled back.
func TestTransferReportPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("set V2_VOICE_TEST_DSN to the isolated V2 database")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the isolated V2 database")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal("cannot start the rollback-only V2 reporting transaction")
	}
	defer tx.Rollback()

	f := transferReportFixture{t: t, ctx: ctx, tx: tx}
	var now time.Time
	f.scan(`SELECT clock_timestamp()`, nil, &now)
	base := now.UTC().Add(-10 * time.Minute).Truncate(time.Second)
	tenant := f.tenant()
	otherTenant := f.tenant()
	source := f.queue(tenant, "Source")
	dest := f.queue(tenant, "Destination")
	legacy := f.queue(tenant, "Legacy")
	unknown := f.queue(tenant, "Unconfirmed")
	foreign := f.queue(otherTenant, "Destination")
	sourceSupervisor := f.supervisor(tenant)
	destSupervisor := f.supervisor(tenant)
	f.exec(`INSERT INTO v2_operations.supervisor_queues (tenant_id,supervisor_id,queue_id)
		VALUES ($1,$2,$3),($1,$2,$4),($1,$5,$6)`, tenant, sourceSupervisor, source, legacy, destSupervisor, dest)

	// Seed both event stores as though the projection has caught up. The
	// fixture needs only persisted task-to-queue mapping, so no voice intent
	// or call rows can influence historical results.
	origin := f.task(tenant, source)
	target := f.task(tenant, dest)
	f.events(tenant, origin, base,
		reportEvent{"interaction.enqueued", 0},
		reportEvent{"interaction.voice_bridged", 5},
		reportEvent{"interaction.voice_transferred", 14})
	f.events(tenant, target, base,
		reportEvent{"interaction.voice_transfer_arrived", 15},
		reportEvent{"interaction.voice_bridged", 18},
		reportEvent{"interaction.wrap_up", 29},
		reportEvent{"interaction.completed", 35})

	late := base.Add(2 * time.Minute)
	f.events(tenant, f.task(tenant, source), late,
		reportEvent{"interaction.enqueued", 0},
		reportEvent{"interaction.voice_bridged", 4},
		reportEvent{"interaction.voice_transferred", 11})
	f.events(tenant, f.task(tenant, dest), late,
		reportEvent{"interaction.voice_transfer_arrived", 12},
		reportEvent{"interaction.voice_timed_out", 24})
	f.events(tenant, f.task(tenant, unknown), late,
		reportEvent{"interaction.enqueued", 1},
		reportEvent{"interaction.voice_bridged", 6},
		reportEvent{"interaction.voice_wrap_unconfirmed", 30},
		reportEvent{"interaction.completed", 37})

	old := base.Add(4 * time.Minute)
	f.events(tenant, f.task(tenant, legacy), old,
		reportEvent{"interaction.enqueued", 0},
		reportEvent{"offer.accepted", 2},
		reportEvent{"interaction.wrap_up", 9},
		reportEvent{"interaction.completed", 13})
	f.events(otherTenant, f.task(otherTenant, foreign), base,
		reportEvent{"interaction.voice_transfer_arrived", 0},
		reportEvent{"interaction.voice_bridged", 3},
		reportEvent{"interaction.wrap_up", 8},
		reportEvent{"interaction.completed", 10})

	f.exec(`SET LOCAL ROLE v2_ops_reporting`)
	f.exec(`SELECT set_config('app.current_tenant',$1,true)`, tenant)
	f.count(`SELECT count(tenant_id) FROM v2_history.events WHERE tenant_id=$1`, 0, otherTenant)
	f.count(`SELECT count(tenant_id) FROM v2_routing.interactions WHERE tenant_id=$1`, 0, otherTenant)
	f.count(`SELECT count(tenant_id) FROM v2_routing.queues WHERE tenant_id=$1`, 0, otherTenant)

	report, queues := f.report(tenant, base, base.Add(time.Minute))
	if report.Entered != 1 || report.Completed != 1 || report.QueueVisits != 2 ||
		report.TransferArrivals != 1 || report.TransferOuts != 1 || len(queues) != 2 {
		t.Fatalf("transfer volume or tenant scope is incorrect: %#v, queues %#v", report, queues)
	}
	f.measure("final completion wait", report.Wait, 1, 3)
	f.measure("final completion handling", report.Handling, 1, 11)
	f.measure("final completion wrap", report.WrapUp, 1, 6)
	a, b := queues[source], queues[dest]
	if a.Visits != 1 || a.TransferArrivals != 0 || a.TransferOuts != 1 || a.Pickups != 1 ||
		b.Visits != 1 || b.TransferArrivals != 1 || b.TransferOuts != 0 || b.Pickups != 1 {
		t.Fatalf("source/destination have incorrect visit outcomes: source %#v, destination %#v", a, b)
	}
	f.measure("source wait", a.Wait, 1, 5)
	f.measure("source handling", a.Handling, 1, 9)
	f.measure("source wrap", a.WrapUp, 0, 0)
	f.measure("destination wait", b.Wait, 1, 3)
	f.measure("destination handling", b.Handling, 1, 11)
	f.measure("destination wrap", b.WrapUp, 1, 6)

	report, queues = f.report(tenant, base.Add(16*time.Second), base.Add(35*time.Second))
	if report.QueueVisits != 0 || report.Completed != 0 || len(queues) != 1 || queues[dest].Pickups != 1 {
		t.Fatalf("window edges or stage cohorts are incorrect: %#v, queues %#v", report, queues)
	}
	f.measure("pickup with prior-window arrival", queues[dest].Wait, 1, 3)
	f.measure("post-pickup handling without completion", queues[dest].Handling, 1, 11)
	f.measure("completion exactly at exclusive end", queues[dest].WrapUp, 0, 0)

	report, queues = f.report(tenant, late, late.Add(time.Minute))
	if report.VoiceTimedOut != 1 || report.VoiceInterrupted != 1 || report.Completed != 1 ||
		queues[dest].TransferArrivals != 1 || queues[dest].Pickups != 0 || queues[unknown].Pickups != 1 {
		t.Fatalf("unbridged or unconfirmed work is incorrectly counted: %#v, queues %#v", report, queues)
	}
	f.measure("unbridged destination wait", queues[dest].Wait, 0, 0)
	f.measure("unbridged destination handling", queues[dest].Handling, 0, 0)
	f.measure("unconfirmed media handling", queues[unknown].Handling, 0, 0)
	f.measure("unconfirmed work's actual wrap", queues[unknown].WrapUp, 1, 7)
	f.measure("unconfirmed overall handling", report.Handling, 0, 0)

	report, queues = f.report(tenant, old, old.Add(time.Minute))
	if report.Entered != 1 || report.Completed != 1 || report.QueueVisits != 1 ||
		report.TransferArrivals != 0 || report.TransferOuts != 0 || len(queues) != 1 || queues[legacy].Pickups != 1 {
		t.Fatalf("legacy work no longer counts normally: %#v, queues %#v", report, queues)
	}
	f.measure("legacy wait", queues[legacy].Wait, 1, 2)
	f.measure("legacy handling", queues[legacy].Handling, 1, 7)
	f.measure("legacy wrap", queues[legacy].WrapUp, 1, 4)

	f.exec(`SET LOCAL ROLE v2_ops_supervisor`)
	f.exec(`SELECT set_config('app.current_supervisor',$1,true)`, sourceSupervisor)
	board, err := queueSnapshots(ctx, tx, tenant, sourceSupervisor, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(board) != 2 || board[0].ID != legacy || board[1].ID != source ||
		board[0].TransferOuts != 0 || board[1].TransferArrivals != 0 || board[1].TransferOuts != 2 {
		t.Fatalf("mixed queue scope leaked destination or incorrect transfer counts: %#v", board)
	}
	// Query past the API predicates to verify database scope as well.
	f.count(`SELECT count(tenant_id) FROM v2_routing.outbox`, 2)
	f.count(`SELECT count(tenant_id) FROM v2_routing.outbox WHERE interaction_id=$1 OR tenant_id=$2`, 0, target, otherTenant)
	f.exec(`SELECT set_config('app.current_supervisor',$1,true)`, destSupervisor)
	board, err = queueSnapshots(ctx, tx, tenant, destSupervisor, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(board) != 1 || board[0].ID != dest || board[0].TransferArrivals != 2 || board[0].TransferOuts != 0 {
		t.Fatalf("destination supervisor saw the source or incorrect transfer counts: %#v", board)
	}
	f.count(`SELECT count(tenant_id) FROM v2_routing.outbox WHERE interaction_id=$1`, 0, origin)
}

type transferReportFixture struct {
	t   *testing.T
	ctx context.Context
	tx  *sql.Tx
}

type reportEvent struct {
	kind   string
	second int
}

func (f transferReportFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.tx.ExecContext(f.ctx, query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f transferReportFixture) scan(query string, args []any, fields ...any) {
	f.t.Helper()
	if err := f.tx.QueryRowContext(f.ctx, query, args...).Scan(fields...); err != nil {
		f.t.Fatal(err)
	}
}

func (f transferReportFixture) count(query string, want int64, args ...any) {
	f.t.Helper()
	var got int64
	f.scan(query, args, &got)
	if got != want {
		f.t.Fatalf("unexpected database row visibility: got %d, want %d", got, want)
	}
}

func (f transferReportFixture) tenant() string {
	f.t.Helper()
	var id string
	f.scan(`INSERT INTO v2_identity.tenants (slug,name,provision_digest)
		VALUES ('ops-transfer-test-' || gen_random_uuid()::text,'Report fixture',decode('00','hex')) RETURNING id`, nil, &id)
	return id
}

func (f transferReportFixture) queue(tenant, name string) string {
	f.t.Helper()
	var id string
	f.scan(`INSERT INTO v2_routing.queues (tenant_id,name) VALUES ($1,$2) RETURNING id`, []any{tenant, name}, &id)
	return id
}

func (f transferReportFixture) supervisor(tenant string) string {
	f.t.Helper()
	var id string
	f.scan(`INSERT INTO v2_identity.users (tenant_id,email,display_name,role,salt,password_hash)
		VALUES ($1,gen_random_uuid()::text || '@example.test','Report fixture supervisor','supervisor',decode('00','hex'),decode('00','hex'))
		RETURNING id`, []any{tenant}, &id)
	return id
}

func (f transferReportFixture) task(tenant, queue string) string {
	f.t.Helper()
	var id string
	f.scan(`INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject)
		VALUES ($1,$2,gen_random_uuid()::text,'Report fixture') RETURNING id`, []any{tenant, queue}, &id)
	return id
}

func (f transferReportFixture) events(tenant, task string, start time.Time, events ...reportEvent) {
	f.t.Helper()
	for index, event := range events {
		f.exec(`WITH routed_event AS (
			INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,occurred_at)
			VALUES ($1,$2,$3,$4,$5) RETURNING tenant_id,id,interaction_id,revision,event_kind,occurred_at
		)
		INSERT INTO v2_history.events (tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
		SELECT tenant_id,id,interaction_id,revision,event_kind,occurred_at,decode(repeat('00',32),'hex'),revision
		FROM routed_event`, tenant, task, index+1, event.kind, start.Add(time.Duration(event.second)*time.Second))
	}
}

func (f transferReportFixture) report(tenant string, start, end time.Time) (Report, map[string]QueueReport) {
	f.t.Helper()
	var report Report
	f.scan(reportQuery, []any{tenant, start, end},
		&report.AsOf, &report.LatestReceivedAt, &report.Entered, &report.Completed, &report.Abandoned,
		&report.VoiceTimedOut, &report.VoiceInterrupted, &report.TransferArrivals, &report.TransferOuts,
		&report.Wait.AverageSeconds, &report.Wait.Measured, &report.Handling.AverageSeconds, &report.Handling.Measured,
		&report.WrapUp.AverageSeconds, &report.WrapUp.Measured)
	report.QueueVisits = report.Entered + report.TransferArrivals
	queues, err := queueReports(f.ctx, f.tx, tenant, start, end)
	if err != nil {
		f.t.Fatal(err)
	}
	byID := make(map[string]QueueReport, len(queues))
	for _, queue := range queues {
		byID[queue.ID] = queue
	}
	return report, byID
}

func (f transferReportFixture) measure(label string, got Duration, measured int64, seconds float64) {
	f.t.Helper()
	if got.Measured != measured || (measured == 0 && got.AverageSeconds != nil) ||
		(measured > 0 && (got.AverageSeconds == nil || *got.AverageSeconds != seconds)) {
		f.t.Fatalf("%s: incorrect duration %#v, want %d measured and %g seconds", label, got, measured, seconds)
	}
}
