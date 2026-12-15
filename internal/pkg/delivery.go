package pkg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/astergaze-solutions/heynats/internal/diagnose"
	"github.com/astergaze-solutions/heynats/internal/monitor"
	"github.com/astergaze-solutions/heynats/internal/subject"
	"github.com/nats-io/nats.go/jetstream"
)

// DeliveryRequest: where a message on Subject should end up. Target is
// subscriber, stream, consumer or kv; kv uses Bucket and Key instead of Subject.
type DeliveryRequest struct {
	Target   string `json:"target" binding:"required,oneof=subscriber stream consumer kv"`
	Subject  string `json:"subject"`
	Stream   string `json:"stream"`
	Consumer string `json:"consumer"`
	Bucket   string `json:"bucket"`
	Key      string `json:"key"`
}

const (
	CheckOK      = "ok"
	CheckFail    = "fail"
	CheckUnknown = "unknown"
)

type DeliveryCheck struct {
	ID       string              `json:"id"`
	Title    string              `json:"title"`
	Status   string              `json:"status"`
	Detail   string              `json:"detail"`
	Evidence []diagnose.Evidence `json:"evidence,omitempty"`
	Fixes    []diagnose.Fix      `json:"fixes,omitempty"`
}

type DeliveryReport struct {
	Subject string          `json:"subject"`
	Target  string          `json:"target"`
	Checks  []DeliveryCheck `json:"checks"`
	Cause   string          `json:"cause,omitempty"` // id of the first failed check: the most likely cause
	Trace   *monitor.Trace  `json:"trace,omitempty"`
}

// DiagnoseDelivery runs every check that applies to the target, in the
// order a message travels, and names the first failure as the cause.
func (nc *NATSCredential) DiagnoseDelivery(ctx context.Context, req DeliveryRequest) (*DeliveryReport, error) {
	if req.Target == "kv" {
		req.Subject, req.Stream = "$KV."+req.Bucket+"."+req.Key, "KV_"+req.Bucket
	}
	r := &DeliveryReport{Subject: req.Subject, Target: req.Target}
	add := func(c DeliveryCheck) {
		r.Checks = append(r.Checks, c)
		if c.Status == CheckFail && r.Cause == "" {
			r.Cause = c.ID
		}
	}

	add(nc.checkPublish(req.Subject))
	if nc.Monitor.Feature("trace").OK {
		// Trace only: nothing is delivered or stored.
		if tr, err := nc.Monitor.Trace(ctx, monitor.TraceRequest{Subject: req.Subject}); err == nil {
			r.Trace = tr
		}
	}
	if req.Target == "subscriber" {
		add(nc.checkListener(req.Subject, r.Trace))
		return r, nil
	}

	js, err := nc.js()
	if err != nil {
		return nil, err
	}
	info, c := streamCaptures(ctx, js, req)
	add(c)
	if info == nil {
		return r, nil
	}
	add(streamAccepts(ctx, js, info, req.Subject))
	if req.Target != "consumer" {
		return r, nil
	}
	ci, c := consumerFilter(ctx, js, info.Config.Name, req.Consumer, req.Subject)
	add(c)
	if ci != nil {
		add(nc.consumerDelivering(ci))
	}
	return r, nil
}

func (nc *NATSCredential) checkPublish(subj string) DeliveryCheck {
	c := DeliveryCheck{ID: "publish", Title: "May publish to " + subj}
	m, err := nc.Conn.Request("$SYS.REQ.USER.INFO", nil, 2*time.Second)
	var res struct {
		Data struct {
			User        string `json:"user"`
			Account     string `json:"account"`
			Permissions *struct {
				Publish *struct {
					Allow []string `json:"allow"`
					Deny  []string `json:"deny"`
				} `json:"publish"`
			} `json:"permissions"`
		} `json:"data"`
	}
	if err != nil || json.Unmarshal(m.Data, &res) != nil || res.Data.Account == "" {
		c.Status = CheckUnknown
		c.Detail = "Couldn't read this user's permissions ($SYS.REQ.USER.INFO didn't answer)."
		return c
	}
	who := fmt.Sprintf("user %q in account %s", res.Data.User, res.Data.Account)
	c.Status, c.Detail = CheckOK, "Checked for "+who+", the user HeyNATS is connected as. Other users' permissions can't be checked from here."
	if res.Data.Permissions == nil || res.Data.Permissions.Publish == nil {
		c.Evidence = []diagnose.Evidence{{Label: "Publish", Value: "no limits", Source: "$SYS.REQ.USER.INFO"}}
		return c
	}
	p := res.Data.Permissions.Publish
	match := func(list []string) bool {
		return slices.ContainsFunc(list, func(pat string) bool { return subject.Match(pat, subj) })
	}
	c.Evidence = []diagnose.Evidence{
		{Label: "Publish allow", Value: listOr(p.Allow, "everything"), Source: "$SYS.REQ.USER.INFO"},
		{Label: "Publish deny", Value: listOr(p.Deny, "nothing"), Source: "$SYS.REQ.USER.INFO"},
	}
	if (len(p.Allow) > 0 && !match(p.Allow)) || match(p.Deny) {
		c.Status = CheckFail
		c.Detail = "Permission denied: " + who + " may not publish to " + subj + ". The server drops the message and reports a permissions violation to the client."
	}
	return c
}

