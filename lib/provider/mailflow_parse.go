package provider

import (
	"encoding/json"
	"hash/fnv"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------
// Postfix log (api/v1/get/logs/postfix/<n>)
// Entries are written by syslog-ng in the postfix container:
//   {"time":"1733731200","priority":"info","program":"postfix/lmtp","message":"..."}
// ---------------------------------------------------------------------------

type postfixLogLine struct {
	Time     json.RawMessage `json:"time"`
	Priority string          `json:"priority"`
	Program  string          `json:"program"`
	Message  string          `json:"message"`
}

// Delivery directions.
const (
	DirectionInbound  = "inbound"  // delivered into a local mailbox (LMTP to dovecot)
	DirectionOutbound = "outbound" // handed to a remote MTA (postfix/smtp)
	DirectionOther    = "other"    // pipe transports (spam/ham learning), error transport, ...
)

type postfixEventKind int

const (
	pfNone postfixEventKind = iota
	pfDelivery
	pfReject
	pfSaslFailure
	pfSaslLogin
)

type postfixEvent struct {
	Kind      postfixEventKind
	Time      int64
	Key       uint64
	Direction string // pfDelivery
	Status    string // pfDelivery: sent|bounced|deferred|expired
	Reason    string // pfReject
	User      string // pfSaslLogin: normalized sasl_username
	ClientIP  string // pfSaslLogin: only used for hashing, never exported
}

var (
	reDelivery  = regexp.MustCompile(`^[0-9A-Za-z]+: to=<[^>]*>.*\bstatus=(sent|bounced|deferred|expired)\b`)
	reExpired   = regexp.MustCompile(`^[0-9A-Za-z]+: from=<[^>]*>.*\bstatus=expired\b`)
	reSaslLogin = regexp.MustCompile(`client=[^\[,]*\[([^\]]+)\].*\bsasl_username=([^,\s]+)`)
)

func parseUnixTime(raw json.RawMessage) (int64, bool) {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" {
		return 0, false
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, i > 0
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && f > 0 {
		return int64(f), true
	}
	return 0, false
}

func hashKey(parts ...string) uint64 {
	h := fnv.New64a()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return h.Sum64()
}

func directionForProgram(program string) string {
	p := strings.ToLower(program)
	switch {
	case strings.HasSuffix(p, "/lmtp"):
		return DirectionInbound
	case strings.HasSuffix(p, "/smtp"):
		return DirectionOutbound
	default:
		return DirectionOther
	}
}

// classifyReject maps a postfix reject message onto a small, fixed set of
// reasons so that the label cannot grow without bound.
func classifyReject(message string) string {
	m := strings.ToLower(message)
	switch {
	case strings.Contains(m, "milter-reject"):
		return "milter"
	case strings.Contains(m, "user unknown") || strings.Contains(m, "recipient address rejected: user unknown"):
		return "unknown_recipient"
	case strings.Contains(m, "relay access denied"):
		return "relay_denied"
	case strings.Contains(m, "blocked using"):
		return "dnsbl"
	case strings.Contains(m, "helo command rejected"):
		return "helo"
	case strings.Contains(m, "sender address rejected"):
		return "sender"
	case strings.Contains(m, "client host rejected"):
		return "client"
	case strings.Contains(m, "recipient address rejected"):
		return "recipient"
	default:
		return "other"
	}
}

func parsePostfixLine(line postfixLogLine) postfixEvent {
	t, ok := parseUnixTime(line.Time)
	if !ok {
		return postfixEvent{Kind: pfNone}
	}
	ev := postfixEvent{
		Time: t,
		Key:  hashKey(string(line.Time), line.Program, line.Message),
	}
	msg := line.Message

	if m := reDelivery.FindStringSubmatch(msg); m != nil {
		ev.Kind = pfDelivery
		ev.Status = m[1]
		ev.Direction = directionForProgram(line.Program)
		if ev.Status == "expired" {
			ev.Direction = DirectionOther
		}
		return ev
	}
	if reExpired.MatchString(msg) {
		ev.Kind = pfDelivery
		ev.Status = "expired"
		ev.Direction = DirectionOther
		return ev
	}
	if strings.Contains(msg, "NOQUEUE: reject:") || strings.Contains(msg, ": reject:") || strings.Contains(msg, "milter-reject:") {
		ev.Kind = pfReject
		ev.Reason = classifyReject(msg)
		return ev
	}
	if strings.Contains(msg, "SASL") && strings.Contains(msg, "authentication failed") {
		ev.Kind = pfSaslFailure
		return ev
	}
	if m := reSaslLogin.FindStringSubmatch(msg); m != nil {
		ev.Kind = pfSaslLogin
		ev.ClientIP = m[1]
		ev.User = NormalizeAddress(m[2])
		return ev
	}

	ev.Kind = pfNone
	return ev
}

// ---------------------------------------------------------------------------
// Rspamd history (api/v1/get/logs/rspamd-history/<n>)
// ---------------------------------------------------------------------------

// flexStrings accepts either a JSON string or a list of strings.
type flexStrings []string

func (f *flexStrings) UnmarshalJSON(b []byte) error {
	var list []string
	if err := json.Unmarshal(b, &list); err == nil {
		*f = list
		return nil
	}
	var single string
	if err := json.Unmarshal(b, &single); err == nil {
		if single != "" {
			*f = []string{single}
		}
		return nil
	}
	// Unknown shape: ignore rather than fail the whole page.
	*f = nil
	return nil
}

type rspamdHistoryRow struct {
	UnixTime   json.RawMessage `json:"unix_time"`
	Action     string          `json:"action"`
	User       string          `json:"user"`
	SenderSMTP string          `json:"sender_smtp"`
	SenderMIME string          `json:"sender_mime"`
	RcptSMTP   flexStrings     `json:"rcpt_smtp"`
	RcptMIME   flexStrings     `json:"rcpt_mime"`
	MessageID  string          `json:"message-id"`
	QueueID    string          `json:"qid"`
	IP         string          `json:"ip"`
}

// Known rspamd actions; anything else is reported as "other".
var rspamdActions = map[string]bool{
	"no action":       true,
	"greylist":        true,
	"add header":      true,
	"rewrite subject": true,
	"soft reject":     true,
	"reject":          true,
}

type scanEvent struct {
	Time       int64
	Key        uint64
	Direction  string // inbound|outbound
	Action     string
	Sender     string // outbound: authenticated user, inbound: envelope sender
	Recipients []string
}

func isAuthenticatedUser(user string) bool {
	u := strings.TrimSpace(strings.ToLower(user))
	return u != "" && u != "unknown" && u != "anonymous"
}

func parseRspamdRow(row rspamdHistoryRow) (scanEvent, bool) {
	t, ok := parseUnixTime(row.UnixTime)
	if !ok {
		return scanEvent{}, false
	}

	ev := scanEvent{Time: t}
	ev.Key = hashKey(string(row.UnixTime), row.MessageID, row.QueueID, row.SenderSMTP, strings.Join(row.RcptSMTP, ","), row.IP)

	action := strings.ToLower(strings.TrimSpace(row.Action))
	if !rspamdActions[action] {
		action = "other"
	}
	ev.Action = action

	if isAuthenticatedUser(row.User) {
		ev.Direction = DirectionOutbound
		ev.Sender = NormalizeAddress(row.User)
	} else {
		ev.Direction = DirectionInbound
		sender := row.SenderSMTP
		if strings.TrimSpace(sender) == "" {
			sender = row.SenderMIME
		}
		ev.Sender = NormalizeAddress(sender)
	}

	rcpts := row.RcptSMTP
	if len(rcpts) == 0 {
		rcpts = row.RcptMIME
	}
	seen := map[string]bool{}
	for _, r := range rcpts {
		n := NormalizeAddress(r)
		if n == "<>" || seen[n] {
			continue
		}
		seen[n] = true
		ev.Recipients = append(ev.Recipients, n)
		if len(ev.Recipients) >= 100 { // bound memory per message
			break
		}
	}

	return ev, true
}

// ---------------------------------------------------------------------------
// Ratelimit log (api/v1/get/logs/ratelimited/<n>)
//   {"time":1733731200,"rcpt":"...","from":"...","user":"...","rl_name":"...","qid":"..."}
// ---------------------------------------------------------------------------

type ratelimitRow struct {
	Time    json.RawMessage `json:"time"`
	User    string          `json:"user"`
	From    string          `json:"from"`
	RlName  string          `json:"rl_name"`
	QueueID string          `json:"qid"`
	Rcpt    string          `json:"rcpt"`
}

type ratelimitEvent struct {
	Time int64
	Key  uint64
	User string
}

func parseRatelimitRow(row ratelimitRow) (ratelimitEvent, bool) {
	t, ok := parseUnixTime(row.Time)
	if !ok {
		return ratelimitEvent{}, false
	}
	who := row.User
	if !isAuthenticatedUser(who) {
		who = row.From
	}
	return ratelimitEvent{
		Time: t,
		Key:  hashKey(string(row.Time), row.QueueID, row.User, row.From, row.Rcpt, row.RlName),
		User: NormalizeAddress(who),
	}, true
}

// decodeLogList decodes a mailcow log endpoint response. mailcow returns `{}`
// instead of `[]` when a log is empty.
func decodeLogList[T any](body []byte) ([]T, error) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return []T{}, nil
	}
	out := make([]T, 0)
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out, nil
}
