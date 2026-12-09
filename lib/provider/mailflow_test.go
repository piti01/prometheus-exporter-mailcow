package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// fakeFetcher serves canned log pages; newest entries first like mailcow.
type fakeFetcher struct {
	mu        sync.Mutex
	postfix   []map[string]interface{}
	rspamd    []map[string]interface{}
	ratelimit []map[string]interface{}
	requests  []string
	failAll   bool
}

func page(rows []map[string]interface{}, n int) []byte {
	if len(rows) == 0 {
		return []byte("{}") // mailcow answers {} for empty logs
	}
	if n < len(rows) {
		rows = rows[:n]
	}
	b, _ := json.Marshal(rows)
	return b
}

func (f *fakeFetcher) GetRaw(endpoint string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, endpoint)
	if f.failAll {
		return nil, fmt.Errorf("boom")
	}
	var n int
	idx := strings.LastIndex(endpoint, "/")
	fmt.Sscanf(endpoint[idx+1:], "%d", &n)
	switch {
	case strings.Contains(endpoint, "/postfix/"):
		return page(f.postfix, n), nil
	case strings.Contains(endpoint, "/rspamd-history/"):
		return page(f.rspamd, n), nil
	case strings.Contains(endpoint, "/ratelimited/"):
		return page(f.ratelimit, n), nil
	}
	return nil, fmt.Errorf("unexpected endpoint %s", endpoint)
}

func pf(t int64, program, msg string) map[string]interface{} {
	return map[string]interface{}{"time": fmt.Sprint(t), "priority": "info", "program": program, "message": msg}
}

func rs(t int64, user, sender string, rcpts []string, action string) map[string]interface{} {
	return map[string]interface{}{
		"unix_time": float64(t) + 0.25, "action": action, "user": user,
		"sender_smtp": sender, "rcpt_smtp": rcpts, "message-id": fmt.Sprintf("<%d.%s>", t, sender),
		"ip": "192.0.2.1", "score": 1.5, "symbols": map[string]interface{}{"X": map[string]interface{}{"score": 1}},
	}
}

// prepend adds entries at the front (newest first).
func prepend(list []map[string]interface{}, items ...map[string]interface{}) []map[string]interface{} {
	return append(items, list...)
}

func testOptions() MailFlowOptions {
	o := DefaultMailFlowOptions()
	o.PostfixLines = 100
	o.PostfixBackfillLines = 1000
	o.RspamdRows = 100
	o.RatelimitRows = 100
	return o
}

func newTestFlow(now time.Time) *MailFlow {
	mf := newMailFlowWithOptions(testOptions())
	mf.now = func() time.Time { return now }
	mf.counters = newMailFlowCounters("mail.example.org")
	mf.startOnce.Do(func() {}) // tests drive polling manually
	return mf
}

