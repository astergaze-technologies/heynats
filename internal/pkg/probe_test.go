package pkg

import (
	"context"
	"errors"
	"testing"

	"github.com/astergaze-solutions/heynats/internal/probe"
)

func TestOneProbeAtATime(t *testing.T) {
	nc := &NATSCredential{}
	probing.Store(nc, struct{}{})
	defer probing.Delete(nc)
	if _, err := nc.Probe(context.Background(), probe.Request{Kind: "publish"}); !errors.Is(err, ErrProbeRunning) {
		t.Fatalf("second probe: %v", err)
	}
}
