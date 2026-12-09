package provider

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/mailcow/prometheus-exporter/lib/mailcowApi"
	"github.com/prometheus/client_golang/prometheus"
)

// MailFlow provider.
//
// mailcow keeps its postfix log, rspamd history and ratelimit log in small
// ring buffers (by default 9999 postfix lines and 1000 rspamd history rows),
// so reading them on every scrape cannot answer questions like "how many mails
// were delivered in the last three days". This provider therefore runs a
// background poller that reads these logs periodically, de-duplicates entries
// and keeps
//
//   - monotonically increasing counters (use rate()/increase() in PromQL), and
//   - a sliding window (default 72h) from which window totals and top-K lists
//     of senders, recipients and accounts are computed.
//
// Endpoints used (all GET, a read-only API key is sufficient):
//   - api/v1/get/logs/postfix/<n>
//   - api/v1/get/logs/rspamd-history/<n>
//   - api/v1/get/logs/ratelimited/<n>
//
// Privacy: only aggregated counts are exported. Client IP addresses are never
// exported (they are only kept as 64-bit hashes in memory to count distinct
// login sources). Mail addresses appear only in the bounded top-K lists and can
// be masked or reduced to their domain with MAILCOW_EXPORTER_MAILFLOW_ADDRESS_MODE.
type MailFlow struct {
	opts MailFlowOptions

	startOnce sync.Once
	mu        sync.RWMutex

	counters *mailFlowCounters
	snapshot mailFlowSnapshot
	sources  map[string]*mailFlowSource

	// window data, guarded by mu
	deliveries []deliveryEvent
	rejects    []rejectEvent
	saslFails  []int64
	saslLogins []saslLoginEvent
	scans      []scanEvent
	ratelimits []ratelimitEvent

	now func() time.Time
}

// MailFlowOptions configures the MailFlow provider.
type MailFlowOptions struct {
	Window               time.Duration
	PollInterval         time.Duration
	TopK                 int
	AddressMode          AddressMode
	MaxEvents            int
	PostfixLines         int
	PostfixBackfillLines int
	RspamdRows           int
	RatelimitRows        int
}

// DefaultMailFlowOptions returns the defaults used when nothing is configured.
func DefaultMailFlowOptions() MailFlowOptions {
	return MailFlowOptions{
		Window:               72 * time.Hour,
		PollInterval:         60 * time.Second,
		TopK:                 5,
		AddressMode:          AddressModeFull,
		MaxEvents:            200000,
		PostfixLines:         2000,
		PostfixBackfillLines: 10000,
		RspamdRows:           1000,
		RatelimitRows:        1000,
	}
}

// Validate clamps options to safe ranges.
func (o MailFlowOptions) Validate() (MailFlowOptions, error) {
	if o.Window < time.Hour || o.Window > 31*24*time.Hour {
		return o, fmt.Errorf("mailflow window must be between 1h and 744h, got %s", o.Window)
	}
	if o.PollInterval < 15*time.Second || o.PollInterval > time.Hour {
		return o, fmt.Errorf("mailflow poll interval must be between 15s and 1h, got %s", o.PollInterval)
	}
	if o.TopK < 0 || o.TopK > 50 {
		return o, fmt.Errorf("mailflow top-k must be between 0 and 50, got %d", o.TopK)
	}
	if o.MaxEvents < 1000 || o.MaxEvents > 5000000 {
		return o, fmt.Errorf("mailflow max events must be between 1000 and 5000000, got %d", o.MaxEvents)
	}
	clamp := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	o.PostfixLines = clamp(o.PostfixLines, 100, 100000)
	o.PostfixBackfillLines = clamp(o.PostfixBackfillLines, o.PostfixLines, 100000)
	o.RspamdRows = clamp(o.RspamdRows, 50, 10000)
	o.RatelimitRows = clamp(o.RatelimitRows, 50, 10000)
	if o.AddressMode == "" {
		o.AddressMode = AddressModeFull
	}
	return o, nil
}

var (
	mailFlowOptionsMu sync.Mutex
	mailFlowOptions   = DefaultMailFlowOptions()
)