func TestParsePostfixLine(t *testing.T) {
	cases := []struct {
		program, msg string
		kind         postfixEventKind
		dir, status  string
		reason       string
	}{
		{"postfix/lmtp", "4ABC1: to=<a@example.org>, relay=dovecot[172.22.1.250]:24, delay=0.2, dsn=2.0.0, status=sent (250 2.0.0 <a@example.org> Saved)", pfDelivery, DirectionInbound, "sent", ""},
		{"postfix/smtp", "4ABC2: to=<x@remote.test>, relay=mx.remote.test[198.51.100.7]:25, delay=1.1, dsn=2.0.0, status=sent (250 OK)", pfDelivery, DirectionOutbound, "sent", ""},
		{"postfix/smtp", "4ABC3: to=<x@remote.test>, relay=none, delay=30, dsn=4.4.1, status=deferred (connect timed out)", pfDelivery, DirectionOutbound, "deferred", ""},
		{"postfix/smtp", "4ABC4: to=<y@remote.test>, relay=mx.remote.test[198.51.100.7]:25, dsn=5.1.1, status=bounced (user unknown)", pfDelivery, DirectionOutbound, "bounced", ""},
		{"postfix/pipe", "4ABC5: to=<spam@localhost>, relay=rspamd-pipe-spam, delay=0.1, dsn=2.0.0, status=sent (delivered via rspamd-pipe-spam service)", pfDelivery, DirectionOther, "sent", ""},
		{"postfix/qmgr", "4ABC6: from=<b@example.org>, status=expired, returned to sender", pfDelivery, DirectionOther, "expired", ""},
		{"postfix/smtpd", "NOQUEUE: reject: RCPT from unknown[203.0.113.9]: 550 5.1.1 <nobody@example.org>: Recipient address rejected: User unknown in virtual mailbox table", pfReject, "", "", "unknown_recipient"},
		{"postfix/smtpd", "NOQUEUE: reject: RCPT from x[203.0.113.9]: 554 5.7.1 <a@b.test>: Relay access denied", pfReject, "", "", "relay_denied"},
		{"postfix/cleanup", "4ABC7: milter-reject: END-OF-MESSAGE from x[203.0.113.9]: 5.7.1 Spam message rejected", pfReject, "", "", "milter"},
		{"postfix/smtpd", "warning: unknown[203.0.113.66]: SASL LOGIN authentication failed: UGFzc3dvcmQ6", pfSaslFailure, "", "", ""},
		{"postfix/submission/smtpd", "4ABC8: client=dyn.example.net[198.51.100.20], sasl_method=PLAIN, sasl_username=User@Example.org", pfSaslLogin, "", "", ""},
		{"postfix/smtpd", "connect from unknown[203.0.113.9]", pfNone, "", "", ""},
	}
	for _, c := range cases {
		ev := parsePostfixLine(postfixLogLine{Time: json.RawMessage(`"1733731200"`), Program: c.program, Message: c.msg})
		if ev.Kind != c.kind || ev.Direction != c.dir || ev.Status != c.status || ev.Reason != c.reason {
			t.Errorf("%q: got kind=%d dir=%q status=%q reason=%q", c.msg, ev.Kind, ev.Direction, ev.Status, ev.Reason)
		}
	}
	ev := parsePostfixLine(postfixLogLine{Time: json.RawMessage(`"1733731200"`), Program: "postfix/submission/smtpd",
		Message: "4ABC8: client=dyn.example.net[198.51.100.20], sasl_method=PLAIN, sasl_username=User@Example.org"})
	if ev.User != "user@example.org" || ev.ClientIP != "198.51.100.20" {
		t.Errorf("sasl login parse: %+v", ev)
	}
	if e := parsePostfixLine(postfixLogLine{Time: json.RawMessage(`"garbage"`), Message: "x"}); e.Kind != pfNone || e.Time != 0 {
		t.Errorf("invalid time must be ignored: %+v", e)
	}
}

func TestMailFlowPollingCountsAndDedup(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	mf := newTestFlow(now)
	f := &fakeFetcher{}

	// Backlog present before the exporter starts: 2 inbound sent, one older than the window.
	f.postfix = []map[string]interface{}{
		pf(now.Unix()-60, "postfix/lmtp", "Q1: to=<a@example.org>, relay=dovecot[1.2.3.4]:24, status=sent (ok)"),
		pf(now.Unix()-3600, "postfix/lmtp", "Q2: to=<b@example.org>, relay=dovecot[1.2.3.4]:24, status=sent (ok)"),
		pf(now.Unix()-80*3600, "postfix/lmtp", "Q0: to=<old@example.org>, relay=dovecot[1.2.3.4]:24, status=sent (ok)"),
	}
	f.rspamd = []map[string]interface{}{
		rs(now.Unix()-120, "boss@example.org", "boss@example.org", []string{"x@remote.test", "y@remote.test"}, "no action"),
		rs(now.Unix()-130, "", "spammer@bad.test", []string{"a@example.org"}, "reject"),
	}
	mf.pollOnce(f)

	s := mf.snapshot
	if got := s.deliveries[[2]string{DirectionInbound, "sent"}]; got != 2 {
		t.Fatalf("window inbound sent = %d, want 2 (old entry outside window must be ignored)", got)
	}
	if got := toFloat64(mf.counters.deliveries.WithLabelValues(DirectionInbound, "sent")); got != 0 {
		t.Fatalf("backlog must not be counted in counters, got %v", got)
	}

	// New entries arrive; the old ones are returned again (ring buffer).
	f.postfix = prepend(f.postfix,
		pf(now.Unix()-10, "postfix/smtp", "Q3: to=<x@remote.test>, relay=mx[5.6.7.8]:25, status=sent (ok)"),
		pf(now.Unix()-9, "postfix/smtp", "Q4: to=<z@remote.test>, relay=none, status=bounced (no)"),
	)
	f.rspamd = prepend(f.rspamd,
		rs(now.Unix()-5, "boss@example.org", "boss@example.org", []string{"x@remote.test"}, "add header"),
	)
	mf.pollOnce(f)
	mf.pollOnce(f) // a third poll without new data must not change anything

	if got := toFloat64(mf.counters.deliveries.WithLabelValues(DirectionOutbound, "sent")); got != 1 {
		t.Errorf("outbound sent counter = %v, want 1", got)
	}
	if got := toFloat64(mf.counters.deliveries.WithLabelValues(DirectionOutbound, "bounced")); got != 1 {
		t.Errorf("outbound bounced counter = %v, want 1", got)
	}
	if got := toFloat64(mf.counters.scans.WithLabelValues(DirectionOutbound, "add header")); got != 1 {
		t.Errorf("outbound add header counter = %v, want 1", got)
	}
	s = mf.snapshot
	if got := s.deliveries[[2]string{DirectionInbound, "sent"}] + s.deliveries[[2]string{DirectionOutbound, "sent"}]; got != 3 {
		t.Errorf("window sent total = %d, want 3", got)
	}
	if top := s.topSenders[DirectionOutbound]; len(top) != 1 || top[0].Name != "boss@example.org" || top[0].Count != 2 {
		t.Errorf("top outbound senders = %+v", top)
	}
	if top := s.topRecipients[DirectionOutbound]; len(top) != 2 || top[0].Name != "x@remote.test" || top[0].Count != 2 {
		t.Errorf("top outbound recipients = %+v", top)
	}
	if top := s.topSenders[DirectionInbound]; len(top) != 1 || top[0].Name != "spammer@bad.test" {
		t.Errorf("top inbound senders = %+v", top)
	}
}

