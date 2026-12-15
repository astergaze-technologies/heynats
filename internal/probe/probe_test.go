package probe

import (
	"context"
	"testing"
	"time"

	"github.com/astergaze-solutions/heynats/internal/testutil/natstest"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func run(t *testing.T, ctx context.Context, nc *nats.Conn, req Request) *Result {
	t.Helper()
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}
	r, err := Run(ctx, nc, req)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestProbes(t *testing.T) {
	srv := natstest.Start(t)
	nc := natstest.Connect(t, srv)
	responder := natstest.Connect(t, srv)
	if _, err := responder.Subscribe("slow", func(m *nats.Msg) {
		time.Sleep(20 * time.Millisecond)
		_ = m.Respond(nil)
	}); err != nil {
		t.Fatal(err)
	}
	_ = responder.Flush()
	ctx := context.Background()

	t.Run("request with 20ms responder", func(t *testing.T) {
		r := run(t, ctx, nc, Request{Kind: "request", Subject: "slow", Count: 10})
		if r.OK != 10 || r.P50 < 20 || r.P50 > 40 || len(r.Histogram) != buckets {
			t.Fatalf("result: %+v", r)
		}
	})
	t.Run("no responders", func(t *testing.T) {
		r := run(t, ctx, nc, Request{Kind: "request", Subject: "nobody", Count: 5})
		if r.OK != 0 || r.Errors["no responders"] != 5 {
			t.Fatalf("result: %+v", r)
		}
	})
	t.Run("publish round trip", func(t *testing.T) {
		r := run(t, ctx, nc, Request{Kind: "publish", Count: 50, Concurrency: 5})
		if r.OK != 50 || r.Cancelled {
			t.Fatalf("result: %+v", r)
		}
	})
	t.Run("jetstream temp stream is removed", func(t *testing.T) {
		r := run(t, ctx, nc, Request{Kind: "jetstream", TempStream: true, Count: 20})
		if r.OK != 20 {
			t.Fatalf("result: %+v", r)
		}
		js, _ := jetstream.New(nc)
		for name := range js.StreamNames(ctx).Name() {
			t.Fatalf("stream %s left behind", name)
		}
	})
	t.Run("cancel stops the run", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		start := time.Now()
		r := run(t, ctx, nc, Request{Kind: "request", Subject: "slow", Count: 1000})
		if !r.Cancelled || r.Sent >= 1000 || time.Since(start) > 2*time.Second {
			t.Fatalf("result: %+v after %s", r, time.Since(start))
		}
	})
}

func TestSummarize(t *testing.T) {
	var took []time.Duration
	for i := 100; i >= 1; i-- {
		took = append(took, time.Duration(i)*time.Millisecond)
	}
	r := Summarize(took, map[string]int{})
	if r.P50 != 50 || r.P90 != 90 || r.P99 != 99 || r.Max != 100 || r.Min != 1 || r.Histogram[9].Count != 10 {
		t.Fatalf("summary: %+v", r)
	}
	if one := Summarize([]time.Duration{time.Millisecond}, nil); one.Histogram[9].Count != 1 {
		t.Fatalf("single value: %+v", one.Histogram)
	}
}

func TestValidate(t *testing.T) {
	for _, r := range []Request{
		{Kind: "request"},
		{Kind: "request", Subject: "a", Count: MaxCount + 1},
		{Kind: "request", Subject: "a", Concurrency: 11},
		{Kind: "jetstream"},
	} {
		if r.Validate() == nil {
			t.Errorf("should reject %+v", r)
		}
	}
}
