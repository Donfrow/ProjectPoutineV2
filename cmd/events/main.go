package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/servicehealth"
)

const (
	duplicateWindow = 2 * time.Minute
	streamBytes     = 64 << 20
	ackWait         = 15 * time.Second
)

func main() {
	mode := os.Getenv("EVENT_MODE")
	if mode != "bootstrap" && mode != "relay" && mode != "projector" {
		log.Fatal("invalid event worker mode")
	}
	url, user, password := os.Getenv("NATS_URL"), os.Getenv("NATS_USER"), os.Getenv("NATS_PASSWORD")
	if url == "" || user == "" || password == "" {
		log.Fatal("event broker settings are incomplete")
	}
	options := []nats.Option{nats.UserInfo(user, password), nats.Name("poutine-v2-" + mode),
		nats.Timeout(3 * time.Second), nats.MaxReconnects(-1)}
	switch mode {
	case "relay":
		options = append(options, nats.CustomInboxPrefix("_INBOX.V2_RELAY"))
	case "projector":
		options = append(options, nats.CustomInboxPrefix("_INBOX.V2_PROJECTOR"))
	}
	root, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var nc *nats.Conn
	var err error
	for range 3 {
		nc, err = nats.Connect(url, options...)
		if err == nil || root.Err() != nil {
			break
		}
		pause(root, 500*time.Millisecond)
	}
	if err != nil {
		log.Fatal("event broker connection failed")
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		log.Fatal("JetStream initialization failed")
	}
	start, cancel := context.WithTimeout(root, 8*time.Second)
	defer cancel()
	if mode == "bootstrap" {
		if err := ensureBroker(start, js); err != nil {
			log.Fatal("routing stream provisioning or configuration verification failed: ", err)
		}
		log.Print("routing stream and durable history consumer verified")
		return
	}
	dsn := os.Getenv("EVENT_DB")
	if dsn == "" {
		log.Fatal("event database configuration is missing")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatal("event database configuration is invalid")
	}
	defer db.Close()
	db.SetMaxOpenConns(3)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(15 * time.Minute)
	if err := db.PingContext(start); err != nil {
		log.Fatal("event database connection failed")
	}
	var consumer jetstream.Consumer
	if mode == "projector" {
		consumer, err = js.Consumer(start, history.Stream, history.Durable)
		if err != nil {
			log.Fatal("history durable consumer could not be opened")
		}
	}
	wait, err := servicehealth.Start(root, "events-"+mode, nil, func(ctx context.Context) bool {
		return nc.IsConnected() && db.PingContext(ctx) == nil
	}, nil, nil)
	if err != nil {
		log.Fatal("invalid event health reporter configuration")
	}
	defer func() { stop(); wait() }()
	addr := os.Getenv("EVENT_HEALTH_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	server := &http.Server{Addr: addr, Handler: healthHandler(nc, db), ReadHeaderTimeout: 2 * time.Second}
	go func() {
		if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Print("event health listener failed")
			stop()
		}
	}()
	if mode == "relay" {
		relay(root, db, js)
	} else {
		project(root, db, consumer)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer closeCancel()
	_ = server.Shutdown(closeCtx)
}

func ensureBroker(ctx context.Context, js jetstream.JetStream) error {
	wanted := jetstream.StreamConfig{
		Name: history.Stream, Subjects: []string{history.Filter}, Retention: jetstream.LimitsPolicy,
		Storage: jetstream.FileStorage, Discard: jetstream.DiscardNew, MaxBytes: streamBytes,
		MaxMsgSize: history.MaxPayload, Duplicates: duplicateWindow, Replicas: 1, DenyDelete: true, DenyPurge: true,
	}
	stream, err := js.Stream(ctx, history.Stream)
	if errors.Is(err, jetstream.ErrStreamNotFound) {
		stream, err = js.CreateStream(ctx, wanted)
	}
	if err != nil {
		return err
	}
	info, err := stream.Info(ctx)
	if err != nil {
		return err
	}
	actual := info.Config
	if !slices.Equal(actual.Subjects, wanted.Subjects) || actual.Storage != wanted.Storage ||
		actual.Retention != wanted.Retention || actual.Discard != wanted.Discard ||
		actual.MaxBytes != wanted.MaxBytes || actual.MaxMsgSize != wanted.MaxMsgSize ||
		actual.Duplicates != wanted.Duplicates || actual.Replicas != wanted.Replicas ||
		!actual.DenyDelete || !actual.DenyPurge || actual.MaxAge != 0 || actual.MaxMsgs > 0 ||
		actual.MaxMsgsPerSubject > 0 || len(actual.Sources) != 0 || actual.Mirror != nil || actual.AllowDirect {
		return errors.New("existing routing stream configuration is incompatible")
	}
	expected := jetstream.ConsumerConfig{
		Durable: history.Durable, FilterSubject: history.Filter, DeliverPolicy: jetstream.DeliverAllPolicy,
		AckPolicy: jetstream.AckExplicitPolicy, AckWait: ackWait, MaxAckPending: 1, MaxWaiting: 8, MaxDeliver: -1,
	}
	consumer, err := stream.Consumer(ctx, history.Durable)
	if errors.Is(err, jetstream.ErrConsumerNotFound) {
		consumer, err = stream.CreateConsumer(ctx, expected)
	}
	if err != nil {
		return err
	}
	consumerInfo, err := consumer.Info(ctx)
	if err != nil {
		return err
	}
	config := consumerInfo.Config
	if config.Durable != expected.Durable || config.FilterSubject != expected.FilterSubject ||
		len(config.FilterSubjects) != 0 || config.DeliverPolicy != expected.DeliverPolicy ||
		config.AckPolicy != expected.AckPolicy || config.AckWait != expected.AckWait ||
		config.MaxAckPending != expected.MaxAckPending || config.MaxWaiting != expected.MaxWaiting ||
		config.MaxDeliver != expected.MaxDeliver || config.DeliverSubject != "" || config.InactiveThreshold != 0 {
		return errors.New("existing history consumer configuration is incompatible")
	}
	return nil
}

func healthHandler(nc *nats.Conn, db *sql.DB) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if !nc.IsConnected() || db.PingContext(ctx) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func relay(ctx context.Context, db *sql.DB, js jetstream.JetStream) {
	publish := func(ctx context.Context, event history.Event) (int64, error) {
		data, err := json.Marshal(event)
		if err != nil {
			return 0, err
		}
		ack, err := js.Publish(ctx, event.Subject(), data, jetstream.WithMsgID(event.EventID), jetstream.WithExpectStream(history.Stream))
		if err != nil {
			return 0, err
		}
		if ack == nil || ack.Stream != history.Stream || int64(ack.Sequence) <= 0 {
			return 0, errors.New("invalid routing stream acknowledgment")
		}
		return int64(ack.Sequence), nil
	}
	cursor := history.ZeroTenant
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		tenants, err := history.Tenants(pageCtx, db, cursor)
		cancel()
		if err != nil {
			log.Print("relay tenant query will retry")
			pause(ctx, time.Second)
			continue
		}
		done, failures := 0, 0
		for _, tenant := range tenants {
			cursor = tenant
			for range 4 {
				job, cancel := context.WithTimeout(ctx, 3*time.Second)
				published, err := history.RelayOne(job, db, tenant, publish)
				cancel()
				if err != nil {
					failures++
					break
				}
				if !published {
					break
				}
				done++
			}
		}
		if len(tenants) < 32 {
			cursor = history.ZeroTenant
		}
		if failures > 0 {
			log.Printf("relay will retry delivery for %d tenant scopes", failures)
			pause(ctx, time.Second)
		} else if done == 0 {
			pause(ctx, 500*time.Millisecond)
		}
	}
}