func TestMailFlowWindowExpiry(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	mf := newTestFlow(now)
	f := &fakeFetcher{postfix: []map[string]interface{}{
		pf(now.Unix()-60, "postfix/lmtp", "Q1: to=<a@example.org>, relay=dovecot, status=sent (ok)"),
	}}
	mf.pollOnce(f)
	if mf.snapshot.deliveries[[2]string{DirectionInbound, "sent"}] != 1 {
		t.Fatal("expected one delivery")
	}
	later := now.Add(73 * time.Hour)
	mf.now = func() time.Time { return later }
	mf.pollOnce(f)
	if n := mf.snapshot.deliveries[[2]string{DirectionInbound, "sent"}]; n != 0 {
		t.Errorf("delivery must leave the window, got %d", n)
	}
	if cov := mf.snapshot.coverage[sourcePostfix]; cov != (72 * time.Hour).Seconds() {
		t.Errorf("coverage = %v, want full window", cov)
	}
	// the re-delivered (now out of horizon) line must not be counted again
	if got := toFloat64(mf.counters.deliveries.WithLabelValues(DirectionInbound, "sent")); got != 0 {
		t.Errorf("old line counted again: %v", got)
	}
}

func TestMailFlowGapDetection(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	mf := newTestFlow(now)
	f := &fakeFetcher{}
	for i := 0; i < 50; i++ {
		f.postfix = append(f.postfix, pf(now.Unix()-int64(1000+i), "postfix/smtpd", fmt.Sprintf("connect from a%d", i)))
	}
	mf.pollOnce(f)

	// Afterwards 2000 new lines arrive: more than both the normal (100) and the
	// maximum (1000) page size -> a gap must be reported.
	var burst []map[string]interface{}
	for i := 0; i < 2000; i++ {
		burst = append(burst, pf(now.Unix()-int64(i%500), "postfix/smtpd", fmt.Sprintf("connect from b%d", i)))
	}
	f.postfix = append(burst, f.postfix...)
	mf.pollOnce(f)
	if got := toFloat64(mf.counters.gaps.WithLabelValues(sourcePostfix)); got != 1 {
		t.Errorf("gap counter = %v, want 1", got)
	}
}

