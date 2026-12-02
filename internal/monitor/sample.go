package monitor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

// Sample counts messages per subject seen by a short subscription; payloads are never kept.
type Sample struct {
	Prefix  string         `json:"prefix"`
	Started time.Time      `json:"started"`
	Seconds float64        `json:"seconds"`
	Total   int            `json:"total"`
	Counts  map[string]int `json:"counts"`
	// Stopped is empty while running, else duration, max_messages, rate, cancelled or denied.
	Stopped string `json:"stopped,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Limits, vars so tests can shorten them.
var (
	sampleFor  = 60 * time.Second
	sampleMax  = 100_000
	sampleRate = 10_000 // msgs per second; above it we stop instead of loading the app and the server
)

// Sample subscribes to prefix.> (or > for no prefix) until a limit hits or ctx ends,
// calling progress about every second. The finished sample is kept for suggestions.
func (m *Monitor) Sample(ctx context.Context, prefix string, progress func(Sample)) (Sample, error) {
	subject := ">"
	if prefix != "" {
		if strings.ContainsAny(prefix, "*> \t") || strings.HasPrefix(prefix, ".") || strings.HasSuffix(prefix, ".") || strings.Contains(prefix, "..") {
			return Sample{}, fmt.Errorf("%w: prefix must be literal tokens like orders.eu", ErrBadRequest)
		}
		subject = prefix + ".>"
	}

	s := Sample{Prefix: prefix, Started: time.Now(), Counts: map[string]int{}}
	msgs := make(chan string, 4096)
	before := m.nc.LastError()
	sub, err := m.nc.Subscribe(subject, func(msg *nats.Msg) {
		select {
		case msgs <- msg.Subject:
		default: // the counter is behind; the rate limit stops us shortly
		}
	})
	if err != nil {
		return s, err
	}
	defer func() { _ = sub.Unsubscribe() }()
	// The server answers a forbidden SUB with an async -ERR, which lands before the flush PONG.
	if err := m.nc.FlushTimeout(2 * time.Second); err != nil {
		return s, err
	}
	if e := m.nc.LastError(); e != before && errors.Is(e, nats.ErrPermissionViolation) && strings.Contains(e.Error(), subject) {
		s.Stopped, s.Error = "denied", "Not allowed to subscribe to "+subject
		return s, nil
	}

	end := time.NewTimer(sampleFor)
	defer end.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	inSecond := 0
	for s.Stopped == "" {
		select {
		case subj := <-msgs:
			if strings.HasPrefix(subj, "$SYS.") || strings.HasPrefix(subj, "_INBOX.") {
				continue
			}
			s.Counts[subj]++
			s.Total++
			inSecond++
			switch {
			case s.Total >= sampleMax:
				s.Stopped = "max_messages"
			case inSecond > sampleRate:
				s.Stopped = "rate"
			}
		case <-tick.C:
			inSecond = 0
			s.Seconds = time.Since(s.Started).Seconds()
			if progress != nil {
				progress(s.clone())
			}
		case <-end.C:
			s.Stopped = "duration"
		case <-ctx.Done():
			s.Stopped = "cancelled"
		}
	}
	s.Seconds = time.Since(s.Started).Seconds()
	m.mu.Lock()
	m.lastSample = s.clone()
	m.mu.Unlock()
	return s, nil
}

func (s Sample) clone() Sample {
	s.Counts = maps.Clone(s.Counts)
	return s
}

// LastSample is the most recent finished sample, nil if none ran.
func (m *Monitor) LastSample() *Sample {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastSample.Started.IsZero() {
		return nil
	}
	s := m.lastSample.clone()
	return &s
}
