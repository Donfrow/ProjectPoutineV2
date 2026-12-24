// Command callbackalerts is for the isolated PostgreSQL qualification fixture.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/callbacknotification"
	"projectpoutinev2/internal/routing"
)

const fixtureDSN = "host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable"

var tenantID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var unavailable = errors.New("callback alert fixture unavailable")

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Getenv("V2_CALLBACK_ALERT_TENANT"), os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, tenant, dsn string, out io.Writer) error {
	once := len(args) == 1 && args[0] == "--once"
	if (!once && len(args) > 0) || !tenantID.MatchString(tenant) || tenant == "00000000-0000-0000-0000-000000000000" || dsn != fixtureDSN {
		return errors.New("callback alerts require one explicit fixture tenant and the disposable socket DSN")
	}
	if os.Getenv("PGSERVICE") != "" || os.Getenv("PGSERVICEFILE") != "" {
		return unavailable
	}
	cfg, err := pgx.ParseConfig(fixtureDSN + " port=5432 connect_timeout=3")
	if err != nil || cfg.Host != "/var/run/postgresql" || len(cfg.Fallbacks) != 0 || cfg.TLSConfig != nil {
		return unavailable
	}
	cfg.RuntimeParams = map[string]string{"application_name": "v2_callback_alert_fixture", "statement_timeout": "3000"}
	cfg.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "unix" || address != "/var/run/postgresql/.s.PGSQL.5432" {
			return nil, unavailable
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		var ok bool
		err := c.QueryRow(ctx, `SELECT current_database()='ppv2_offer_qa_next' AND inet_server_addr() IS NULL
    AND current_setting('listen_addresses')='' AND current_user='postgres'
    AND to_regclass('v2_workflow.alert_watches') IS NOT NULL
    AND EXISTS(SELECT FROM v2_identity.tenants WHERE id=$1)`, tenant).Scan(&ok)
		if err != nil || !ok {
			return unavailable
		}
		return nil
	}))
	defer db.Close()
	db.SetMaxOpenConns(1)
	startup, cancel := context.WithTimeout(ctx, 4*time.Second)
	err = db.PingContext(startup)
	cancel()
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return unavailable
	}
	worker := callbacknotification.Worker{DB: db, Position: routing.QueuePositionTx}
	return loop(ctx, tenant, once, out, func(ctx context.Context, tenant string, limit int) (int, error) {
		// Wake booked callbacks even when no Agent is polling Next.
		_, err := routing.InTenant(ctx, db, tenant, func(tx *sql.Tx) (int64, error) {
			if _, e := tx.ExecContext(ctx, "SET LOCAL ROLE v2_routing"); e != nil {
				return 0, e
			}
			return routing.AdmitDueBookings(ctx, tx, tenant)
		})
		if err != nil {
			return 0, err
		}
		return worker.Sweep(ctx, tenant, limit)
	})
}

func loop(ctx context.Context, tenant string, once bool, out io.Writer, sweep func(context.Context, string, int) (int, error)) error {
	ticks := time.NewTicker(5 * time.Second)
	defer ticks.Stop()
	for ctx.Err() == nil {
		batch, cancel := context.WithTimeout(ctx, 4*time.Second)
		count, err := sweep(batch, tenant, 8)
		cancel()
		if ctx.Err() != nil {
			return nil
		}
		if _, e := fmt.Fprintf(out, "CALLBACK_ALERT_SWEEP checked=%d failed=%t\n", count, err != nil); e != nil {
			return unavailable
		}
		if once {
			if err != nil {
				return unavailable
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticks.C:
		}
	}
	return nil
}
