package events

import (
	"context"
	"testing"
	"time"

	"github.com/astergaze-solutions/heynats/internal/testutil/natstest"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const devPassword = "Lm2KZ22PCKB9GjwUYzxnXAm9IyDM8svZZUSp7tSOYcQ="

func TestParse(t *testing.T) {
	now := time.Now()
	cases := []struct {
		subject, data, typ, summary string
	}{
		{"$JS.EVENT.ADVISORY.STREAM.CREATED.ORDERS", `{"action":"create"}`, "stream.created", "Stream ORDERS created"},
		{"$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.ORDERS.proc", `{"stream_seq":42,"deliveries":5}`, "consumer.max_deliveries", "Message 42 hit max deliveries (5) on ORDERS/proc"},
		{"$JS.EVENT.ADVISORY.STREAM.LEADER_ELECTED.ORDERS", `{"leader":"n2"}`, "stream.leader_elected", "Stream ORDERS leader elected: n2"},
		{"$JS.EVENT.ADVISORY.SERVER.OUT_OF_RESOURCES", `{"server":"n1"}`, "server.out_of_resources", "Out of resources"},
		{"$SYS.ACCOUNT.APP.DISCONNECT", `{"server":{"name":"n1"},"client":{"name":"worker"},"reason":"Client Closed"}`, "client.disconnect", "worker disconnected from n1: Client Closed"},
		{"$SYS.SERVER.NABC.SHUTDOWN", ``, "server.shutdown", "Server NABC shut down"},
	}
	for _, c := range cases {
		e, ok := Parse(c.subject, []byte(c.data), now)
		if !ok || e.Type != c.typ || e.Summary != c.summary {
			t.Errorf("%s: got %v %q %q", c.subject, ok, e.Type, e.Summary)
		}
	}
	if _, ok := Parse("$JS.EVENT.ADVISORY.API", []byte(`{}`), now); ok {
		t.Error("API audit should be dropped")
	}
}

func TestRingKeepsNewest(t *testing.T) {
	l := newLog(3)
	for range 5 {
		l.add(Event{Type: "x"})
	}
	all := l.Since(0, 100)
	if len(all) != 3 || all[0].ID != 3 || all[2].ID != 5 {
		t.Fatalf("ring: %+v", all)
	}
	if got := l.Since(4, 100); len(got) != 1 || got[0].ID != 5 {
		t.Fatalf("since 4: %+v", got)
	}
	if got := l.Since(0, 1); len(got) != 1 || got[0].ID != 5 {
		t.Fatalf("limit 1: %+v", got)
	}
}

func waitFor(t *testing.T, l *Log, typ string) Event {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		for _, e := range l.Since(0, ringSize) {
			if e.Type == typ {
				return e
			}
		}
	}
	t.Fatalf("no %s event in %+v", typ, l.Since(0, ringSize))
	return Event{}
}

func connect(t *testing.T, url, user string) *nats.Conn {
	nc, err := nats.Connect(url, nats.UserInfo(user, devPassword), natstest.ConnectTimeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc
}

func TestStreamAndClientEvents(t *testing.T) {
	c := natstest.StartCluster(t, 3, "../../nats.conf")
	url := c.Servers[0].ClientURL()

	app, sys := New(), New()
	admin := connect(t, url, "admin")
	if err := app.Listen(admin, false); err != nil {
		t.Fatal(err)
	}
	if err := sys.Listen(connect(t, url, "sys"), true); err != nil {
		t.Fatal(err)
	}

	js, _ := jetstream.New(admin)
	ctx := context.Background()
	// The meta leader takes a moment after start.
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if _, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "ORDERS", Subjects: []string{"orders.>"}}); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	if err := js.DeleteStream(ctx, "ORDERS"); err != nil {
		t.Fatal(err)
	}
	if e := waitFor(t, app, "stream.created"); e.Stream != "ORDERS" {
		t.Fatalf("created: %+v", e)
	}
	waitFor(t, app, "stream.deleted")

	client, err := nats.Connect(url, nats.UserInfo("admin", devPassword), nats.Name("worker"), natstest.ConnectTimeout)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	if e := waitFor(t, sys, "client.disconnect"); e.Account != "APP" || e.Server != "n1" {
		t.Fatalf("disconnect: %+v", e)
	}
}
