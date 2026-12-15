package pkg

import (
	"context"
	"testing"
	"time"

	"github.com/astergaze-solutions/heynats/internal/events"
	"github.com/astergaze-solutions/heynats/internal/testutil/natstest"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func newDLQCred(t *testing.T, srv *server.Server, listen bool) *NATSCredential {
	t.Helper()
	nc := natstest.Connect(t, srv)
	js, _ := jetstream.New(nc)
	c := &NATSCredential{Conn: nc, JetStream: &js}
	if listen {
		c.Events = events.New()
		if err := c.Events.Listen(nc, false); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// exhaust makes consumer give up on the next message after two naks.
func exhaust(t *testing.T, js jetstream.JetStream, consumer string) {
	t.Helper()
	ctx := context.Background()
	c, err := js.CreateConsumer(ctx, "ORDERS", jetstream.ConsumerConfig{Durable: consumer, MaxDeliver: 2, AckPolicy: jetstream.AckExplicitPolicy})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		b, _ := c.Fetch(1, jetstream.FetchMaxWait(300*time.Millisecond))
		for m := range b.Messages() {
			_ = m.Nak()
		}
	}
}

func waitDeadLetters(t *testing.T, c *NATSCredential, n int) *DeadLetterList {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		l, err := c.DeadLetters(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(l.Items) >= n {
			return l
		}
		if time.Now().After(deadline) {
			t.Fatalf("want %d dead letters, got %+v", n, l)
		}
	}
}

func TestDeadLetterRepublishAndDelete(t *testing.T) {
	srv := natstest.Start(t)
	c := newDLQCred(t, srv, true)
	js := *c.JetStream
	ctx := context.Background()
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "ORDERS", Subjects: []string{"orders.>"}}); err != nil {
		t.Fatal(err)
	}
	msg := nats.NewMsg("orders.1")
	msg.Data = []byte("boom")
	msg.Header.Set("Nats-Msg-Id", "a")
	msg.Header.Set("Tenant", "eu")
	if _, err := js.PublishMsg(ctx, msg); err != nil {
		t.Fatal(err)
	}
	exhaust(t, js, "proc")

	l := waitDeadLetters(t, c, 1)
	d := l.Items[0]
	if l.Captured || d.Seq != 1 || d.Consumer != "proc" || d.Data != "boom" || d.Deliveries != 2 || d.Subject != "orders.1" {
		t.Fatalf("dead letter: %+v", l)
	}

	if failed := c.Republish(ctx, []MsgRef{{"ORDERS", 1}}, ""); len(failed) != 0 {
		t.Fatal(failed)
	}
	s, _ := js.Stream(ctx, "ORDERS")
	m, err := s.GetMsg(ctx, 2)
	if err != nil || string(m.Data) != "boom" || m.Header.Get("Tenant") != "eu" || m.Header.Get("HeyNATS-Republished-From") != "ORDERS/1" {
		t.Fatalf("republished: %+v %v", m, err)
	}

	if failed := c.DeleteMsgs(ctx, []MsgRef{{"ORDERS", 1}, {"NOPE", 1}}); len(failed) != 1 || failed[0].Stream != "NOPE" {
		t.Fatalf("delete failures: %+v", failed)
	}
	if d := waitDeadLetters(t, c, 1).Items[0]; !d.Gone || d.Data != "" {
		t.Fatalf("deleted message should be gone: %+v", d)
	}
}

func TestCaptureKeepsDeadLettersWithoutListener(t *testing.T) {
	srv := natstest.Start(t)
	c := newDLQCred(t, srv, false)
	ctx := context.Background()
	if err := c.CaptureDeadLetters(ctx); err != nil {
		t.Fatal(err)
	}
	js := *c.JetStream
	if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "ORDERS", Subjects: []string{"orders.>"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := js.Publish(ctx, "orders.1", []byte("boom")); err != nil {
		t.Fatal(err)
	}
	exhaust(t, js, "proc")

	l := waitDeadLetters(t, c, 1)
	if !l.Captured || l.Items[0].Seq != 1 || l.Items[0].Data != "boom" {
		t.Fatalf("captured: %+v", l)
	}
}
