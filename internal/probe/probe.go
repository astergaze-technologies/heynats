// Package probe measures request, publish and JetStream latency from the
// HeyNATS host.
package probe

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	MaxCount       = 1000
	MaxConcurrency = 10
	maxTimeout     = 5 * time.Second
	buckets        = 10
)

// MaxDuration caps a whole run; a var so tests can shorten it.
var MaxDuration = 60 * time.Second

type Request struct {
	Kind        string `json:"kind" binding:"required,oneof=request publish jetstream"`
	Subject     string `json:"subject"`
	Payload     string `json:"payload"`
	Count       int    `json:"count"`
	Concurrency int    `json:"concurrency"`
	TimeoutMs   int    `json:"timeout_ms"`
	TempStream  bool   `json:"temp_stream"` // jetstream: publish to a memory stream deleted afterwards, not to Subject
}

// Validate fills defaults and rejects what isn't allowed.
func (r *Request) Validate() error {
	r.Count = cmpOr(r.Count, 100)
	r.Concurrency = cmpOr(r.Concurrency, 1)
	r.TimeoutMs = cmpOr(r.TimeoutMs, 1000)
	switch {
	case r.Count < 1 || r.Count > MaxCount:
		return fmt.Errorf("count must be 1-%d", MaxCount)
	case r.Concurrency < 1 || r.Concurrency > MaxConcurrency:
		return fmt.Errorf("concurrency must be 1-%d", MaxConcurrency)
	case r.TimeoutMs < 1 || time.Duration(r.TimeoutMs)*time.Millisecond > maxTimeout:
		return fmt.Errorf("timeout must be 1-%dms", maxTimeout.Milliseconds())
	case r.Kind == "request" && r.Subject == "",
		r.Kind == "jetstream" && !r.TempStream && r.Subject == "":
		return errors.New("subject is required")
	}
	return nil
}

