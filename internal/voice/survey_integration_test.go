package voice

import (
	"database/sql"
	"os"
	"testing"
	"time"
)

func TestCallbackNextSurveyPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated callback database required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, result := range []string{"1", "2", "timeout", "abandoned", "failed"} {
		t.Run(result, func(t *testing.T) {
			f := newSettlementFixture(t, db, 5*time.Second)
			f.receive("bridged", f.caller, f.station, f.dispatch, "accepted")
			e := f.fact("end", f.caller, "", f.clock())
			e.Survey = result
			if !e.Valid() {
				t.Fatal("invalid survey terminal")
			}
			check := func(want string) {
				var got string
				f.scan("SELECT coalesce(survey_result,'') FROM v2_voice.media_attempts WHERE call_id=$1", []any{f.call}, &got)
				if got != want {
					t.Fatalf("got %q want %q", got, want)
				}
			}
			if err := settleSurvey(f.ctx, f.tx, f.b, e); err != nil {
				t.Fatal(err)
			}
			check("")
			f.exec(`UPDATE v2_voice.media_attempts SET end_request_id=$2,end_requested_at=now(),end_source_revision=2,
 end_dispatched_at=clock_timestamp(),survey_consent=true,survey_version=1 WHERE call_id=$1`, f.call, settlementUUID(t))
			f.receive("station_end", f.station, "", f.clock(), "accepted")
			e.At = f.clock()
			wrong := e
			wrong.Core = settlementUUID(t)
			if err := settleSurvey(f.ctx, f.tx, f.b, wrong); err != nil {
				t.Fatal(err)
			}
			check("")
			if _, err := receiveFact(f.ctx, f.tx, f.b, true, e, f.clock()); err != nil {
				t.Fatal(err)
			}
			check(result)
			e.Survey = "failed"
			if err := settleSurvey(f.ctx, f.tx, f.b, e); err != nil {
				t.Fatal(err)
			}
			check(result)
		})
	}
}