func project(ctx context.Context, db *sql.DB, consumer jetstream.Consumer) {
	for ctx.Err() == nil {
		batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(time.Second))
		if err != nil {
			log.Print("history consumer fetch will retry")
			pause(ctx, time.Second)
			continue
		}
		for msg := range batch.Messages() {
			projectMessage(ctx, db, msg)
		}
		if err := batch.Error(); err != nil && !errors.Is(err, nats.ErrTimeout) {
			log.Print("history consumer batch will retry")
			pause(ctx, time.Second)
		}
	}
}

func projectMessage(ctx context.Context, db *sql.DB, msg jetstream.Msg) {
	metadata, err := msg.Metadata()
	if err != nil || metadata.Stream != history.Stream || metadata.Consumer != history.Durable ||
		int64(metadata.Sequence.Stream) <= 0 {
		log.Print("history message metadata is unavailable")
		_ = msg.NakWithDelay(2 * time.Second)
		return
	}
	step, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := history.Project(step, db, msg.Subject(), msg.Data(), int64(metadata.Sequence.Stream)); err != nil {
		log.Print("history projection will retry")
		_ = msg.NakWithDelay(2 * time.Second)
		return
	}
	if err := msg.DoubleAck(step); err != nil {
		log.Print("history acknowledgment could not be confirmed")
	}
}

func pause(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
