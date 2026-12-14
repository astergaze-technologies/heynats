package monitor

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/astergaze-solutions/heynats/internal/testutil/natstest"
)

func TestSample(t *testing.T) {
	c := natstest.StartCluster(t, 3, "../../nats.conf")
	admin := connect(t, c, 0, "admin")
	m := New(admin)
	pub := connect(t, c, 0, "admin")
	js, _ := jetstream.New(pub)
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if _, err := js.CreateStream(context.Background(), jetstream.StreamConfig{Name: "ORDERS", Subjects: []string{"orders.>"}}); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	defer func(f time.Duration, n int) { sampleFor, sampleMax = f, n }(sampleFor, sampleMax)
	sampleFor, sampleMax = 1500*time.Millisecond, 5

	publish := func(subjects ...string) {
		time.Sleep(100 * time.Millisecond) // let the sample subscribe first
		for _, s := range subjects {
			_ = pub.Publish(s, nil)
		}
		_ = pub.Flush()
	}

	go publish("x.a", "x.a", "x.b", "_INBOX.x.y", "other.z")
	s, err := m.Sample(context.Background(), "", nil)
	if err != nil || s.Stopped != "duration" || s.Counts["x.a"] != 2 || s.Counts["x.b"] != 1 || s.Counts["other.z"] != 1 || s.Total != 4 {
		t.Fatalf("duration sample: %+v %v", s, err)
	}

	go publish("x.a", "x.a", "x.a", "x.a", "x.a", "x.a", "x.a", "other.z")
	if s, _ := m.Sample(context.Background(), "x", nil); s.Stopped != "max_messages" || s.Total != 5 || s.Counts["other.z"] != 0 {
		t.Fatalf("capped prefix sample: %+v", s)
	}

	got := m.Suggestions()
	if !slices.Contains(got, "orders.>") || !slices.Contains(got, "x.a") {
		t.Fatalf("suggestions miss stream subject or sample: %v", got)
	}

	limited := New(connect(t, c, 0, "mukezhz"))
	if s, err := limited.Sample(context.Background(), "", nil); err != nil || s.Stopped != "denied" {
		t.Fatalf("no permission for >: %+v %v", s, err)
	}
	if _, err := limited.Sample(context.Background(), "a.*", nil); err == nil {
		t.Fatal("wildcard prefix accepted")
	}
}
