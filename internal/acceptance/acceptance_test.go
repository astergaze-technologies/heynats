//go:build acceptance

package acceptance

import (
	"context"
	"testing"
	"time"

	"github.com/astergaze-solutions/heynats/internal/diagnose"
	"github.com/astergaze-solutions/heynats/internal/monitor"
	"github.com/astergaze-solutions/heynats/internal/pkg"
	"github.com/astergaze-solutions/heynats/internal/testutil/natstest"
	"github.com/astergaze-solutions/heynats/internal/util"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const conf = "testdata/acceptance.conf"

func connect(t *testing.T, url, user string) *nats.Conn {
	t.Helper()
	nc, err := nats.Connect(url, nats.UserInfo(user, "pass"), natstest.ConnectTimeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	return nc
}

func credential(t *testing.T, nc *nats.Conn) *pkg.NATSCredential {
	js, _ := jetstream.New(nc)
	c := &pkg.NATSCredential{Conn: nc, JetStream: &js, Monitor: monitor.New(nc)}
	c.Diagnose = diagnose.Start(c.Monitor, time.Hour)
	t.Cleanup(c.Diagnose.Stop)
	return c
}

func eventually(t *testing.T, what string, wait time.Duration, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(wait); !ok(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestStoppedNodeShowsInHealthWithin10s(t *testing.T) {
	nodes := natstest.StartNodes(t, 3, conf)
	d := diagnose.Start(monitor.New(connect(t, nodes.URL(0), "sys")), 500*time.Millisecond)
	defer d.Stop()
	eventually(t, "3 healthy servers", 20*time.Second, func() bool {
		r := d.Report()
		return r.Verdict == "healthy" && len(r.Servers) == 3
	})

	nodes.Stop(2)
	start := time.Now()
	eventually(t, "server.unreachable for n3", 10*time.Second, func() bool {
		for _, f := range d.Report().Findings {
			if f.RuleID == "server.unreachable" && f.Resource == "server:n3" {
				return true
			}
		}
		return false
	})
	t.Logf("n3 reported unreachable after %s", time.Since(start).Round(time.Millisecond))
}

func TestWizardFindsEachFailure(t *testing.T) {
	nodes := natstest.StartNodes(t, 3, conf)
	admin := connect(t, nodes.URL(0), "admin")
	app := credential(t, admin)
	js := *app.JetStream
	ctx := context.Background()
	eventually(t, "JetStream ready", 20*time.Second, func() bool {
		_, err := js.CreateStream(ctx, jetstream.StreamConfig{Name: "ORDERS", Subjects: []string{"orders.>"}})
		return err == nil
	})
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(js.CreateStream(ctx, jetstream.StreamConfig{Name: "LIMITED", Subjects: []string{"lim.>"}, MaxMsgs: 1, Discard: jetstream.DiscardNew}))
	must(js.Publish(ctx, "lim.x", nil))
	must(js.CreateConsumer(ctx, "ORDERS", jetstream.ConsumerConfig{Durable: "us", FilterSubject: "orders.us.>"}))
	must(js.CreateConsumer(ctx, "ORDERS", jetstream.ConsumerConfig{Durable: "busy", MaxAckPending: 1, AckPolicy: jetstream.AckExplicitPolicy}))
	must(js.Publish(ctx, "orders.eu.1", nil))
	busy, _ := js.Consumer(ctx, "ORDERS", "busy")
	b, _ := busy.Fetch(1)
	for range b.Messages() { // unacked: ack pending at its max of 1
	}
	paused := util.ServerMinVersion(admin, 2, 11, 0)
	if paused {
		until := time.Now().Add(time.Hour)
		must(js.CreateConsumer(ctx, "ORDERS", jetstream.ConsumerConfig{Durable: "paused", PauseUntil: &until}))
	}
	// A subscriber on another node: found by trace on 2.11+, by subscriptions before.
	sub, err := connect(t, nodes.URL(1), "admin").SubscribeSync("listened.>")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	cases := []struct {
		name  string
		cred  *pkg.NATSCredential
		req   pkg.DeliveryRequest
		cause string
		skip  bool
	}{
		{"no subscriber", app, pkg.DeliveryRequest{Target: "subscriber", Subject: "nobody.here"}, "listener", false},
		{"subscriber on another node", app, pkg.DeliveryRequest{Target: "subscriber", Subject: "listened.a"}, "", false},
		{"wrong filter", app, pkg.DeliveryRequest{Target: "consumer", Stream: "ORDERS", Consumer: "us", Subject: "orders.eu.1"}, "filter", false},
		{"paused consumer", app, pkg.DeliveryRequest{Target: "consumer", Stream: "ORDERS", Consumer: "paused", Subject: "orders.eu.1"}, "delivering", !paused},
		{"full ack pending", app, pkg.DeliveryRequest{Target: "consumer", Stream: "ORDERS", Consumer: "busy", Subject: "orders.eu.1"}, "delivering", false},
		{"stream limit", app, pkg.DeliveryRequest{Target: "stream", Subject: "lim.y"}, "limits", false},
		{"permission denied", credential(t, connect(t, nodes.URL(0), "restricted")), pkg.DeliveryRequest{Target: "stream", Subject: "orders.eu.1"}, "publish", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.skip {
				t.Skip("consumer pause needs NATS 2.11")
			}
			var r *pkg.DeliveryReport
			// Interest and consumer state take a moment to spread over the cluster.
			eventually(t, "cause "+c.cause, 10*time.Second, func() bool {
				var err error
				if r, err = c.cred.DiagnoseDelivery(ctx, c.req); err != nil {
					t.Fatal(err)
				}
				return r.Cause == c.cause
			})
		})
	}
}

func TestGatedFeaturesSayWhy(t *testing.T) {
	nodes := natstest.StartNodes(t, 3, conf)
	admin := connect(t, nodes.URL(0), "admin")
	newer := util.ServerMinVersion(admin, 2, 11, 0)

	var caps *monitor.Capabilities
	eventually(t, "capabilities", 10*time.Second, func() bool {
		var err error
		caps, err = monitor.New(admin).Capabilities()
		return err == nil
	})
	want := map[string]string{
		"servers":                  "Requires a system account user",
		"connections.all_accounts": "Requires a system account user",
		"connections.kick":         "Requires a system account user",
		"trace":                    "Requires NATS 2.11",
		"consumers.pause":          "Requires NATS 2.11",
	}
	if newer {
		want["trace"], want["consumers.pause"] = "", ""
	}
	for name, reason := range want {
		f := caps.Features[name]
		if f.OK != (reason == "") || f.Reason != reason {
			t.Errorf("%s: %+v, want reason %q", name, f, reason)
		}
	}

	sysCaps, err := monitor.New(connect(t, nodes.URL(0), "sys")).Capabilities()
	if err != nil {
		t.Fatal(err)
	}
	if !sysCaps.Features["connections.kick"].OK || !sysCaps.Features["servers"].OK {
		t.Errorf("system user: %+v", sysCaps.Features)
	}
}