func (nc *NATSCredential) checkListener(subj string, tr *monitor.Trace) DeliveryCheck {
	c := DeliveryCheck{ID: "listener", Title: "Someone listens on " + subj}
	if tr != nil {
		c.Evidence = []diagnose.Evidence{{Label: "Trace", Value: tr.Summary, Source: "message trace"}}
		c.Status, c.Detail = CheckOK, fmt.Sprintf("%d subscription(s) would get it.", tr.Delivered)
		if tr.Delivered == 0 {
			c.Status, c.Detail = CheckFail, "No subscriber: a test trace reached no client. Core NATS drops messages nobody is subscribed to."
			c.Fixes = []diagnose.Fix{{Label: "Watch the subject", CLI: "nats sub '" + subj + "'"}}
		}
		return c
	}
	m, err := nc.Monitor.Subjects()
	if err != nil {
		c.Status, c.Detail = CheckUnknown, "Couldn't read subscriptions: "+err.Error()
		return c
	}
	var hits []string
	for pat, subs := range m.Listening {
		if subject.Match(pat, subj) {
			hits = append(hits, fmt.Sprintf("%s (%d)", pat, len(subs)))
		}
	}
	slices.Sort(hits)
	c.Evidence = []diagnose.Evidence{{Label: "Matching subscriptions", Value: listOr(hits, "none"), Source: "CONNZ (" + string(m.Source) + ")"}}
	c.Status, c.Detail = CheckOK, "At least one subscription matches."
	if len(hits) == 0 {
		c.Status, c.Detail = CheckFail, "No subscriber: no subscription matches. Core NATS drops messages nobody is subscribed to."
		c.Fixes = []diagnose.Fix{{Label: "Watch the subject", CLI: "nats sub '" + subj + "'"}}
	}
	return c
}

// streamCaptures finds the stream that should store the subject: the one
// named, or else whichever stream's subjects match.
func streamCaptures(ctx context.Context, js jetstream.JetStream, req DeliveryRequest) (*jetstream.StreamInfo, DeliveryCheck) {
	c := DeliveryCheck{ID: "stream", Title: "A stream captures " + req.Subject}
	name := req.Stream
	if name == "" {
		n, err := js.StreamNameBySubject(ctx, req.Subject)
		if err != nil {
			c.Status, c.Detail = CheckFail, "No stream's subjects match, so the message isn't stored anywhere."
			c.Fixes = []diagnose.Fix{{Label: "Create a stream", CLI: fmt.Sprintf("nats stream add --subjects '%s'", req.Subject)}}
			return nil, c
		}
		name = n
	}
	s, err := js.Stream(ctx, name)
	if err != nil {
		c.Status, c.Detail = CheckFail, fmt.Sprintf("Stream %s doesn't exist (%v).", name, err)
		return nil, c
	}
	info := s.CachedInfo()
	c.Evidence = []diagnose.Evidence{{Label: "Stream " + name + " subjects", Value: listOr(info.Config.Subjects, "none"), Source: "stream config"}}
	if !slices.ContainsFunc(info.Config.Subjects, func(p string) bool { return subject.Match(p, req.Subject) }) {
		c.Status, c.Detail = CheckFail, "Wrong stream subjects: stream "+name+" doesn't listen on "+req.Subject+"."
		c.Fixes = []diagnose.Fix{{Label: "Add the subject", CLI: fmt.Sprintf("nats stream edit %s --subjects '%s'", name, strings.Join(append(info.Config.Subjects, req.Subject), "','"))}}
		return nil, c
	}
	c.Status, c.Detail = CheckOK, "Stream "+name+" stores it."
	return info, c
}