func cmpOr(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

type Bucket struct {
	UpToMs float64 `json:"up_to_ms"`
	Count  int     `json:"count"`
}

// Result: latencies in milliseconds over the successful operations.
type Result struct {
	Kind      string         `json:"kind"`
	Sent      int            `json:"sent"`
	OK        int            `json:"ok"`
	Errors    map[string]int `json:"errors"` // timeout, no responders, permission, other
	P50       float64        `json:"p50_ms"`
	P90       float64        `json:"p90_ms"`
	P99       float64        `json:"p99_ms"`
	Max       float64        `json:"max_ms"`
	Min       float64        `json:"min_ms"`
	Histogram []Bucket       `json:"histogram"`
	Cancelled bool           `json:"cancelled,omitempty"`
	TookMs    float64        `json:"took_ms"`
}

// Run sends req.Count operations, req.Concurrency at a time, until done,
// cancelled or MaxDuration passes; a cut-off run returns what it measured.
func Run(ctx context.Context, nc *nats.Conn, req Request) (*Result, error) {
	timeout := time.Duration(req.TimeoutMs) * time.Millisecond
	op, cleanup, err := operation(ctx, nc, req, timeout)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	ctx, cancel := context.WithTimeout(ctx, MaxDuration)
	defer cancel()
	start := time.Now()
	var (
		mu    sync.Mutex
		took  []time.Duration
		errs  = map[string]int{}
		sent  int
		next  = make(chan struct{})
		wg    sync.WaitGroup
		total = req.Count
	)
	for range req.Concurrency {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range next {
				t0 := time.Now()
				err := op(ctx, timeout)
				d := time.Since(t0)
				mu.Lock()
				if err != nil {
					errs[classify(err)]++
				} else {
					took = append(took, d)
				}
				mu.Unlock()
			}
		}()
	}
feed:
	for ; sent < total; sent++ {
		select {
		case next <- struct{}{}:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()

	r := Summarize(took, errs)
	r.Kind, r.Sent = req.Kind, sent
	r.Cancelled = sent < total || ctx.Err() != nil
	r.TookMs = ms(time.Since(start))
	return r, nil
}

// operation returns one probe call and what to undo afterwards.
func operation(ctx context.Context, nc *nats.Conn, req Request, timeout time.Duration) (func(context.Context, time.Duration) error, func(), error) {
	data := []byte(req.Payload)
	none := func() {}
	switch req.Kind {
	case "request":
		return func(ctx context.Context, t time.Duration) error {
			ctx, cancel := context.WithTimeout(ctx, t)
			defer cancel()
			_, err := nc.RequestWithContext(ctx, req.Subject, data)
			return err
		}, none, nil

	case "publish":
		// Each publish goes to its own subject under a private prefix, so
		// concurrent round trips can't be confused.
		prefix := nc.NewInbox()
		var waiting sync.Map
		var seq atomic.Int64
		sub, err := nc.Subscribe(prefix+".*", func(m *nats.Msg) {
			if ch, ok := waiting.Load(m.Subject); ok {
				close(ch.(chan struct{}))
			}
		})
		if err != nil {
			return nil, nil, err
		}
		if err := nc.FlushTimeout(timeout); err != nil {
			_ = sub.Unsubscribe()
			return nil, nil, err
		}
		return func(ctx context.Context, t time.Duration) error {
				subj := prefix + "." + strconv.FormatInt(seq.Add(1), 10)
				ch := make(chan struct{})
				waiting.Store(subj, ch)
				defer waiting.Delete(subj)
				if err := nc.Publish(subj, data); err != nil {
					return err
				}
				select {
				case <-ch:
					return nil
				case <-time.After(t):
					return nats.ErrTimeout
				case <-ctx.Done():
					return ctx.Err()
				}
			}, func() {
				_ = sub.Unsubscribe()
			}, nil

	case "jetstream":
		js, err := jetstream.New(nc)
		if err != nil {
			return nil, nil, err
		}
		cleanup := none
		if req.TempStream {
			id := strings.TrimPrefix(nats.NewInbox(), "_INBOX.")
			name := "HEYNATS_PROBE_" + id
			req.Subject = "heynats.probe." + id
			if _, err := js.CreateStream(ctx, jetstream.StreamConfig{
				Name: name, Subjects: []string{req.Subject}, Storage: jetstream.MemoryStorage,
				MaxBytes: 64 << 20, Description: "Temporary latency probe stream, deleted after the run",
			}); err != nil {
				return nil, nil, err
			}
			cleanup = func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = js.DeleteStream(ctx, name)
			}
		}
		return func(ctx context.Context, t time.Duration) error {
			ctx, cancel := context.WithTimeout(ctx, t)
			defer cancel()
			_, err := js.Publish(ctx, req.Subject, data)
			return err
		}, cleanup, nil
	}
	return nil, nil, fmt.Errorf("unknown probe kind %q", req.Kind)
}

func classify(err error) string {
	switch {
	case errors.Is(err, nats.ErrNoResponders), errors.Is(err, jetstream.ErrNoStreamResponse):
		return "no responders"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, nats.ErrTimeout):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case strings.Contains(strings.ToLower(err.Error()), "permission"):
		return "permission"
	}
	return "other"
}

// Summarize turns latencies into percentiles and a 10-bucket histogram.
func Summarize(took []time.Duration, errs map[string]int) *Result {
	r := &Result{OK: len(took), Errors: errs, Histogram: []Bucket{}}
	if len(took) == 0 {
		return r
	}
	slices.Sort(took)
	at := func(p float64) float64 { return ms(took[int(math.Ceil(p*float64(len(took))))-1]) }
	r.P50, r.P90, r.P99 = at(0.50), at(0.90), at(0.99)
	r.Min, r.Max = ms(took[0]), ms(took[len(took)-1])
	width := (r.Max - r.Min) / buckets
	for i := range buckets {
		r.Histogram = append(r.Histogram, Bucket{UpToMs: r.Min + width*float64(i+1)})
	}
	for _, d := range took {
		i := buckets - 1
		if width > 0 {
			i = min(int((ms(d)-r.Min)/width), buckets-1)
		}
		r.Histogram[i].Count++
	}
	return r
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
