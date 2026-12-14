//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/routing"
)

const ringingApplyOrdinarySubject = "Ordinary task after callback deferral"

type browserRingingRank struct {
	interaction string
	queue       string
	source      string
	enqueued    time.Time
	reservedRev int64
}

type browserRingingApply struct {
	fixture    *stationQAFixture
	classifier *sql.DB
	applier    *sql.DB
	rank       browserRingingRank
	heldNext   chan struct{}
	offered    chan routing.Interaction
}

type browserNoAnswerCharge struct {
	count     int
	state     string
	revision  int64
	due       time.Time
	appliedAt time.Time
}

func openBrowserRingingApply(ctx context.Context, fixture *stationQAFixture) (*browserRingingApply, error) {
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil || config.User != "station_qa" || config.Host != "127.0.0.1" || config.Port != 5439 ||
		config.Database != "ppv2_offer_qa_browser_station" {
		return nil, errors.New("browser no-answer apply requires its disposable PostgreSQL database")
	}
	classifier := os.Getenv("V2_CALLBACK_NO_ANSWER_CLASSIFICATION_PASSWORD")
	applier := os.Getenv("V2_CALLBACK_NO_ANSWER_CONSUME_PASSWORD")
	used := map[string]bool{
		config.Password: true, os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD"): true,
		os.Getenv("V2_CALLBACK_TIMER_RECEIPT_INGRESS_PASSWORD"): true,
	}
	fixtureApply := &browserRingingApply{
		fixture: fixture, heldNext: make(chan struct{}, 1), offered: make(chan routing.Interaction, 1),
	}
	for _, role := range []struct {
		name, password string
		database       **sql.DB
	}{
		{"v2_callback_no_answer_runtime_qa", classifier, &fixtureApply.classifier},
		{"v2_callback_no_answer_apply_runtime_qa", applier, &fixtureApply.applier},
	} {
		if !isPrivateReceiptPassword(role.password) || used[role.password] {
			fixtureApply.close()
			return nil, errors.New("no-answer classification and apply require separate restricted logins")
		}
		used[role.password] = true
		login := config.Copy()
		login.User, login.Password = role.name, role.password
		delete(login.RuntimeParams, "role")
		*role.database = stdlib.OpenDB(*login)
		var account string
		if (*role.database).QueryRowContext(ctx, `SELECT session_user`).Scan(&account) != nil || account != role.name {
			fixtureApply.close()
			return nil, errors.New("browser no-answer apply could not verify its restricted database identity")
		}
	}
	return fixtureApply, nil
}

func (a *browserRingingApply) close() {
	for _, db := range []*sql.DB{a.classifier, a.applier} {
		if db != nil {
			_ = db.Close()
		}
	}
}

func (a *browserRingingApply) prepare(ctx context.Context, attempt string) error {
	db, tenant := a.fixture.db, a.fixture.tenant
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT i.id,i.queue_id,i.callback_source_id,i.enqueued_at,i.revision
		FROM v2_voice.callback_reservations r
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_routing.interactions source ON source.tenant_id=i.tenant_id AND source.id=i.callback_source_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND r.agent_id=$3 AND r.session_hash=$4 AND r.state='reserved'
		  AND i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id AND i.revision=r.offer_revision+1
		  AND source.enqueued_at=i.enqueued_at`,
		tenant, attempt, a.fixture.agent, a.fixture.session[:]).
		Scan(&a.rank.interaction, &a.rank.queue, &a.rank.source, &a.rank.enqueued, &a.rank.reservedRev); err != nil {
		return fmt.Errorf("snapshot original browser callback rank: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.callback_no_answer_apply_pilot_policy
		(tenant_id,interaction_id,deferral_minutes,max_attempts) VALUES ($1,$2,1,2)`, tenant, a.rank.interaction); err != nil {
		return fmt.Errorf("seed sealed browser no-answer policy: %w", err)
	}
	for _, statement := range []string{
		`INSERT INTO v2_voice.callback_no_answer_pilot_registry (role_oid,tenant_id,attempt_id,enabled,not_before,not_after)
		 SELECT oid,$1,$2,true,clock_timestamp(),clock_timestamp()+interval '45 seconds'
		 FROM pg_roles WHERE rolname='v2_callback_no_answer_runtime_qa'`,
		`INSERT INTO v2_voice.callback_no_answer_apply_pilot_registry (role_oid,tenant_id,attempt_id,enabled,not_before,not_after)
		 SELECT oid,$1,$2,true,clock_timestamp(),clock_timestamp()+interval '45 seconds'
		 FROM pg_roles WHERE rolname='v2_callback_no_answer_apply_runtime_qa'`,
	} {
		result, err := tx.ExecContext(ctx, statement, tenant, attempt)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil || count != 1 {
			return errors.New("browser no-answer attempt grant did not bind one actual role")
		}
	}
	return tx.Commit()
}

