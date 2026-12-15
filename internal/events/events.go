// Package events keeps the latest JetStream advisories and, for system
// account users, client and server events, and fans new ones out to watchers.
package events

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
)

const ringSize = 10_000

type Event struct {
	ID       uint64          `json:"id"`
	Type     string          `json:"type"` // e.g. stream.created, consumer.max_deliveries, client.disconnect
	Time     time.Time       `json:"time"`
	Server   string          `json:"server,omitempty"`
	Account  string          `json:"account,omitempty"`
	Stream   string          `json:"stream,omitempty"`
	Consumer string          `json:"consumer,omitempty"`
	Summary  string          `json:"summary"`
	Raw      json.RawMessage `json:"raw,omitempty"`
}

// Log is a ring of the newest events. It outlives a connection, so history
// and watchers survive a reconnect; subscriptions die with their connection.
type Log struct {
	mu    sync.Mutex
	size  int
	ring  []Event // oldest first
	next  uint64
	watch map[chan Event]struct{}
}

func New() *Log { return newLog(ringSize) }

func newLog(size int) *Log { return &Log{size: size, watch: map[chan Event]struct{}{}} }

// Listen subscribes nc to JetStream advisories, and to connect, disconnect,
// shutdown and lame duck events when system is set.
func (l *Log) Listen(nc *nats.Conn, system bool) error {
	subjects := []string{"$JS.EVENT.ADVISORY.>"}
	if system {
		subjects = append(subjects,
			"$SYS.ACCOUNT.*.CONNECT", "$SYS.ACCOUNT.*.DISCONNECT",
			"$SYS.SERVER.*.SHUTDOWN", "$SYS.SERVER.*.LAMEDUCK")
	}
	for _, s := range subjects {
		if _, err := nc.Subscribe(s, func(m *nats.Msg) {
			if e, ok := Parse(m.Subject, m.Data, time.Now()); ok {
				l.add(e)
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

func (l *Log) add(e Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	e.ID = l.next
	l.ring = append(l.ring, e)
	if len(l.ring) > l.size {
		l.ring = l.ring[len(l.ring)-l.size:]
	}
	for ch := range l.watch {
		select {
		case ch <- e:
		default: // a slow watcher misses live events, it can refetch with ?since=
		}
	}
}

// Since returns up to limit of the newest events with an id above since.
func (l *Log) Since(since uint64, limit int) []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	start := 0
	if len(l.ring) > 0 && since >= l.ring[0].ID {
		start = min(int(since-l.ring[0].ID)+1, len(l.ring))
	}
	start = max(start, len(l.ring)-limit)
	return append([]Event{}, l.ring[start:]...)
}

// Watch returns a channel of new events; call the func to stop.
func (l *Log) Watch() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	l.mu.Lock()
	l.watch[ch] = struct{}{}
	l.mu.Unlock()
	return ch, func() {
		l.mu.Lock()
		delete(l.watch, ch)
		l.mu.Unlock()
	}
}

type body struct {
	Timestamp time.Time       `json:"timestamp"`
	Server    json.RawMessage `json:"server"` // object in system events, a name in some advisories
	Client    struct {
		Account string `json:"acc"`
		User    string `json:"user"`
		Name    string `json:"name"`
		Host    string `json:"host"`
	} `json:"client"`
	Reason     string `json:"reason"`
	Leader     string `json:"leader"`
	StreamSeq  uint64 `json:"stream_seq"`
	Deliveries uint64 `json:"deliveries"`
}

func (b body) serverName() string {
	var s struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(b.Server, &s) == nil {
		return s.Name
	}
	var name string
	_ = json.Unmarshal(b.Server, &name)
	return name
}

// Parse turns one advisory or system event into an Event. API audits are
// dropped: HeyNATS's own polling would fill the ring with them.
func Parse(subject string, data []byte, now time.Time) (Event, bool) {
	var b body
	_ = json.Unmarshal(data, &b)
	e := Event{Time: now, Server: b.serverName()}
	if !b.Timestamp.IsZero() {
		e.Time = b.Timestamp
	}
	if json.Valid(data) {
		e.Raw = data
	}
	t := strings.Split(subject, ".")
	switch {
	case len(t) >= 5 && t[0] == "$JS" && t[3] != "API":
		e.Type = strings.ToLower(t[3] + "." + t[4])
		if len(t) > 5 {
			e.Stream = t[5]
		}
		if len(t) > 6 {
			e.Consumer = t[6]
		}
		e.Summary = advisorySummary(e, b, strings.ToLower(strings.ReplaceAll(t[4], "_", " ")))
	case len(t) == 4 && t[0] == "$SYS" && t[1] == "ACCOUNT":
		e.Type, e.Account = "client."+strings.ToLower(t[3]), t[2]
		e.Summary = clientSummary(e, b)
	case len(t) == 4 && t[0] == "$SYS" && t[1] == "SERVER":
		e.Type = "server." + strings.ToLower(t[3])
		if e.Server == "" {
			e.Server = t[2]
		}
		e.Summary = "Server " + e.Server + " shut down"
		if t[3] == "LAMEDUCK" {
			e.Summary = "Server " + e.Server + " entered lame duck mode"
		}
	default:
		return Event{}, false
	}
	return e, true
}

func advisorySummary(e Event, b body, verb string) string {
	switch e.Type {
	case "consumer.max_deliveries":
		return fmt.Sprintf("Message %d hit max deliveries (%d) on %s/%s", b.StreamSeq, b.Deliveries, e.Stream, e.Consumer)
	case "consumer.msg_terminated":
		s := fmt.Sprintf("Message %d terminated on %s/%s", b.StreamSeq, e.Stream, e.Consumer)
		if b.Reason != "" {
			s += ": " + b.Reason
		}
		return s
	}
	s := verb
	switch {
	case e.Consumer != "":
		s = "Consumer " + e.Stream + "/" + e.Consumer + " " + verb
	case e.Stream != "":
		s = "Stream " + e.Stream + " " + verb
	}
	if b.Leader != "" {
		s += ": " + b.Leader
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func clientSummary(e Event, b body) string {
	who := cmp.Or(b.Client.Name, b.Client.User, b.Client.Host, "A client")
	verb := "connected to"
	if e.Type == "client.disconnect" {
		verb = "disconnected from"
	}
	s := fmt.Sprintf("%s %s %s", who, verb, cmp.Or(e.Server, "a server"))
	if b.Reason != "" {
		s += ": " + b.Reason
	}
	return s
}