func streamAccepts(ctx context.Context, js jetstream.JetStream, info *jetstream.StreamInfo, subj string) DeliveryCheck {
	cfg, st := info.Config, info.State
	c := DeliveryCheck{ID: "limits", Title: "Stream " + cfg.Name + " accepts new messages", Status: CheckOK}
	c.Evidence = []diagnose.Evidence{
		{Label: "Messages", Value: fmt.Sprintf("%d of max %s", st.Msgs, limit(cfg.MaxMsgs)), Source: "stream state"},
		{Label: "Bytes", Value: fmt.Sprintf("%d of max %s", st.Bytes, limit(cfg.MaxBytes)), Source: "stream state"},
		{Label: "Discard", Value: cfg.Discard.String(), Source: "stream config"},
	}
	full := ""
	switch {
	case cfg.Sealed:
		full = "it is sealed"
	case cfg.Discard == jetstream.DiscardNew && cfg.MaxMsgs > 0 && int64(st.Msgs) >= cfg.MaxMsgs:
		full = "it holds max_msgs and discards new"
	case cfg.Discard == jetstream.DiscardNew && cfg.MaxBytes > 0 && int64(st.Bytes) >= cfg.MaxBytes:
		full = "it holds max_bytes and discards new"
	case cfg.DiscardNewPerSubject && cfg.MaxMsgsPerSubject > 0:
		if s, err := js.Stream(ctx, cfg.Name); err == nil {
			var n uint64
			if si, err := s.Info(ctx, jetstream.WithSubjectFilter(subj)); err == nil {
				n = si.State.Subjects[subj]
			}
			c.Evidence = append(c.Evidence, diagnose.Evidence{Label: "On this subject", Value: fmt.Sprintf("%d of max %d", n, cfg.MaxMsgsPerSubject), Source: "stream state"})
			if int64(n) >= cfg.MaxMsgsPerSubject {
				full = "this subject holds max_msgs_per_subject and discards new"
			}
		}
	}
	if full != "" {
		c.Status, c.Detail = CheckFail, "Stream limit: publishes are rejected because "+full+"."
		c.Fixes = []diagnose.Fix{{Label: "Stream info", CLI: "nats stream info " + cfg.Name}}
	} else if cfg.Discard == jetstream.DiscardOld {
		c.Detail = "When full, the oldest messages are dropped to make room."
	}
	return c
}

func consumerFilter(ctx context.Context, js jetstream.JetStream, stream, name, subj string) (*jetstream.ConsumerInfo, DeliveryCheck) {
	c := DeliveryCheck{ID: "filter", Title: "Consumer " + name + " filter matches " + subj}
	cons, err := js.Consumer(ctx, stream, name)
	if err != nil {
		c.Status, c.Detail = CheckFail, fmt.Sprintf("Consumer %s on %s doesn't exist (%v).", name, stream, err)
		return nil, c
	}
	info := cons.CachedInfo()
	filters := info.Config.FilterSubjects
	if info.Config.FilterSubject != "" {
		filters = append(filters, info.Config.FilterSubject)
	}
	c.Evidence = []diagnose.Evidence{{Label: "Filter", Value: listOr(filters, "none (all subjects)"), Source: "consumer config"}}
	if len(filters) > 0 && !slices.ContainsFunc(filters, func(f string) bool { return subject.Match(f, subj) }) {
		c.Status, c.Detail = CheckFail, "Wrong filter: the consumer only takes "+strings.Join(filters, ", ")+", so it skips this message."
		c.Fixes = []diagnose.Fix{{Label: "Change the filter", CLI: fmt.Sprintf("nats consumer edit %s %s --filter '%s'", stream, name, subj)}}
		return info, c
	}
	c.Status, c.Detail = CheckOK, "The consumer takes this subject."
	return info, c
}

// consumerDelivering reuses the consumer rules from the health checks.
func (nc *NATSCredential) consumerDelivering(ci *jetstream.ConsumerInfo) DeliveryCheck {
	c := DeliveryCheck{ID: "delivering", Title: "Consumer " + ci.Name + " is delivering"}
	c.Evidence = []diagnose.Evidence{
		{Label: "Pending", Value: fmt.Sprint(ci.NumPending), Source: "JetStream"},
		{Label: "Ack pending", Value: fmt.Sprintf("%d of max %d", ci.NumAckPending, ci.Config.MaxAckPending), Source: "JetStream"},
	}
	if nc.Diagnose == nil {
		c.Status, c.Detail = CheckUnknown, "Health checks are turned off."
		return c
	}
	key := ci.Stream + "/" + ci.Name
	var found []diagnose.Finding
	for _, f := range nc.Diagnose.Check(time.Now()).Findings {
		if strings.HasPrefix(f.Resource, "consumer:") && (f.Resource == "consumer:"+key || strings.HasSuffix(f.Resource, "/"+key)) {
			found = append(found, f)
		}
	}
	if len(found) == 0 {
		c.Status, c.Detail = CheckOK, "No problem found by the consumer health checks."
		return c
	}
	f := found[0]
	c.Status, c.Detail = CheckFail, f.Title+". "+f.Detail
	c.Evidence = append(c.Evidence, f.Evidence...)
	c.Fixes = f.Fixes
	return c
}

func listOr(list []string, none string) string {
	if len(list) == 0 {
		return none
	}
	return strings.Join(list, ", ")
}

func limit(n int64) string {
	if n <= 0 {
		return "unlimited"
	}
	return fmt.Sprint(n)
}

var errBadDelivery = errors.New("give a subject, plus a stream and consumer for a consumer, or a bucket and key for kv")

// Validate checks the fields the target needs.
func (r DeliveryRequest) Validate() error {
	switch {
	case r.Target == "kv" && (r.Bucket == "" || r.Key == ""),
		r.Target != "kv" && r.Subject == "",
		r.Target == "consumer" && (r.Stream == "" || r.Consumer == ""):
		return errBadDelivery
	}
	return nil
}
