package pkg

import (
	"context"
	"testing"
	"time"

	"github.com/astergaze-solutions/heynats/internal/diagnose"
	"github.com/astergaze-solutions/heynats/internal/monitor"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func startWithUsers(t *testing.T) *server.Server {
	t.Helper()
	srv, err := server.NewServer(&server.Options{
		Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true,
		Users: []*server.User{
			{Username: "app", Password: "p"},
			{Username: "ro", Password: "p", Permissions: &server.Permissions{Publish: &server.SubjectPermission{Deny: []string{"orders.>"}}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("not ready")
	}
	t.Cleanup(srv.Shutdown)
	return srv
}

func deliveryCred(t *testing.T, srv *server.Server, user string) *NATSCredential {
	t.Helper()
	nc, err := nats.Connect(srv.ClientURL(), nats.UserInfo(user, "p"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, _ := jetstream.New(nc)
	c := &NATSCredential{Conn: nc, JetStream: &js, Monitor: monitor.New(nc)}
	c.Diagnose = diagnose.Start(c.Monitor, time.Hour)
	t.Cleanup(c.Diagnose.Stop)
	return c
}

func TestDeliveryWizardScenarios(t *testing.T) {
	srv := startWithUsers(t)
	app := deliveryCred(t, srv, "app")
	js := *app.JetStream
	ctx := context.Background()
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(js.CreateStream(ctx, jetstream.StreamConfig{Name: "ORDERS", Subjects: []string{"orders.>"}}))
	must(js.CreateStream(ctx, jetstream.StreamConfig{Name: "LIMITED", Subjects: []string{"lim.>"}, MaxMsgs: 1, Discard: jetstream.DiscardNew}))
	must(js.Publish(ctx, "lim.x", nil))
	must(js.CreateConsumer(ctx, "ORDERS", jetstream.ConsumerConfig{Durable: "us", FilterSubject: "orders.us.>"}))
	must(js.CreateConsumer(ctx, "ORDERS", jetstream.ConsumerConfig{Durable: "paused", PauseUntil: ptr(time.Now().Add(time.Hour))}))
	must(js.CreateConsumer(ctx, "ORDERS", jetstream.ConsumerConfig{Durable: "busy", MaxAckPending: 1, AckPolicy: jetstream.AckExplicitPolicy}))
	must(js.CreateConsumer(ctx, "ORDERS", jetstream.ConsumerConfig{Durable: "fine"}))
	must(js.Publish(ctx, "orders.eu.1", nil))
	must(js.Publish(ctx, "orders.eu.2", nil))
	busy, _ := js.Consumer(ctx, "ORDERS", "busy")
	b, _ := busy.Fetch(1)
	for range b.Messages() { // left unacked: ack pending hits its max of 1
	}
	kv, err := js.CreateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "cfg"})
	must(kv, err)
	sub, _ := app.Conn.SubscribeSync("listened.>")
	defer func() { _ = sub.Unsubscribe() }()
	_ = app.Conn.Flush()

	cases := []struct {
		name  string
		cred  *NATSCredential
		req   DeliveryRequest
		cause string
	}{
		{"no subscriber", app, DeliveryRequest{Target: "subscriber", Subject: "nobody.here"}, "listener"},
		{"subscriber", app, DeliveryRequest{Target: "subscriber", Subject: "listened.a"}, ""},
		{"wrong stream subjects", app, DeliveryRequest{Target: "stream", Stream: "ORDERS", Subject: "other.1"}, "stream"},
		{"no stream at all", app, DeliveryRequest{Target: "stream", Subject: "other.1"}, "stream"},
		{"stream limit", app, DeliveryRequest{Target: "stream", Subject: "lim.y"}, "limits"},
		{"wrong filter", app, DeliveryRequest{Target: "consumer", Stream: "ORDERS", Consumer: "us", Subject: "orders.eu.1"}, "filter"},
		{"paused consumer", app, DeliveryRequest{Target: "consumer", Stream: "ORDERS", Consumer: "paused", Subject: "orders.eu.1"}, "delivering"},
		{"full ack pending", app, DeliveryRequest{Target: "consumer", Stream: "ORDERS", Consumer: "busy", Subject: "orders.eu.1"}, "delivering"},
		{"healthy consumer", app, DeliveryRequest{Target: "consumer", Stream: "ORDERS", Consumer: "fine", Subject: "orders.eu.1"}, ""},
		{"kv key", app, DeliveryRequest{Target: "kv", Bucket: "cfg", Key: "a"}, ""},
		{"permission denied", deliveryCred(t, srv, "ro"), DeliveryRequest{Target: "stream", Subject: "orders.eu.1"}, "publish"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := c.cred.DiagnoseDelivery(ctx, c.req)
			if err != nil {
				t.Fatal(err)
			}
			if r.Cause != c.cause {
				t.Fatalf("cause %q, want %q: %+v", r.Cause, c.cause, r.Checks)
			}
		})
	}

	r, _ := app.DiagnoseDelivery(ctx, DeliveryRequest{Target: "consumer", Stream: "ORDERS", Consumer: "paused", Subject: "orders.eu.1"})
	if last := r.Checks[len(r.Checks)-1]; len(last.Fixes) == 0 || last.Fixes[0].Action != "consumer.resume" {
		t.Fatalf("paused consumer should offer resume: %+v", last)
	}
}

func ptr[T any](v T) *T { return &v }
