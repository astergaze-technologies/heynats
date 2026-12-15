package pkg

import (
	"context"
	"errors"
	"sync"

	"github.com/astergaze-solutions/heynats/internal/probe"
)

var ErrProbeRunning = errors.New("a probe is already running for this connection")

var probing sync.Map // *NATSCredential -> struct{}: one probe at a time per session

// Probe runs one latency probe; a second one is refused until the first ends.
func (nc *NATSCredential) Probe(ctx context.Context, req probe.Request) (*probe.Result, error) {
	if _, busy := probing.LoadOrStore(nc, struct{}{}); busy {
		return nil, ErrProbeRunning
	}
	defer probing.Delete(nc)
	return probe.Run(ctx, nc.Conn, req)
}