// ConfigureMailFlow sets the options for MailFlow providers created afterwards.
func ConfigureMailFlow(opts MailFlowOptions) error {
	valid, err := opts.Validate()
	if err != nil {
		return err
	}
	mailFlowOptionsMu.Lock()
	defer mailFlowOptionsMu.Unlock()
	mailFlowOptions = valid
	return nil
}

func currentMailFlowOptions() MailFlowOptions {
	mailFlowOptionsMu.Lock()
	defer mailFlowOptionsMu.Unlock()
	return mailFlowOptions
}

// NewMailFlow creates a MailFlow provider with the currently configured options.
func NewMailFlow() *MailFlow {
	return newMailFlowWithOptions(currentMailFlowOptions())
}

func newMailFlowWithOptions(opts MailFlowOptions) *MailFlow {
	return &MailFlow{
		opts: opts,
		sources: map[string]*mailFlowSource{
			sourcePostfix:   {name: sourcePostfix, seen: map[uint64]int64{}},
			sourceRspamd:    {name: sourceRspamd, seen: map[uint64]int64{}},
			sourceRatelimit: {name: sourceRatelimit, seen: map[uint64]int64{}},
		},
		now: time.Now,
	}
}

func (*MailFlow) Name() string {
	return "MailFlow"
}

const (
	sourcePostfix   = "postfix"
	sourceRspamd    = "rspamd"
	sourceRatelimit = "ratelimit"
)

type deliveryEvent struct {
	Time      int64
	Direction string
	Status    string
}

type rejectEvent struct {
	Time   int64
	Reason string
}

type saslLoginEvent struct {
	Time   int64
	User   string
	IPHash uint64
}

type mailFlowSource struct {
	name          string
	seen          map[uint64]int64
	initialized   bool
	coverageStart int64
	lastAttempt   time.Time
	lastSuccess   time.Time
	lastOK        bool
	lastErr       string
}

type countEntry struct {
	Name  string
	Count int
}

type mailFlowSnapshot struct {
	ready         bool
	deliveries    map[[2]string]int // direction, status
	scans         map[[2]string]int // direction, action
	rejects       map[string]int
	saslFailures  int
	saslLogins    int
	ratelimited   int
	topSenders    map[string][]countEntry // by direction
	topRecipients map[string][]countEntry // by direction
	topSaslUsers  []countEntry
	topUniqueIPs  []countEntry
	topRatelimit  []countEntry
	coverage      map[string]float64
}

type mailFlowCounters struct {
	deliveries   *prometheus.CounterVec
	rejects      *prometheus.CounterVec
	saslFailures prometheus.Counter
	saslLogins   prometheus.Counter
	scans        *prometheus.CounterVec
	ratelimited  prometheus.Counter
	gaps         *prometheus.CounterVec
}

func newMailFlowCounters(host string) *mailFlowCounters {
	labels := map[string]string{"host": host}
	c := &mailFlowCounters{
		deliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "mailcow_mailflow_deliveries_total",
			Help:        "Postfix delivery attempts per recipient seen since exporter start, by direction (inbound=LMTP to mailbox, outbound=remote SMTP, other) and status (sent, bounced, deferred, expired)",
			ConstLabels: labels,
		}, []string{"direction", "status"}),
		rejects: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "mailcow_mailflow_smtp_rejects_total",
			Help:        "SMTP rejects logged by postfix since exporter start, by coarse reason",
			ConstLabels: labels,
		}, []string{"reason"}),
		saslFailures: prometheus.NewCounter(prometheus.CounterOpts{
			Name:        "mailcow_mailflow_sasl_auth_failures_total",
			Help:        "Failed SMTP AUTH attempts logged by postfix since exporter start",
			ConstLabels: labels,
		}),
		saslLogins: prometheus.NewCounter(prometheus.CounterOpts{
			Name:        "mailcow_mailflow_sasl_logins_total",
			Help:        "Authenticated SMTP sessions (submissions) logged by postfix since exporter start",
			ConstLabels: labels,
		}),
		scans: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "mailcow_mailflow_scanned_total",
			Help:        "Messages scanned by rspamd since exporter start, by direction (outbound=authenticated user) and action",
			ConstLabels: labels,
		}, []string{"direction", "action"}),
		ratelimited: prometheus.NewCounter(prometheus.CounterOpts{
			Name:        "mailcow_mailflow_ratelimited_total",
			Help:        "Messages hitting a mailcow ratelimit since exporter start",
			ConstLabels: labels,
		}),
		gaps: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name:        "mailcow_mailflow_log_gaps_total",
			Help:        "Number of polls where log entries were probably lost because the mailcow ring buffer rotated faster than it was polled",
			ConstLabels: labels,
		}, []string{"source"}),
	}
	// Make all series visible from the start so increase() works immediately.
	for _, d := range []string{DirectionInbound, DirectionOutbound, DirectionOther} {
		for _, s := range []string{"sent", "bounced", "deferred", "expired"} {
			c.deliveries.WithLabelValues(d, s)
		}
	}
	for _, d := range []string{DirectionInbound, DirectionOutbound} {
		for a := range rspamdActions {
			c.scans.WithLabelValues(d, a)
		}
	}
	for _, s := range []string{sourcePostfix, sourceRspamd, sourceRatelimit} {
		c.gaps.WithLabelValues(s)
	}
	return c
}

