package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
)

const (
	workerEnabledEnv = "V2_CALLBACK_DEFERRAL_WORKER"
	pageLimit        = 8
	sweepInterval    = 5 * time.Second
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv(workerEnabledEnv), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, enabled string, out io.Writer) error {
	if len(args) != 0 || enabled != "1" {
		return errors.New("callback deferral worker requires explicit disposable qualification mode")
	}
	scan, resume, err := loadWorkerInputs()
	if err != nil {
		return err
	}
	scanConfig, resumeConfig, err := workerConfigs(scan, resume)
	if err != nil {
		return err
	}
	scanDB, resumeDB := openWorkerPool(scanConfig), openWorkerPool(resumeConfig)
	defer scanDB.Close()
	defer resumeDB.Close()
	startup, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for _, pool := range []*sql.DB{scanDB, resumeDB} {
		var exact bool
		if err := pool.QueryRowContext(startup, `SELECT current_database()=$1 AND inet_server_addr()='127.0.0.1'::inet AND inet_server_port()=5439`,
			scanConfig.Database).Scan(&exact); err != nil || !exact {
			if ctx.Err() != nil {
				return nil
			}
			return errors.New("callback deferral worker cannot verify its exact disposable database")
		}
	}
	sweeper, err := routing.NewCallbackDeferralSweeper(startup, scanDB, resumeDB)
	cancel()
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "CALLBACK_DEFERRAL_WORKER_READY"); err != nil {
		return errors.New("callback deferral worker could not report readiness")
	}
	if err := sweepUntilStopped(ctx, out, sweepInterval, sweeper.SweepOnce); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, "CALLBACK_DEFERRAL_WORKER_STOPPED"); err != nil {
		return errors.New("callback deferral worker could not report shutdown")
	}
	return nil
}

func openWorkerPool(config *pgx.ConnConfig) *sql.DB {
	pool := stdlib.OpenDB(*config)
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)
	return pool
}

type sweepFunc func(context.Context, routing.CallbackDeferralCursor, int) (routing.CallbackDeferralSweepResult, error)

func sweepUntilStopped(ctx context.Context, out io.Writer, interval time.Duration, sweep sweepFunc) error {
	var after routing.CallbackDeferralCursor
	for ctx.Err() == nil {
		result, err := sweep(ctx, after, pageLimit)
		if ctx.Err() != nil {
			return nil
		}
		if _, writeErr := fmt.Fprintf(out, "CALLBACK_DEFERRAL_SWEEP scanned=%d stored=%d replayed=%d skipped=%d failed=%d more=%t scan_error=%t\n",
			result.Scanned, result.Stored, result.Replayed, result.Skipped, len(result.Failures), result.More, err != nil); writeErr != nil {
			return errors.New("callback deferral worker could not report aggregate progress")
		}
		switch {
		case result.More:
			after = result.Cursor
		case err == nil:
			after = routing.CallbackDeferralCursor{}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return nil
}