// Observe the unchanged normal Next response for the exact owner. The
// production handler still authenticates and makes the routing decision.
func (a *browserRingingApply) observeNext(base http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/next" || r.Header.Get("Origin") != a.fixture.app.origin {
			base.ServeHTTP(w, r)
			return
		}
		a.fixture.mu.Lock()
		phase := a.fixture.state
		owner := a.fixture.attempt != "" && a.fixture.session == sha256.Sum256([]byte(tokenFrom(r)))
		a.fixture.mu.Unlock()
		if !owner || (phase != "no_answer_receipts_held" && phase != "no_answer_deferred") {
			base.ServeHTTP(w, r)
			return
		}
		recorded := httptest.NewRecorder()
		base.ServeHTTP(recorded, r)
		for key, values := range recorded.Header() {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(recorded.Code)
		if _, err := w.Write(recorded.Body.Bytes()); err != nil || recorded.Code != http.StatusOK {
			return
		}
		var snapshot routing.AgentSnapshot
		if err := json.Unmarshal(recorded.Body.Bytes(), &snapshot); err != nil {
			return
		}
		if phase == "no_answer_receipts_held" && snapshot.CallbackReserved && snapshot.Work == nil && snapshot.CallbackOffer == nil {
			select {
			case a.heldNext <- struct{}{}:
			default:
			}
		}
		if phase == "no_answer_deferred" && !snapshot.CallbackReserved && snapshot.CallbackOffer == nil && snapshot.Work != nil &&
			snapshot.Work.State == "offered" && snapshot.Work.Subject == ringingApplyOrdinarySubject {
			select {
			case a.offered <- *snapshot.Work:
			default:
			}
		}
	})
}