// logFetcher is the part of the API client the poller needs (mockable in tests).
type logFetcher interface {
	GetRaw(endpoint string) ([]byte, error)
}

func (mf *MailFlow) start(host string, fetcher logFetcher) {
	mf.startOnce.Do(func() {
		mf.mu.Lock()
		mf.counters = newMailFlowCounters(host)
		mf.mu.Unlock()
		go mf.loop(fetcher)
	})
}

func (mf *MailFlow) loop(fetcher logFetcher) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[ERROR] MailFlow poller crashed: %v", r)
		}
	}()
	ticker := time.NewTicker(mf.opts.PollInterval)
	defer ticker.Stop()
	for {
		mf.pollOnce(fetcher)
		<-ticker.C
	}
}

// pollOnce polls all sources and recomputes the snapshot.
func (mf *MailFlow) pollOnce(fetcher logFetcher) {
	mf.pollPostfix(fetcher)
	mf.pollRspamd(fetcher)
	mf.pollRatelimit(fetcher)

	mf.mu.Lock()
	mf.pruneLocked()
	mf.snapshot = mf.computeSnapshotLocked()
	mf.mu.Unlock()
}

func (mf *MailFlow) recordResult(src *mailFlowSource, err error) {
	src.lastAttempt = mf.now()
	if err != nil {
		src.lastOK = false
		src.lastErr = err.Error()
		log.Printf("[WARNING] MailFlow: polling %s failed: %s", src.name, err.Error())
		return
	}
	src.lastOK = true
	src.lastErr = ""
	src.lastSuccess = src.lastAttempt
}

func (mf *MailFlow) horizon() int64 {
	return mf.now().Add(-mf.opts.Window - time.Hour).Unix()
}

// fetchPage fetches up to n entries and returns them with "is it a full page".
func fetchPage[T any](fetcher logFetcher, endpoint string, n int) ([]T, bool, error) {
	body, err := fetcher.GetRaw(fmt.Sprintf("%s/%d", endpoint, n))
	if err != nil {
		return nil, false, err
	}
	rows, err := decodeLogList[T](body)
	if err != nil {
		return nil, false, fmt.Errorf("could not decode %s: %w", endpoint, err)
	}
	return rows, len(rows) >= n, nil
}

