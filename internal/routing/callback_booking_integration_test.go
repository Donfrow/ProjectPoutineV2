package routing

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

func TestCallbackNextBookingsPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable callback database")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || !strings.HasPrefix(cfg.Database, "ppv2_offer_qa_") {
		t.Fatal("expected disposable callback database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	owner := stdlib.OpenDB(*cfg)
	defer owner.Close()
	open := func() *sql.DB {
		return stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
			_, err := c.Exec(ctx, "SET ROLE v2_routing")
			return err
		}))
	}
	role := open()
	defer role.Close()
	for _, test := range []string{"cancel", "missing terminal", "disabled", "concurrent recovery", "due on Next"} {
		t.Run(test, func(t *testing.T) {
			var due time.Time
			if err := owner.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&due); err != nil {
				t.Fatal(err)
			}
			if test == "cancel" {
				due = due.Add(time.Hour)
			}
			f := newCallbackOfferAt(t, ctx, owner, test != "disabled", test != "missing terminal", false, &due)
			matcher := &callbackOfferTestMatcher{}
			store := NewWithMatcher(role, matcher)
			if test == "cancel" {
				if s := f.next(t, store); s.CallbackOffer != nil || len(matcher.tasks) != 0 {
					t.Fatal("early match")
				}
				accepted, err := InTenant(ctx, role, f.tenant, func(tx *sql.Tx) (bool, error) {
					return commitCandidate(ctx, tx, f.tenant, preparedOffer{interaction: f.callback, queue: f.queue, agent: f.agent, revision: 1})
				})
				if err != nil || accepted {
					t.Fatalf("stale match %t %v", accepted, err)
				}
				if ok, err := store.CancelBooking(ctx, f.agent, f.queue, f.request); ok || !errors.Is(err, ErrConflict) {
					t.Fatal("foreign cancellation")
				}
				for range 2 {
					if ok, err := store.CancelBooking(ctx, f.tenant, f.queue, f.request); !ok || err != nil {
						t.Fatalf("cancel failed %v", err)
					}
				}
			}
			if test == "concurrent recovery" {
				start := make(chan struct{})
				winners := make(chan int64, 2)
				for range 2 {
					go func() {
						<-start
						n, err := InTenant(ctx, role, f.tenant, func(tx *sql.Tx) (int64, error) { return AdmitDueBookings(ctx, tx, f.tenant) })
						if err != nil {
							t.Errorf("admission: %v", err)
						}
						winners <- n
					}()
				}
				close(start)
				if <-winners+<-winners != 1 {
					t.Fatal("expected exactly one due admission")
				}
				restarted := open()
				defer restarted.Close()
				store = New(restarted)
			}
			result := f.next(t, store)
			var admitted, cancelled sql.NullTime
			f.scan(t, `SELECT booking_admitted_at,booking_cancelled_at FROM v2_voice.callback_requests WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.request}, &admitted, &cancelled)
			if test == "concurrent recovery" || test == "due on Next" {
				offer := f.requireOffer(t, result)
				if offer.Revision != 2 || !admitted.Valid || admitted.Time.Before(due) || cancelled.Valid {
					t.Fatal("incorrect admission")
				}
				if ok, err := store.CancelBooking(ctx, f.tenant, f.queue, f.request); ok || !errors.Is(err, ErrConflict) {
					t.Fatal("stale cancel")
				}
				if f.requireOffer(t, f.next(t, store)).Revision != offer.Revision {
					t.Fatal("offer changed on replay")
				}
			} else if result.CallbackOffer != nil || admitted.Valid || cancelled.Valid != (test == "cancel") {
				t.Fatal("ineligible booking admitted")
			}
		})
	}
}
