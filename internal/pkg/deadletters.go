package pkg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/astergaze-solutions/heynats/internal/events"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	DLQStream       = "HEYNATS_DLQ"
	maxDeadLetters  = 200
	maxPreview      = 4096
	MaxDeadLetterOp = 100
	opPace          = 10 * time.Millisecond // ~100 msgs/s for bulk actions
)

var dlqSubjects = []string{
	"$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.>",
	"$JS.EVENT.ADVISORY.CONSUMER.MSG_TERMINATED.>",
}

// DeadLetter is a message a consumer gave up on, with the message itself
// when the stream still holds it.
type DeadLetter struct {
	ID         uint64            `json:"id"` // event id, or capture stream sequence
	Time       time.Time         `json:"time"`
	Stream     string            `json:"stream"`
	Consumer   string            `json:"consumer"`
	Seq        uint64            `json:"seq"`
	Deliveries uint64            `json:"deliveries,omitempty"`
	Reason     string            `json:"reason"`
	Subject    string            `json:"subject,omitempty"`
	Data       string            `json:"data,omitempty"`
	Truncated  bool              `json:"truncated,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Gone       bool              `json:"gone,omitempty"` // removed by limits, retention or a delete
}

type DeadLetterList struct {
	Items []DeadLetter `json:"items"`
	// Captured: read from the capture stream, so history predates this session.
	Captured bool `json:"captured"`
}

type MsgRef struct {
	Stream string `json:"stream" binding:"required"`
	Seq    uint64 `json:"seq" binding:"required"`
}

type MsgRefError struct {
	MsgRef
	Error string `json:"error"`
}

func (nc *NATSCredential) js() (jetstream.JetStream, error) {
	if nc.JetStream == nil {
		return nil, errors.New("not connected to JetStream")
	}
	return *nc.JetStream, nil
}

// DeadLetters lists the newest dead letters, from the capture stream when it
// exists, else from this session's event log.
func (nc *NATSCredential) DeadLetters(ctx context.Context) (*DeadLetterList, error) {
	js, err := nc.js()
	if err != nil {
		return nil, err
	}
	var evs []events.Event
	out := &DeadLetterList{Items: []DeadLetter{}}
	if s, err := js.Stream(ctx, DLQStream); err == nil {
		out.Captured = true
		if evs, err = captured(ctx, s); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, jetstream.ErrStreamNotFound) {
		return nil, err
	} else if nc.Events != nil {
		for _, e := range nc.Events.Since(0, 10_000) {
			if e.Type == "consumer.max_deliveries" || e.Type == "consumer.msg_terminated" {
				evs = append(evs, e)
			}
		}
	}
	evs = evs[max(0, len(evs)-maxDeadLetters):]

	streams := map[string]jetstream.Stream{}
	for i := len(evs) - 1; i >= 0; i-- {
		out.Items = append(out.Items, nc.deadLetter(ctx, js, streams, evs[i]))
	}
	return out, nil
}

func captured(ctx context.Context, s jetstream.Stream) ([]events.Event, error) {
	state := s.CachedInfo().State
	if state.Msgs == 0 {
		return nil, nil
	}
	first := state.FirstSeq
	if state.LastSeq >= maxDeadLetters {
		first = max(first, state.LastSeq-maxDeadLetters+1)
	}
	var evs []events.Event
	for seq := first; seq <= state.LastSeq; seq++ {
		m, err := s.GetMsg(ctx, seq)
		if errors.Is(err, jetstream.ErrMsgNotFound) {
			continue
		} else if err != nil {
			return nil, err
		}
		if e, ok := events.Parse(m.Subject, m.Data, m.Time); ok {
			e.ID = seq
			evs = append(evs, e)
		}
	}
	return evs, nil
}

func (nc *NATSCredential) deadLetter(ctx context.Context, js jetstream.JetStream, streams map[string]jetstream.Stream, e events.Event) DeadLetter {
	var adv struct {
		StreamSeq  uint64 `json:"stream_seq"`
		Deliveries uint64 `json:"deliveries"`
		Reason     string `json:"reason"`
	}
	_ = json.Unmarshal(e.Raw, &adv)
	d := DeadLetter{
		ID: e.ID, Time: e.Time, Stream: e.Stream, Consumer: e.Consumer,
		Seq: adv.StreamSeq, Deliveries: adv.Deliveries, Reason: "max deliveries",
	}
	if e.Type == "consumer.msg_terminated" {
		d.Reason = strings.TrimSpace("terminated " + adv.Reason)
	}
	s, ok := streams[e.Stream]
	if !ok {
		s, _ = js.Stream(ctx, e.Stream)
		streams[e.Stream] = s
	}
	if s == nil {
		d.Gone = true
		return d
	}
	m, err := s.GetMsg(ctx, d.Seq) // uses direct get when the stream allows it
	if err != nil {
		d.Gone = true
		return d
	}
	d.Subject, d.Headers = m.Subject, firstValues(m.Header)
	d.Data, d.Truncated = string(m.Data), len(m.Data) > maxPreview
	if d.Truncated {
		d.Data = string(m.Data[:maxPreview])
	}
	return d
}

func firstValues(h nats.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, v := range h {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return out
}

// Republish publishes each message again, to subject or its own subject.
// Nats-* headers are dropped: a kept Nats-Msg-Id would be deduplicated away.
func (nc *NATSCredential) Republish(ctx context.Context, refs []MsgRef, subject string) []MsgRefError {
	return nc.eachMsg(ctx, refs, func(s jetstream.Stream, r MsgRef) error {
		m, err := s.GetMsg(ctx, r.Seq)
		if err != nil {
			return err
		}
		out := nats.NewMsg(m.Subject)
		if subject != "" {
			out.Subject = subject
		}
		out.Data = m.Data
		for k, v := range m.Header {
			if !strings.HasPrefix(k, "Nats-") {
				out.Header[k] = v
			}
		}
		out.Header.Set("HeyNATS-Republished-From", fmt.Sprintf("%s/%d", r.Stream, r.Seq))
		return nc.Conn.PublishMsg(out)
	})
}

func (nc *NATSCredential) DeleteMsgs(ctx context.Context, refs []MsgRef) []MsgRefError {
	return nc.eachMsg(ctx, refs, func(s jetstream.Stream, r MsgRef) error {
		return s.DeleteMsg(ctx, r.Seq)
	})
}

func (nc *NATSCredential) eachMsg(ctx context.Context, refs []MsgRef, f func(jetstream.Stream, MsgRef) error) []MsgRefError {
	failed := []MsgRefError{}
	js, jsErr := nc.js()
	streams := map[string]jetstream.Stream{}
	do := func(r MsgRef) error {
		if jsErr != nil {
			return jsErr
		}
		s, ok := streams[r.Stream]
		if !ok {
			var err error
			if s, err = js.Stream(ctx, r.Stream); err != nil {
				return err
			}
			streams[r.Stream] = s
		}
		return f(s, r)
	}
	for i, r := range refs {
		if i > 0 {
			time.Sleep(opPace)
		}
		if err := do(r); err != nil {
			failed = append(failed, MsgRefError{r, err.Error()})
		}
	}
	if nc.Conn != nil {
		_ = nc.Conn.FlushTimeout(2 * time.Second)
	}
	return failed
}

// CaptureDeadLetters creates the stream that keeps dead-letter advisories
// even while HeyNATS isn't running.
func (nc *NATSCredential) CaptureDeadLetters(ctx context.Context) error {
	js, err := nc.js()
	if err != nil {
		return err
	}
	_, err = js.CreateStream(ctx, CaptureConfig)
	return err
}

// CaptureConfig is shown to the user before it is created.
var CaptureConfig = jetstream.StreamConfig{
	Name:        DLQStream,
	Description: "Dead-letter advisories kept by HeyNATS",
	Subjects:    dlqSubjects,
	MaxAge:      30 * 24 * time.Hour,
	MaxBytes:    64 << 20,
	Storage:     jetstream.FileStorage,
}