// pollSource implements fetching, gap detection and de-duplication common to
// all sources. keyOf/timeOf extract identity and timestamp, handle consumes a
// new, not yet seen entry.
func pollSource[T any](
	mf *MailFlow,
	src *mailFlowSource,
	fetcher logFetcher,
	endpoint string,
	normalSize, maxSize int,
	parse func(T) (key uint64, t int64, ok bool),
	handle func(row T, t int64, countIt bool),
) {
	size := normalSize
	if !src.initialized {
		size = maxSize
	}

	rows, full, err := fetchPage[T](fetcher, endpoint, size)
	if err != nil {
		mf.mu.Lock()
		mf.recordResult(src, err)
		mf.mu.Unlock()
		return
	}

	mf.mu.Lock()
	defer mf.mu.Unlock()

	// Gap detection: a full page without a single known entry means the ring
	// buffer advanced further than we read. Retry once with the maximum size.
	if src.initialized && full && !anySeen(src, rows, parse) && size < maxSize {
		mf.mu.Unlock()
		bigger, fullBig, errBig := fetchPage[T](fetcher, endpoint, maxSize)
		mf.mu.Lock()
		if errBig == nil {
			rows, full = bigger, fullBig
		}
	}
	if src.initialized && full && !anySeen(src, rows, parse) && mf.counters != nil {
		mf.counters.gaps.WithLabelValues(src.name).Inc()
	}

	horizon := mf.horizon()
	first := !src.initialized
	oldest := int64(0)
	for _, row := range rows {
		key, t, ok := parse(row)
		if !ok || t < horizon {
			continue
		}
		if oldest == 0 || t < oldest {
			oldest = t
		}
		if _, dup := src.seen[key]; dup {
			continue
		}
		src.seen[key] = t
		// Entries present before the first poll only fill the window; counting
		// them would double count after an exporter restart.
		handle(row, t, !first)
	}

	if first {
		src.initialized = true
		if oldest == 0 {
			src.coverageStart = mf.now().Unix()
		} else {
			src.coverageStart = oldest
		}
	}
	mf.recordResult(src, nil)
}

func anySeen[T any](src *mailFlowSource, rows []T, parse func(T) (uint64, int64, bool)) bool {
	for _, row := range rows {
		if key, _, ok := parse(row); ok {
			if _, dup := src.seen[key]; dup {
				return true
			}
		}
	}
	return false
}

func (mf *MailFlow) pollPostfix(fetcher logFetcher) {
	parsed := map[uint64]postfixEvent{}
	pollSource[postfixLogLine](mf, mf.sources[sourcePostfix], fetcher,
		"api/v1/get/logs/postfix", mf.opts.PostfixLines, mf.opts.PostfixBackfillLines,
		func(line postfixLogLine) (uint64, int64, bool) {
			ev := parsePostfixLine(line)
			if ev.Time == 0 {
				return 0, 0, false
			}
			parsed[ev.Key] = ev
			return ev.Key, ev.Time, true
		},
		func(line postfixLogLine, t int64, countIt bool) {
			ev := parsed[hashKey(string(line.Time), line.Program, line.Message)]
			mf.addPostfixEventLocked(ev, countIt)
		},
	)
}

func (mf *MailFlow) addPostfixEventLocked(ev postfixEvent, countIt bool) {
	c := mf.counters
	switch ev.Kind {
	case pfDelivery:
		mf.deliveries = append(mf.deliveries, deliveryEvent{ev.Time, ev.Direction, ev.Status})
		if countIt && c != nil {
			c.deliveries.WithLabelValues(ev.Direction, ev.Status).Inc()
		}
	case pfReject:
		mf.rejects = append(mf.rejects, rejectEvent{ev.Time, ev.Reason})
		if countIt && c != nil {
			c.rejects.WithLabelValues(ev.Reason).Inc()
		}
	case pfSaslFailure:
		mf.saslFails = append(mf.saslFails, ev.Time)
		if countIt && c != nil {
			c.saslFailures.Inc()
		}
	case pfSaslLogin:
		mf.saslLogins = append(mf.saslLogins, saslLoginEvent{ev.Time, ev.User, hashKey(ev.ClientIP)})
		if countIt && c != nil {
			c.saslLogins.Inc()
		}
	}
}

func (mf *MailFlow) pollRspamd(fetcher logFetcher) {
	parsed := map[uint64]scanEvent{}
	pollSource[rspamdHistoryRow](mf, mf.sources[sourceRspamd], fetcher,
		"api/v1/get/logs/rspamd-history", mf.opts.RspamdRows, mf.opts.RspamdRows,
		func(row rspamdHistoryRow) (uint64, int64, bool) {
			ev, ok := parseRspamdRow(row)
			if !ok {
				return 0, 0, false
			}
			parsed[ev.Key] = ev
			return ev.Key, ev.Time, true
		},
		func(row rspamdHistoryRow, t int64, countIt bool) {
			ev, _ := parseRspamdRow(row)
			mf.scans = append(mf.scans, ev)
			if countIt && mf.counters != nil {
				mf.counters.scans.WithLabelValues(ev.Direction, ev.Action).Inc()
			}
		},
	)
}

