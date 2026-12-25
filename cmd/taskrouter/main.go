package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"

	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/servicehealth"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(parent context.Context) error {
	dsn, addr, password := os.Getenv("ROUTING_DB"), os.Getenv("MATCH_REDIS_ADDR"), os.Getenv("MATCH_REDIS_PASSWORD")
	if dsn == "" || addr == "" || len(password) != 64 {
		return errors.New("missing routing dependencies")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return errors.New("invalid routing DSN")
	}
	defer db.Close()
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(3)
	db.SetConnMaxLifetime(15 * time.Minute)
	matcher := redismatch.New(addr, password)
	defer matcher.Close()
	store := routing.NewSessionRouter(db, matcher)
	var capacityReady bool
	startup, done := context.WithTimeout(parent, 6*time.Second)
	err = db.QueryRowContext(startup, "SELECT "+routing.ChannelCapacityCheck).Scan(&capacityReady)
	done()
	if err != nil || !capacityReady {
		return errors.New("routing capacity migration or privileges missing")
	}
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	hints := make(chan struct{}, 1)
	workers.Go(func() { listen(ctx, dsn, hints) })

	workers.Go(func() {
		scan(ctx, func(c context.Context, after any) ([]string, error) { return page(c, db, after) }, store.Dispatch, hints, time.Second)
	})
	ready := func(c context.Context) bool {
		var ok bool
		if err := db.QueryRowContext(c, "SELECT "+routing.ChannelCapacityCheck).Scan(&ok); err != nil || !ok {
			return false
		}
		_, err := page(c, db, nil)
		return err == nil && probe(c, matcher)
	}
	wait, err := servicehealth.Start(ctx, "taskrouter", nil, ready, nil, nil)
	if err != nil {
		return err
	}
	defer func() { cancel(); wait() }()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		c, done := context.WithTimeout(r.Context(), 1500*time.Millisecond)
		defer done()
		if !ready(c) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	healthAddr := os.Getenv("ROUTER_HEALTH_ADDR")
	if healthAddr == "" {
		healthAddr = ":8080"
	}
	srv := &http.Server{Addr: healthAddr, Handler: mux, ReadHeaderTimeout: 2 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 10 * time.Second}
	workers.Go(func() { <-ctx.Done(); _ = srv.Close() })
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return errors.New("router readiness listener failed")
	}
	return nil
}

// Empty snapshots bypass Redis. Exercise the actual ACL and script with an
// isolated disposable generation, never creating an SQL offer.
func probe(ctx context.Context, m routing.CandidateMatcher) bool {
	got, err := m.Prepare(ctx, "00000000-0000-0000-0000-000000000000", routing.CandidateSnapshot{
		Tasks:  []routing.PendingCandidate{{ID: "probe", QueueID: "probe", Revision: "1"}},
		Agents: []routing.ReadyCandidate{{ID: "probe", QueueIDs: []string{"probe"}}},
	}, 1)
	return err == nil && len(got) == 1 && got[0] == (routing.Candidate{ID: "probe", AgentID: "probe", Revision: "1"})
}

func page(ctx context.Context, db *sql.DB, after any) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT id FROM v2_identity.routing_tenants($1::uuid) ORDER BY id LIMIT 128", after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type dispatch func(context.Context, string) (int, error)

func attempt(ctx context.Context, id string, send dispatch) {
	c, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if n, err := send(c, id); err != nil && ctx.Err() == nil {
		log.Print("dispatch failed, pending reconciliation")
	} else if n > 0 {
		log.Printf("offers committed count=%d", n)
	}
}
func scan(ctx context.Context, list func(context.Context, any) ([]string, error), send dispatch, hints <-chan struct{}, interval time.Duration) {
	var after any
	for ctx.Err() == nil {
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		ids, err := list(c, after)
		cancel()
		if err != nil {
			log.Print("tenant scan unavailable")
		} else {
			for _, id := range ids {
				if ctx.Err() != nil {
					return
				}
				attempt(ctx, id, send)
				after = id
			}
			if len(ids) == 128 {
				continue
			}
			after = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		case <-hints:
			// Debounce anonymous hints and finish all pages before restarting.
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
}

func listen(ctx context.Context, dsn string, hints chan<- struct{}) {
	for ctx.Err() == nil {
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		conn, err := pgx.Connect(c, dsn)
		if err == nil {
			_, err = conn.Exec(c, "LISTEN v2_router_wake")
		}
		cancel()
		if conn != nil {
			for err == nil && ctx.Err() == nil {

				note, waitErr := conn.WaitForNotification(ctx)
				err = waitErr
				if err == nil && note.Payload == "" {
					select {
					case hints <- struct{}{}:
					default:
					}
				}
			}
			closeCtx, done := context.WithTimeout(context.Background(), time.Second)
			_ = conn.Close(closeCtx)
			done()
		}
		if ctx.Err() != nil {
			return
		}
		log.Print("wake listener reconnecting, periodic scan remains enabled")
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