func TestMailFlowSaslUniqueIPsAndAddressModes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	mf := newTestFlow(now)
	mf.opts.AddressMode = AddressModeMask
	f := &fakeFetcher{}
	for i := 0; i < 4; i++ {
		f.postfix = append(f.postfix, pf(now.Unix()-int64(i), "postfix/submission/smtpd",
			fmt.Sprintf("Q%d: client=h[198.51.100.%d], sasl_method=PLAIN, sasl_username=victim@example.org", i, i)))
	}
	f.postfix = append(f.postfix, pf(now.Unix()-9, "postfix/submission/smtpd",
		"Q9: client=h[198.51.100.1], sasl_method=PLAIN, sasl_username=other@example.org"))
	mf.pollOnce(f)

	s := mf.snapshot
	if len(s.topUniqueIPs) == 0 || s.topUniqueIPs[0].Name != "v***@example.org" || s.topUniqueIPs[0].Count != 4 {
		t.Errorf("unique IPs = %+v", s.topUniqueIPs)
	}

	cols, err := mf.Provide(fakeClientForProvide())
	if err != nil {
		t.Fatalf("Provide: %v", err)
	}
	text, err := collectAndFormat(collectorsOf(cols))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "198.51.100") {
		t.Error("client IPs must never be exported")
	}
	if strings.Contains(text, "victim@example.org") {
		t.Error("mask mode must not expose full address")
	}
}

func TestApplyAddressMode(t *testing.T) {
	cases := map[AddressMode][2]string{
		AddressModeFull:   {"john@example.org", "john@example.org"},
		AddressModeMask:   {"john@example.org", "j***@example.org"},
		AddressModeDomain: {"john@example.org", "example.org"},
	}
	for mode, c := range cases {
		if got := ApplyAddressMode(c[0], mode); got != c[1] {
			t.Errorf("%s: got %q want %q", mode, got, c[1])
		}
	}
	if got := ApplyAddressMode("<>", AddressModeMask); got != "<>" {
		t.Errorf("null sender changed: %q", got)
	}
	if got := ApplyAddressMode("plainuser", AddressModeDomain); got != "<no-domain>" {
		t.Errorf("plain user in domain mode: %q", got)
	}
}

func TestSanitizeLabelInvalidUTF8DoesNotPanic(t *testing.T) {
	evil := "a\xff\xfe@b\x00ad\n.test" + strings.Repeat("x", 1000)
	clean := SanitizeLabel(evil)
	if strings.ContainsAny(clean, "\x00\n") || len([]rune(clean)) > maxLabelRunes {
		t.Fatalf("not sanitized: %q", clean)
	}
	g := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "t"}, []string{"l"})
	g.WithLabelValues(clean).Set(1) // would panic with the raw value
	g.WithLabelValues(NormalizeAddress(evil)).Set(1)
}

func TestProvideBeforeFirstPollReportsUnknown(t *testing.T) {
	mf := newMailFlowWithOptions(testOptions())
	mf.counters = newMailFlowCounters("h")
	mf.startOnce.Do(func() {})
	cols, err := mf.Provide(fakeClientForProvide())
	if err == nil {
		t.Fatal("expected an error before the first poll")
	}
	out, _ := collectAndFormat(collectorsOf(cols))
	if strings.Contains(out, "mailcow_mailflow_window_deliveries{") {
		t.Error("window metrics must be absent (unknown) before the first poll, not 0")
	}
}

func TestPollFailureIsReported(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	mf := newTestFlow(now)
	mf.pollOnce(&fakeFetcher{failAll: true})
	cols, err := mf.Provide(fakeClientForProvide())
	if err == nil {
		t.Fatal("expected error")
	}
	all, _ := collectAndFormat(collectorsOf(cols))
	if strings.Contains(all, "mailcow_mailflow_window_deliveries{") {
		t.Error("window values of a never-successful source must be absent, not 0")
	}
	out, _ := collectAndFormat(collectorsOf(cols), "mailcow_mailflow_poll_success")
	if !strings.Contains(out, `mailcow_mailflow_poll_success{host="",source="postfix"} 0`) {
		t.Errorf("poll_success not 0:\n%s", out)
	}
}

func TestDecodeLogListEmptyObject(t *testing.T) {
	rows, err := decodeLogList[postfixLogLine]([]byte("{}"))
	if err != nil || len(rows) != 0 {
		t.Fatalf("got %v %v", rows, err)
	}
	if _, err := decodeLogList[postfixLogLine]([]byte(`{"type":"error"}`)); err == nil {
		t.Fatal("non-empty object must be an error")
	}
}

func TestValidateOptions(t *testing.T) {
	o := DefaultMailFlowOptions()
	o.PollInterval = time.Second
	if _, err := o.Validate(); err == nil {
		t.Error("poll interval below 15s must be rejected")
	}
	o = DefaultMailFlowOptions()
	o.TopK = 1000
	if _, err := o.Validate(); err == nil {
		t.Error("huge top-k must be rejected")
	}
}
