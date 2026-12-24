package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"projectpoutinev2/internal/history"
)

// A synthetic database and JetStream share one network-disabled namespace.
func TestCallbackHistoryReplay(t *testing.T) {
	nonce := os.Getenv("CALLBACK_HISTORY_CLONE")
	if nonce == "" {
		t.Skip("requires disposable history database and JetStream")
	}
	tenant := os.Getenv("CALLBACK_HISTORY_TENANT")
	connect := func(name string) *sql.DB {
		db, err := sql.Open("pgx", "host=/var/run/postgresql dbname=poutine_v2 user="+name+" sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		var actual string
		if err = db.QueryRow("SELECT nonce FROM public.history_clone").Scan(&actual); err != nil || nonce != actual {
			t.Fatalf("wrong clone %v", err)
		}
		return db
	}
	sender, receiver := connect("v2_event_relay"), connect("v2_event_projector")
	ctx := t.Context()
	open := func() (jetstream.JetStream, *nats.Conn) {
		nc, err := nats.Connect("nats://127.0.0.1:4222", nats.NoReconnect())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(nc.Close)
		js, err := jetstream.New(nc)
		if err != nil {
			t.Fatal(err)
		}
		if err = ensureBroker(ctx, js); err != nil {
			t.Fatal(err)
		}
		return js, nc
	}
	js, nc := open()
	lost := errors.New("simulated publisher crash")
	seq := int64(0)
	publish := func(ctx context.Context, e history.Event) (int64, error) {
		data, err := json.Marshal(e)
		if err != nil {
			return 0, err
		}
		if strings.Contains(string(data), "sensitive") {
			t.Fatal("private data on broker")
		}
		ack, err := js.Publish(ctx, e.Subject(), data, jetstream.WithMsgID(e.EventID), jetstream.WithExpectStream(history.Stream))
		if err != nil {
			return 0, err
		}
		if seq == 0 {
			seq = int64(ack.Sequence)
			return 0, lost
		}
		if int64(ack.Sequence) == seq && !ack.Duplicate {
			t.Fatal("missing duplicate ack")
		}
		return int64(ack.Sequence), nil
	}
	if ok, err := history.RelayOne(ctx, sender, tenant, publish); ok || !errors.Is(err, lost) {
		t.Fatalf("lost ack %v %v", ok, err)
	}
	nc.Close()
	js, nc = open()
	for j := 0; j < 5; j++ {
		if ok, err := history.RelayOne(ctx, sender, tenant, publish); err != nil || ok != (j < 4) {
			t.Fatalf("relay %d %v %v", j, ok, err)
		}
	}
	consumer, err := js.Consumer(ctx, history.Stream, history.Durable)
	if err != nil {
		t.Fatal(err)
	}
	next := func() jetstream.Msg {
		m, err := consumer.Next(jetstream.FetchMaxWait(20 * time.Second))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := next()
	if err = history.Project(ctx, receiver, m.Subject(), m.Data(), seq); err != nil {
		t.Fatal(err)
	}
	nc.Close() // commit succeeded but the consumer never acknowledged
	js, _ = open()
	consumer, err = js.Consumer(ctx, history.Stream, history.Durable)
	if err != nil {
		t.Fatal(err)
	}
	for j := 0; j < 4; j++ {
		m = next()
		meta, err := m.Metadata()
		if err != nil || int64(meta.Sequence.Stream) != seq+int64(j) || j == 0 && meta.NumDelivered < 2 {
			t.Fatalf("redelivery %d %v", j, err)
		}
		projectMessage(ctx, receiver, m)
	}
	info, err := consumer.Info(ctx)
	if err != nil || info.NumPending != 0 || info.NumAckPending != 0 {
		t.Fatal("consumer failed to settle", err)
	}
}