func (mf *MailFlow) pollRatelimit(fetcher logFetcher) {
	pollSource[ratelimitRow](mf, mf.sources[sourceRatelimit], fetcher,
		"api/v1/get/logs/ratelimited", mf.opts.RatelimitRows, mf.opts.RatelimitRows,
		func(row ratelimitRow) (uint64, int64, bool) {
			ev, ok := parseRatelimitRow(row)
			return ev.Key, ev.Time, ok
		},
		func(row ratelimitRow, t int64, countIt bool) {
			ev, _ := parseRatelimitRow(row)
			mf.ratelimits = append(mf.ratelimits, ev)
			if countIt && mf.counters != nil {
				mf.counters.ratelimited.Inc()
			}
		},
	)
}

// pruneLocked drops data outside the window and enforces memory bounds.
func (mf *MailFlow) pruneLocked() {
	cutoff := mf.now().Add(-mf.opts.Window).Unix()
	horizon := mf.horizon()
	max := mf.opts.MaxEvents

	mf.deliveries = pruneSlice(mf.deliveries, cutoff, max, func(e deliveryEvent) int64 { return e.Time })
	mf.rejects = pruneSlice(mf.rejects, cutoff, max, func(e rejectEvent) int64 { return e.Time })
	mf.saslFails = pruneSlice(mf.saslFails, cutoff, max, func(t int64) int64 { return t })
	mf.saslLogins = pruneSlice(mf.saslLogins, cutoff, max, func(e saslLoginEvent) int64 { return e.Time })
	mf.scans = pruneSlice(mf.scans, cutoff, max, func(e scanEvent) int64 { return e.Time })
	mf.ratelimits = pruneSlice(mf.ratelimits, cutoff, max, func(e ratelimitEvent) int64 { return e.Time })

	seenCap := max * 5
	for _, src := range mf.sources {
		for k, t := range src.seen {
			if t < horizon {
				delete(src.seen, k)
			}
		}
		// Hard memory bound for the de-duplication set.
		for step := int64(3600); len(src.seen) > seenCap; step += 3600 {
			limit := horizon + step
			for k, t := range src.seen {
				if t < limit {
					delete(src.seen, k)
				}
			}
		}
	}
}

// pruneSlice removes entries older than cutoff and keeps at most max of the
// newest entries.
func pruneSlice[T any](items []T, cutoff int64, max int, timeOf func(T) int64) []T {
	kept := items[:0]
	for _, it := range items {
		if timeOf(it) >= cutoff {
			kept = append(kept, it)
		}
	}
	if len(kept) > max {
		sort.Slice(kept, func(i, j int) bool { return timeOf(kept[i]) > timeOf(kept[j]) })
		kept = kept[:max]
	}
	// release memory of dropped tail
	out := make([]T, len(kept))
	copy(out, kept)
	return out
}

func topK(counts map[string]int, k int) []countEntry {
	if k <= 0 {
		return nil
	}
	list := make([]countEntry, 0, len(counts))
	for name, c := range counts {
		list = append(list, countEntry{name, c})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Count != list[j].Count {
			return list[i].Count > list[j].Count
		}
		return list[i].Name < list[j].Name
	})
	if len(list) > k {
		list = list[:k]
	}
	return list
}