func (a *browserRingingApply) apply(ctx context.Context, scope callbackreceipt.Scope, pair [2]callbackreceipt.Receipt) error {
	run, cancel := context.WithTimeout(ctx, 38*time.Second)
	defer cancel()
	var ordinary string
	if err := a.fixture.db.QueryRowContext(run, `INSERT INTO v2_routing.interactions
		(tenant_id,queue_id,external_id,subject,state)
		VALUES ($1,$2,'browser-callback-deferral-ordinary',$3,'pending') RETURNING id`,
		scope.Tenant, a.rank.queue, ringingApplyOrdinarySubject).Scan(&ordinary); err != nil {
		return fmt.Errorf("seed competing browser work: %w", err)
	}
	a.fixture.setState("no_answer_receipts_held", "exact_no_answer_receipts_capacity_still_held")
	select {
	case <-a.heldNext:
	case <-run.Done():
		return errors.New("signed-in owner Next did not prove held capacity before no-answer apply")
	}
	fmt.Println("TIMER_BROWSER_APPLY owner_next_with_ordinary_ready_still_held")
	if err := a.awaitDeadline(run, scope.Deadline); err != nil {
		return err
	}
	if err := a.classify(run, scope, pair); err != nil {
		return err
	}
	charge, err := a.charge(run, scope, "stored")
	if err != nil {
		return err
	}
	if err := a.verifyApplied(run, scope, pair, charge); err != nil {
		return err
	}
	a.fixture.setState("no_answer_deferred", "atomic_no_answer_settlement_and_deferral")
	var offered routing.Interaction
	select {
	case offered = <-a.offered:
	case <-run.Done():
		return errors.New("signed-in owner Next did not receive ordinary work after no-answer apply")
	}
	if offered.ID != ordinary || offered.QueueID != a.rank.queue || offered.Revision < 1 {
		return errors.New("ordinary owner offer did not match the exact competing interaction")
	}
	replayed, err := a.charge(run, scope, "replayed")
	if err != nil {
		return err
	}
	if !sameBrowserCharge(charge, replayed) {
		return errors.New("historical browser no-answer replay changed the original charge")
	}
	if err := a.verifyApplied(run, scope, pair, charge); err != nil {
		return err
	}
	var sameOffer bool
	err = a.fixture.db.QueryRowContext(run, `SELECT state='offered' AND assigned_agent_id=$3 AND revision=$4
		FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, scope.Tenant, ordinary, a.fixture.agent,
		offered.Revision).Scan(&sameOffer)
	if err != nil || !sameOffer {
		return errors.New("no-answer replay changed the later ordinary browser assignment")
	}
	fmt.Println("TIMER_BROWSER_APPLY classified_exact_pair one_attempt full_policy_delay rank_preserved ordinary_owner_offer historical_replay")
	return nil
}

func (a *browserRingingApply) awaitDeadline(ctx context.Context, deadline time.Time) error {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		var arrived bool
		if err := a.fixture.db.QueryRowContext(ctx, `SELECT clock_timestamp()>=$1::timestamptz`, deadline).Scan(&arrived); err != nil {
			return err
		}
		if arrived {
			return nil
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (a *browserRingingApply) classify(ctx context.Context, scope callbackreceipt.Scope, pair [2]callbackreceipt.Receipt) error {
	tx, err := a.classifier.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var station, recipient uint64
	var timer int64
	var classified time.Time
	var outcome string
	err = tx.QueryRowContext(ctx, `SELECT station_seq,recipient_seq,timer_utc_micros,classified_at,outcome
		FROM v2_voice.pilot_classify_callback_no_answer($1,$2)`, scope.Tenant, scope.Attempt).
		Scan(&station, &recipient, &timer, &classified, &outcome)
	if err != nil {
		return fmt.Errorf("classify authenticated browser no-answer: %w", err)
	}
	if station != pair[1].Sequence || recipient != pair[0].Sequence || timer != pair[0].TimerUTCMicros ||
		classified.Before(scope.Deadline) || outcome != "stored" {
		return errors.New("browser no-answer classification differed from the exact native receipt pair")
	}
	return tx.Commit()
}

func (a *browserRingingApply) charge(ctx context.Context, scope callbackreceipt.Scope, want string) (browserNoAnswerCharge, error) {
	tx, err := a.applier.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return browserNoAnswerCharge{}, err
	}
	defer tx.Rollback()
	var row browserNoAnswerCharge
	var outcome string
	err = tx.QueryRowContext(ctx, `SELECT attempt_count,due_at,interaction_state,revision,applied_at,outcome
		FROM v2_voice.pilot_apply_callback_no_answer($1,$2)`, scope.Tenant, scope.Attempt).
		Scan(&row.count, &row.due, &row.state, &row.revision, &row.appliedAt, &outcome)
	if err != nil {
		return browserNoAnswerCharge{}, fmt.Errorf("%s browser no-answer apply: %w", want, err)
	}
	if row.count != 1 || row.state != "callback_deferred" || row.revision != a.rank.reservedRev+1 ||
		row.appliedAt.Before(scope.Deadline) || !row.due.Equal(row.appliedAt.Add(time.Minute)) || outcome != want {
		return browserNoAnswerCharge{}, errors.New("browser no-answer charge did not match the sealed policy")
	}
	return row, tx.Commit()
}

func sameBrowserCharge(a, b browserNoAnswerCharge) bool {
	return a.count == b.count && a.state == b.state && a.revision == b.revision &&
		a.due.Equal(b.due) && a.appliedAt.Equal(b.appliedAt)
}

func (a *browserRingingApply) verifyApplied(ctx context.Context, scope callbackreceipt.Scope, pair [2]callbackreceipt.Receipt, charge browserNoAnswerCharge) error {
	var exact bool
	err := a.fixture.db.QueryRowContext(ctx, `SELECT COALESCE(
		i.state='callback_deferred' AND i.assigned_agent_id IS NULL AND i.queue_id=$3 AND i.callback_source_id=$4
		AND i.enqueued_at=$5 AND i.revision=$6
		AND r.state='no_answer' AND r.agent_id=$7 AND r.session_hash=$8 AND r.offer_revision+2=$6
		AND c.runtime_id=$9 AND c.station_leg=$10 AND c.evidence_at=$11 AND c.settled_at=$12 AND c.settlement_kind='station-terminal'
		AND j.final_outcome='no-bridge' AND j.finalized_at=$12 AND j.station_terminal_at=$11 AND j.recipient_terminal_at=$13
		AND j.station_terminal_seq=$14 AND j.recipient_terminal_seq=$15 AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL
		AND f.station_seq=$14 AND f.recipient_seq=$15 AND f.station_raw_at=$11 AND f.recipient_raw_at=$13 AND f.timer_utc_micros=$16
		AND encode(f.station_digest,'hex')=$17 AND encode(f.recipient_digest,'hex')=$18
		AND spend.original_enqueued_at=$5 AND spend.source_task=$4 AND spend.revision=$6 AND spend.from_revision=$6-1
		AND spend.attempt_count=1 AND spend.deferral_minutes=1 AND spend.max_attempts=2 AND spend.due_at=$19
		AND spend.applied_at=$12 AND spend.reason='callback_unreachable' AND spend.interaction_state='callback_deferred'
		AND (SELECT count(*) FROM v2_voice.callback_no_answer_apply_pilot_consumptions x
			WHERE x.tenant_id=i.tenant_id AND x.interaction_id=i.id)=1
		AND (SELECT count(*) FROM v2_routing.outbox e WHERE e.tenant_id=i.tenant_id AND e.interaction_id=i.id
			AND e.event_kind='interaction.callback_deferred' AND e.revision=$6 AND e.agent_id=$7 AND e.occurred_at=$12)=1
		AND NOT EXISTS (SELECT FROM v2_routing.outbox e WHERE e.tenant_id=i.tenant_id AND e.interaction_id=i.id
			AND e.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed')), false)
		FROM v2_voice.callback_reservations r
		JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_no_answer_pilot_classifications f USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_no_answer_apply_pilot_consumptions spend USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND i.id=$20`,
		scope.Tenant, scope.Attempt, a.rank.queue, a.rank.source, a.rank.enqueued, charge.revision, a.fixture.agent,
		a.fixture.session[:], scope.Runtime, scope.Station, pair[1].At, charge.appliedAt, pair[0].At, pair[1].Sequence,
		pair[0].Sequence, pair[0].TimerUTCMicros, pair[1].Digest(), pair[0].Digest(), charge.due, a.rank.interaction).Scan(&exact)
	if err != nil {
		return fmt.Errorf("browser no-answer apply did not preserve exact receipts, original rank, and one charge: %w", err)
	}
	if !exact {
		return errors.New("browser no-answer apply did not preserve exact receipts, original rank, and one charge")
	}
	return nil
}
