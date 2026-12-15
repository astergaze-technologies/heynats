package monitor

import (
	"context"
	"testing"
	"time"

	"github.com/astergaze-solutions/heynats/internal/testutil/natstest"
	"github.com/nats-io/nats.go/jetstream"
)

func traceUntil(t *testing.T, m *Monitor, req TraceRequest, ok func(*Trace) bool) *Trace {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		tr, err := m.Trace(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if ok(tr) {
			return tr
		}
		if time.Now().After(deadline) {
			t.Fatalf("trace never matched: %+v", tr)
		}
	}
}

func TestTraceAcrossRouteToSubscriber(t *testing.T) {
	c := natstest.StartCluster(t, 3, "../../nats.conf")
	m := New(connect(t, c, 0, "admin"))
	sub, err := connect(t, c, 1, "admin").SubscribeSync("trace.x")
	if err != nil {
		t.Fatal(err)
	}

	tr := traceUntil(t, m, TraceRequest{Subject: "trace.x"}, func(tr *Trace) bool { return tr.Delivered == 1 })
	if len(tr.Hops) != 2 || tr.Hops[0].Server != "n1" || tr.Hops[1].Server != "n2" || tr.Hops[1].Hop == "" {
		t.Fatalf("hops: %+v", tr.Hops)
	}
	if in := tr.Hops[0].Steps[0]; in.Type != "in" || in.Kind != kindClient || in.Subject != "trace.x" {
		t.Fatalf("ingress: %+v", in)
	}
	if tr.Summary != "Would be delivered to 1 subscriber on 1 server" || len(tr.Missing) != 0 {
		t.Fatalf("summary: %q missing %v", tr.Summary, tr.Missing)
	}
	if _, err := sub.NextMsg(300 * time.Millisecond); err == nil {
		t.Fatal("trace-only message was delivered")
	}

	if _, err := m.Trace(context.Background(), TraceRequest{Subject: "trace.x", Deliver: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := sub.NextMsg(2 * time.Second); err != nil {
		t.Fatalf("real message not delivered: %v", err)
	}
}

func TestTraceStreamAndNobodyListening(t *testing.T) {
	c := natstest.StartCluster(t, 3, "../../nats.conf")
	admin := connect(t, c, 0, "admin")
	m := New(admin)
	js, _ := jetstream.New(admin)
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if _, err := js.CreateStream(context.Background(), jetstream.StreamConfig{Name: "ORDERS", Subjects: []string{"orders.>"}}); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}

	tr := traceUntil(t, m, TraceRequest{Subject: "orders.1"}, func(tr *Trace) bool { return len(tr.Stored) == 1 })
	if tr.Stored[0] != "ORDERS" || tr.Delivered != 0 {
		t.Fatalf("stream trace: %+v", tr)
	}

	tr, err := m.Trace(context.Background(), TraceRequest{Subject: "nobody.here"})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Summary != "No egress: nobody is listening" {
		t.Fatalf("summary: %q", tr.Summary)
	}
}

func TestSummarizeMissingHop(t *testing.T) {
	tr := Summarize([]TraceHop{{Server: "n1", Steps: []TraceStep{
		{Type: "in", Subject: "a"},
		{Type: "eg", Kind: 1, Hop: "1"},
	}}}, true)
	if len(tr.Missing) != 1 || tr.Missing[0] != "1" {
		t.Fatalf("missing: %+v", tr)
	}
	if len(Summarize(nil, true).Hops) != 0 {
		t.Fatal("no reports should give an empty hop list")
	}
}
