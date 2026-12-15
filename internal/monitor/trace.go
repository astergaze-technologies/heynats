package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

// traceWait: how long to wait for hops that haven't reported; servers older
// than 2.11 never do.
var traceWait = 2 * time.Second

// kindClient: egress kind for an end-user connection (nats-server's CLIENT).
const kindClient = 0

// TraceStep is one trace event; which fields are set depends on Type:
// in (ingress), sm (subject mapping), se (stream export), si (service
// import), js (JetStream), eg (egress).
type TraceStep struct {
	Type       string    `json:"type"`
	TS         time.Time `json:"ts"`
	Kind       int       `json:"kind"`
	Name       string    `json:"name,omitempty"`
	Account    string    `json:"acc,omitempty"`
	Subject    string    `json:"subj,omitempty"`
	From       string    `json:"from,omitempty"`
	To         string    `json:"to,omitempty"`
	Stream     string    `json:"stream,omitempty"`
	NoInterest bool      `json:"nointerest,omitempty"`
	Hop        string    `json:"hop,omitempty"` // egress to a server: the hop id it reports under
	Sub        string    `json:"sub,omitempty"`
	Queue      string    `json:"queue,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// TraceHop is what one server reported; Hop is "" for the first server.
type TraceHop struct {
	Server string      `json:"server"`
	Hop    string      `json:"hop,omitempty"`
	Steps  []TraceStep `json:"steps"`
}

type Trace struct {
	TraceOnly bool       `json:"trace_only"`
	Hops      []TraceHop `json:"hops"`
	Missing   []string   `json:"missing,omitempty"` // hops that never reported
	Delivered int        `json:"delivered"`         // client subscriptions reached
	Servers   []string   `json:"servers"`           // servers with such a subscription
	Stored    []string   `json:"stored,omitempty"`  // streams that took it
	Summary   string     `json:"summary"`
}

type TraceRequest struct {
	Subject string            `json:"subject" binding:"required"`
	Headers map[string]string `json:"headers"`
	Payload string            `json:"payload"`
	Deliver bool              `json:"deliver"` // false: Nats-Trace-Only, nothing is delivered
}

// Trace publishes a message with Nats-Trace-Dest and gathers each server's
// report until every hop has answered or traceWait passes.
func (m *Monitor) Trace(ctx context.Context, req TraceRequest) (*Trace, error) {
	inbox := m.nc.NewRespInbox()
	reports := make(chan *nats.Msg, 64)
	sub, err := m.nc.ChanSubscribe(inbox, reports)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sub.Unsubscribe() }()

	msg := nats.NewMsg(req.Subject)
	msg.Data = []byte(req.Payload)
	for k, v := range req.Headers {
		msg.Header.Set(k, v)
	}
	msg.Header.Set("Nats-Trace-Dest", inbox)
	if !req.Deliver {
		msg.Header.Set("Nats-Trace-Only", "true")
	}
	if err := m.nc.PublishMsg(msg); err != nil {
		return nil, err
	}

	var hops []TraceHop
	timeout := time.NewTimer(traceWait)
	defer timeout.Stop()
	for len(hops) == 0 || len(missing(hops)) > 0 {
		select {
		case r := <-reports:
			var ev struct {
				Server  ServerInfo `json:"server"`
				Request struct {
					Header map[string][]string `json:"header"`
				} `json:"request"`
				Events []TraceStep `json:"events"`
			}
			if err := json.Unmarshal(r.Data, &ev); err != nil {
				return nil, fmt.Errorf("trace report: %w", err)
			}
			h := TraceHop{Server: ev.Server.Name, Steps: ev.Events}
			if v := ev.Request.Header["Nats-Trace-Hop"]; len(v) > 0 {
				h.Hop = v[0]
			}
			hops = append(hops, h)
		case <-timeout.C:
			return Summarize(hops, !req.Deliver), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return Summarize(hops, !req.Deliver), nil
}

// missing lists hop ids some server sent the message to that haven't reported.
func missing(hops []TraceHop) []string {
	seen := map[string]bool{}
	for _, h := range hops {
		seen[h.Hop] = true
	}
	var out []string
	for _, h := range hops {
		for _, s := range h.Steps {
			if s.Type == "eg" && s.Hop != "" && !seen[s.Hop] {
				out = append(out, s.Hop)
			}
		}
	}
	return out
}

// Summarize orders hops by hop id and says in one line what happened.
func Summarize(hops []TraceHop, traceOnly bool) *Trace {
	slices.SortFunc(hops, func(a, b TraceHop) int { return strings.Compare(a.Hop, b.Hop) })
	t := &Trace{TraceOnly: traceOnly, Hops: hops, Missing: missing(hops), Servers: []string{}}
	if t.Hops == nil {
		t.Hops = []TraceHop{}
	}
	var errs []string
	for _, h := range hops {
		for _, s := range h.Steps {
			switch {
			case s.Error != "":
				errs = append(errs, fmt.Sprintf("%s on %s", s.Error, h.Server))
			case s.Type == "eg" && s.Kind == kindClient:
				t.Delivered++
				if !slices.Contains(t.Servers, h.Server) {
					t.Servers = append(t.Servers, h.Server)
				}
			case s.Type == "js" && !s.NoInterest:
				t.Stored = append(t.Stored, s.Stream)
			}
		}
	}

	var parts []string
	if t.Delivered > 0 {
		parts = append(parts, fmt.Sprintf("delivered to %s on %s",
			plural(t.Delivered, "subscriber"), plural(len(t.Servers), "server")))
	}
	if len(t.Stored) > 0 {
		parts = append(parts, "stored in "+strings.Join(t.Stored, ", "))
	}
	switch {
	case len(hops) == 0:
		t.Summary = "No trace report: the server may be older than 2.11"
		return t
	case len(parts) == 0:
		t.Summary = "No egress: nobody is listening"
	default:
		t.Summary = strings.Join(parts, ", ")
		if traceOnly {
			t.Summary = "Would be " + t.Summary
		} else {
			t.Summary = strings.ToUpper(t.Summary[:1]) + t.Summary[1:]
		}
	}
	if len(errs) > 0 {
		t.Summary += "; errors: " + strings.Join(errs, "; ")
	}
	if len(t.Missing) > 0 {
		t.Summary += fmt.Sprintf("; %s didn't report (older than 2.11 or no answer in %s)", plural(len(t.Missing), "hop"), traceWait)
	}
	return t
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