func (mf *MailFlow) computeSnapshotLocked() mailFlowSnapshot {
	mode := mf.opts.AddressMode
	k := mf.opts.TopK
	s := mailFlowSnapshot{
		ready:         true,
		deliveries:    map[[2]string]int{},
		scans:         map[[2]string]int{},
		rejects:       map[string]int{},
		topSenders:    map[string][]countEntry{},
		topRecipients: map[string][]countEntry{},
		coverage:      map[string]float64{},
	}

	for _, e := range mf.deliveries {
		s.deliveries[[2]string{e.Direction, e.Status}]++
	}
	for _, e := range mf.rejects {
		s.rejects[e.Reason]++
	}
	s.saslFailures = len(mf.saslFails)
	s.saslLogins = len(mf.saslLogins)
	s.ratelimited = len(mf.ratelimits)

	senders := map[string]map[string]int{DirectionInbound: {}, DirectionOutbound: {}}
	recipients := map[string]map[string]int{DirectionInbound: {}, DirectionOutbound: {}}
	for _, e := range mf.scans {
		s.scans[[2]string{e.Direction, e.Action}]++
		senders[e.Direction][ApplyAddressMode(e.Sender, mode)]++
		for _, r := range e.Recipients {
			recipients[e.Direction][ApplyAddressMode(r, mode)]++
		}
	}
	for dir := range senders {
		s.topSenders[dir] = topK(senders[dir], k)
		s.topRecipients[dir] = topK(recipients[dir], k)
	}

	saslUsers := map[string]int{}
	ips := map[string]map[uint64]struct{}{}
	for _, e := range mf.saslLogins {
		u := ApplyAddressMode(e.User, mode)
		saslUsers[u]++
		if ips[u] == nil {
			ips[u] = map[uint64]struct{}{}
		}
		ips[u][e.IPHash] = struct{}{}
	}
	uniqueIPs := map[string]int{}
	for u, set := range ips {
		uniqueIPs[u] = len(set)
	}
	s.topSaslUsers = topK(saslUsers, k)
	s.topUniqueIPs = topK(uniqueIPs, k)

	rl := map[string]int{}
	for _, e := range mf.ratelimits {
		rl[ApplyAddressMode(e.User, mode)]++
	}
	s.topRatelimit = topK(rl, k)

	now := mf.now().Unix()
	windowStart := now - int64(mf.opts.Window.Seconds())
	for name, src := range mf.sources {
		if !src.initialized {
			continue
		}
		start := src.coverageStart
		if start < windowStart {
			start = windowStart
		}
		cov := float64(now - start)
		if cov < 0 {
			cov = 0
		}
		s.coverage[name] = cov
	}

	return s
}

// Provide implements Provider.
func (mf *MailFlow) Provide(api mailcowApi.MailcowApiClient) ([]prometheus.Collector, error) {
	// The poller gets its own client: the scrape client's statistics maps are
	// not safe for concurrent use.
	mf.start(api.Host, mailcowApi.NewMailcowApiClient(api.Scheme, api.Host, api.ApiKey))

	labels := map[string]string{"host": api.Host}
	gauge := func(name, help string, varLabels ...string) *prometheus.GaugeVec {
		return prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help, ConstLabels: labels}, varLabels)
	}

	pollSuccess := gauge("mailcow_mailflow_poll_success", "1 if the last poll of the log source succeeded, 0 otherwise", "source")
	lastPoll := gauge("mailcow_mailflow_last_poll_success_timestamp_seconds", "Unix time of the last successful poll of the log source", "source")
	coverage := gauge("mailcow_mailflow_coverage_seconds", "How many seconds of the window are actually covered by collected data (equals the window once the exporter ran long enough)", "source")
	windowSeconds := gauge("mailcow_mailflow_window_seconds", "Length of the sliding window used for mailcow_mailflow_window_* and mailcow_mailflow_top_* metrics")
	wDeliveries := gauge("mailcow_mailflow_window_deliveries", "Postfix delivery attempts per recipient within the window", "direction", "status")
	wScans := gauge("mailcow_mailflow_window_scanned", "Messages scanned by rspamd within the window", "direction", "action")
	wRejects := gauge("mailcow_mailflow_window_smtp_rejects", "SMTP rejects within the window", "reason")
	wSaslFail := gauge("mailcow_mailflow_window_sasl_auth_failures", "Failed SMTP AUTH attempts within the window")
	wSaslLogin := gauge("mailcow_mailflow_window_sasl_logins", "Authenticated SMTP sessions within the window")
	wRatelimit := gauge("mailcow_mailflow_window_ratelimited", "Messages hitting a ratelimit within the window")
	topSenders := gauge("mailcow_mailflow_top_senders", "Top senders within the window (outbound: authenticated account, inbound: envelope sender)", "direction", "sender")
	topRecipients := gauge("mailcow_mailflow_top_recipients", "Top recipients within the window", "direction", "recipient")
	topSasl := gauge("mailcow_mailflow_top_sasl_users", "Accounts with the most authenticated SMTP sessions within the window", "user")
	topIPs := gauge("mailcow_mailflow_top_sasl_users_unique_ips", "Accounts with the most distinct client IPs for SMTP AUTH within the window (IPs are not exported)", "user")
	topRL := gauge("mailcow_mailflow_top_ratelimited", "Accounts or senders hitting a ratelimit most often within the window", "user")

	collectors := []prometheus.Collector{pollSuccess, lastPoll, coverage, windowSeconds, wDeliveries, wScans, wRejects,
		wSaslFail, wSaslLogin, wRatelimit, topSenders, topRecipients, topSasl, topIPs, topRL}

	mf.mu.RLock()
	defer mf.mu.RUnlock()

	if mf.counters != nil {
		c := mf.counters
		collectors = append(collectors, c.deliveries, c.rejects, c.saslFailures, c.saslLogins, c.scans, c.ratelimited, c.gaps)
	}

	var errs []error
	for name, src := range mf.sources {
		if src.lastAttempt.IsZero() {
			continue
		}
		if src.lastOK {
			pollSuccess.WithLabelValues(name).Set(1)
		} else {
			pollSuccess.WithLabelValues(name).Set(0)
			errs = append(errs, fmt.Errorf("%s: %s", name, src.lastErr))
		}
		if !src.lastSuccess.IsZero() {
			lastPoll.WithLabelValues(name).Set(float64(src.lastSuccess.Unix()))
		}
	}

	s := mf.snapshot
	if !s.ready {
		// Nothing collected yet: expose no window values instead of zeros, so
		// dashboards can show "unknown" rather than a misleading 0.
		errs = append(errs, errors.New("mailflow: no data collected yet"))
		return collectors, errors.Join(errs...)
	}

	windowSeconds.WithLabelValues().Set(mf.opts.Window.Seconds())
	for name, cov := range s.coverage {
		coverage.WithLabelValues(name).Set(cov)
	}

	// Only expose window values of sources that delivered data at least once;
	// otherwise the series stay absent and dashboards show "unknown" instead of 0.
	if mf.sources[sourcePostfix].initialized {
		for _, d := range []string{DirectionInbound, DirectionOutbound, DirectionOther} {
			for _, st := range []string{"sent", "bounced", "deferred", "expired"} {
				wDeliveries.WithLabelValues(d, st).Set(float64(s.deliveries[[2]string{d, st}]))
			}
		}
		for _, reason := range []string{"milter", "unknown_recipient", "relay_denied", "dnsbl", "helo", "sender", "client", "recipient", "other"} {
			wRejects.WithLabelValues(reason).Set(float64(s.rejects[reason]))
		}
		wSaslFail.WithLabelValues().Set(float64(s.saslFailures))
		wSaslLogin.WithLabelValues().Set(float64(s.saslLogins))
		for _, e := range s.topSaslUsers {
			topSasl.WithLabelValues(e.Name).Set(float64(e.Count))
		}
		for _, e := range s.topUniqueIPs {
			topIPs.WithLabelValues(e.Name).Set(float64(e.Count))
		}
	}

	if mf.sources[sourceRspamd].initialized {
		for _, d := range []string{DirectionInbound, DirectionOutbound} {
			for a := range rspamdActions {
				wScans.WithLabelValues(d, a).Set(float64(s.scans[[2]string{d, a}]))
			}
			if n := s.scans[[2]string{d, "other"}]; n > 0 {
				wScans.WithLabelValues(d, "other").Set(float64(n))
			}
		}
		for dir, list := range s.topSenders {
			for _, e := range list {
				topSenders.WithLabelValues(dir, e.Name).Set(float64(e.Count))
			}
		}
		for dir, list := range s.topRecipients {
			for _, e := range list {
				topRecipients.WithLabelValues(dir, e.Name).Set(float64(e.Count))
			}
		}
	}

	if mf.sources[sourceRatelimit].initialized {
		wRatelimit.WithLabelValues().Set(float64(s.ratelimited))
		for _, e := range s.topRatelimit {
			topRL.WithLabelValues(e.Name).Set(float64(e.Count))
		}
	}

	return collectors, errors.Join(errs...)
}
