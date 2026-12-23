// Package mettr sends a Go app's side of mettr's live analytics: the
// product's own events, crawlers' visits (search engines and AI crawlers
// seldom run the browser script), 404s, panics, response times and
// subscriptions, and serves the browser script from your own domain.
//
//	client := mettr.New(mettr.Options{})
//	defer client.Close()
//	http.ListenAndServe(":8080", client.Middleware(mux))
package mettr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Version is the package's version, sent in the User-Agent.
const Version = "0.2.5"

// MaxReferrer is the longest referrer mettr takes: a longer one is left out.
const MaxReferrer = 8000

// Props are flat: up to 30, each a string, number, boolean or nil.
type Props map[string]any

// Revenue is a payment's amount, in the currency's main unit.
type Revenue struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
}

// Event is an event as mettr's ingest API takes it (POST /api/v1/events).
type Event struct {
	Type      string   `json:"type"`
	Name      string   `json:"name,omitempty"`
	URL       string   `json:"url,omitempty"`
	Referrer  string   `json:"referrer,omitempty"`
	TS        string   `json:"ts,omitempty"`
	UserID    string   `json:"user_id,omitempty"`
	IP        string   `json:"ip,omitempty"`
	UserAgent string   `json:"user_agent,omitempty"`
	Place     *Place   `json:"place,omitempty"`
	Props     Props    `json:"props,omitempty"`
	Revenue   *Revenue `json:"revenue,omitempty"`
	Automated *bool    `json:"automated,omitempty"`
	// SourceID is the source's own id, for history (Import).
	SourceID string `json:"source_id,omitempty"`
	// OwnURL keeps URL as the event's own, even empty, rather than the
	// request's.
	OwnURL bool `json:"-"`
}

// Visitor is what the current request knows of the visitor. mettr uses the
// address for the place and the visitor hash, and keeps nothing of it.
type Visitor struct {
	URL       string
	IP        string
	UserAgent string
	UserID    string
	// Staff (the site's own people) send nothing.
	Staff bool
	// Referrer is the page they came from (the Referer header): sent with
	// errors alone, so mettr tells a broken link on the site from a
	// scanner's guess, which comes with none.
	Referrer string
	// Place is where they are, when known better than by the address
	// (VisitorPlace).
	Place *Place
}

// Subscription is one of the app's own billing, as it is now.
type Subscription struct {
	ID string
	// Status: active or past_due (both pay), trialing, paused, canceled.
	Status string
	// Amount is what it bills each cycle before tax, in the main unit (19.00).
	Amount   float64
	Currency string
	// Interval: day, week, month (the default) or year; every IntervalCount.
	Interval      string
	IntervalCount int
	UserID        string
	Plan          string
	StartedAt     time.Time
	// CanceledAt is when it stopped paying.
	CanceledAt time.Time
	// ChangedAt is when it became as sent; now if zero.
	ChangedAt time.Time
}

// Track says what the middleware sends on its own; all on by default.
type Track struct {
	NoNotFound   bool
	NoExceptions bool
	NoCrawlers   bool
}

// Options are the client's settings. Empty fields come from the environment
// (METTR_SECRET_KEY, METTR_PUBLIC_KEY, METTR_ENDPOINT, METTR_ENABLED,
// METTR_PROXY_PATH), then the defaults.
type Options struct {
	SecretKey string
	PublicKey string
	Endpoint  string
	// Enabled: by default on when METTR_ENABLED says so, or else once a key is set.
	Enabled *bool
	// ProxyPath is the first-party path, "_live" by default; a pointer to ""
	// serves the script from mettr directly.
	ProxyPath *string
	// Timeout for each call to mettr, 3 s by default.
	Timeout time.Duration
	// FlushInterval is how long events wait to go together, 1 s by default;
	// a negative one sends only on Flush.
	FlushInterval time.Duration
	// ResponseTimeSample is the share of requests whose response time is
	// sent, 0.05 by default; a negative one sends none.
	ResponseTimeSample float64
	CrawlerPattern     *regexp.Regexp
	// Ignore lists paths that send nothing at all (a * matches anything),
	// ["/up"] by default.
	Ignore []string
	Track  Track
	// HTTPClient sends to mettr; by default one that never follows a redirect.
	HTTPClient *http.Client
	// OnError is told of a batch mettr refused or could not take (never its events).
	OnError func(error)
	// Random is the source of the response time sample (tests).
	Random func() float64

	// User reads the signed-in user's id from a request, after the handler
	// ran; SetUser from a handler wins.
	User func(*http.Request) string
	// Staff says whether a request is staff's: nothing of theirs is sent.
	Staff func(*http.Request) bool
	// TrustForwarded takes X-Forwarded-For's first address as the relay (an
	// app behind its own proxy).
	TrustForwarded bool
	// Route reads the matched route's pattern (chi's RoutePattern); by
	// default net/http's Request.Pattern.
	Route func(*http.Request) string
}

// Client collects events and sends them in batches, so a request never
// waits on mettr. Sending never panics into the app: a failed batch answers
// false and is told to OnError, without its events. Close sends what is left.
type Client struct {
	secretKey     string
	publicKey     string
	endpoint      string
	enabled       bool
	proxyPath     string
	timeout       time.Duration
	flushInterval time.Duration
	sample        float64
	crawlers      *regexp.Regexp
	ignore        []string
	track         Track
	http          *http.Client
	onError       func(error)
	random        func() float64
	options       Options

	mu            sync.Mutex
	events        []Event
	subscriptions []map[string]any
	timer         *time.Timer
	script        string
	scriptUntil   time.Time

	answersMu sync.Mutex
	answers   map[string]bool
}

func flag(value string) (bool, bool) {
	if value == "" {
		return false, false
	}
	return slices.Contains([]string{"1", "true", "yes", "on"}, strings.ToLower(value)), true
}

func or(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

// New makes a client.
func New(options Options) *Client {
	c := &Client{
		secretKey:     or(options.SecretKey, os.Getenv("METTR_SECRET_KEY")),
		publicKey:     or(options.PublicKey, os.Getenv("METTR_PUBLIC_KEY")),
		endpoint:      strings.TrimRight(or(options.Endpoint, or(os.Getenv("METTR_ENDPOINT"), DefaultEndpoint)), "/"),
		timeout:       time.Duration(TimeoutSeconds) * time.Second,
		flushInterval: time.Second,
		sample:        ResponseTimeSample,
		crawlers:      CrawlerPattern,
		ignore:        []string{"/up"},
		track:         options.Track,
		http:          options.HTTPClient,
		onError:       options.OnError,
		random:        options.Random,
		options:       options,
	}

	switch told, ok := flag(os.Getenv("METTR_ENABLED")); {
	case options.Enabled != nil:
		c.enabled = *options.Enabled
	case ok:
		c.enabled = told
	default:
		c.enabled = c.secretKey != "" || c.publicKey != ""
	}

	proxy, set := os.LookupEnv("METTR_PROXY_PATH")
	if !set {
		proxy = ProxyPath
	}
	if options.ProxyPath != nil {
		proxy = *options.ProxyPath
	}
	c.proxyPath = strings.Trim(proxy, "/")

	if options.Timeout > 0 {
		c.timeout = options.Timeout
	}
	if options.FlushInterval != 0 {
		c.flushInterval = options.FlushInterval
	}
	if options.ResponseTimeSample != 0 {
		c.sample = options.ResponseTimeSample
	}
	if options.CrawlerPattern != nil {
		c.crawlers = options.CrawlerPattern
	}
	if options.Ignore != nil {
		c.ignore = options.Ignore
	}
	if c.http == nil {
		c.http = &http.Client{
			// The key stays with mettr: a redirect is answered as its own status.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	if c.random == nil {
		c.random = rand.Float64
	}

	return c
}

// Enabled says whether anything is sent.
func (c *Client) Enabled() bool { return c.enabled }

// ProxyPath is the first-party path, "" when the script comes from mettr.
func (c *Client) ProxyPath() string { return c.proxyPath }

// Event sends a custom event, with the visitor of the request in ctx:
// client.Event(r.Context(), "signup", mettr.Props{"plan": "pro"}).
func (c *Client) Event(ctx context.Context, name string, props Props) {
	c.Record(Event{Type: "event", Name: name, Props: props}, VisitorFrom(ctx))
}

// Error sends an error: a 404, anything that broke.
func (c *Client) Error(ctx context.Context, name string, props Props) {
	c.Record(Event{Type: "error", Name: name, Props: props}, VisitorFrom(ctx))
}

// Revenue sends a payment: an amount in the currency's main unit, negative for a refund.
func (c *Client) Revenue(ctx context.Context, name string, amount float64, currency string, props Props) {
	c.Record(Event{Type: "revenue", Name: name, Revenue: &Revenue{amount, currency}, Props: props}, VisitorFrom(ctx))
}

// Exception sends an error or a panic's value as an error event: its type
// only, never the message (it may hold what the app's users typed). One
// that says its HTTP status is under 500 is the request's fault, and is
// not sent.
func (c *Client) Exception(ctx context.Context, failure any) {
	var status interface{ StatusCode() int }
	if err, ok := failure.(error); ok && errors.As(err, &status) && status.StatusCode() < 500 {
		return
	}
	if c.track.NoExceptions {
		return
	}
	c.Record(Event{Type: "error", Name: "exception", Props: Props{"class": className(failure)}}, VisitorFrom(ctx))
}

// className is the type of the innermost error in a chain (fmt.Errorf's
// wrappers say nothing), without its pointer star.
func className(failure any) string {
	if err, ok := failure.(error); ok {
		for {
			inner := errors.Unwrap(err)
			if inner == nil {
				break
			}
			err = inner
		}
		failure = err
	}
	return strings.TrimPrefix(fmt.Sprintf("%T", failure), "*")
}

// Crawl sends a crawler's request: the page and its status. mettr names the crawler.
func (c *Client) Crawl(status int, visitor Visitor) {
	c.Record(Event{Type: "crawl", Props: Props{"status": status}}, visitor)
}

// Record adds an event with what the request knows of the visitor. Nothing
// is added while mettr is off, for staff, or on a path mettr ignores.
func (c *Client) Record(event Event, visitor Visitor) {
	if !c.enabled || visitor.Staff || c.Ignores(visitor.URL) {
		return
	}

	if !event.OwnURL && event.URL == "" {
		event.URL = visitor.URL
	}
	if event.IP == "" && event.Place == nil {
		// The visitor's, so never beside an address the event names itself.
		event.Place = visitor.Place
	}
	event.IP = or(event.IP, visitor.IP)
	event.UserAgent = or(event.UserAgent, visitor.UserAgent)
	if event.Type == "error" {
		event.Referrer = or(event.Referrer, visitor.Referrer)
	}
	if len(event.Referrer) > MaxReferrer {
		// mettr refuses a longer one; it strips the rest of secrets.
		event.Referrer = ""
	}
	event.UserID = or(event.UserID, visitor.UserID)
	if event.Type == "crawl" {
		// A crawl is nobody's (mettr refuses one with a user).
		event.UserID = ""
	}

	c.mu.Lock()
	c.events = append(c.events, event)
	full := len(c.events) >= Batch
	c.mu.Unlock()

	c.schedule(full)
}

func moment(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// Subscription sends a subscription of the app's own billing, as it is now,
// for MRR when mettr does not read the billing itself (not Stripe, Paddle
// or Polar). Send it whenever it changes, and every one once for the history.
func (c *Client) Subscription(s Subscription) {
	if !c.enabled {
		return
	}

	item := map[string]any{
		"id": s.ID, "status": s.Status, "amount": s.Amount, "currency": s.Currency,
		"interval": or(s.Interval, "month"), "interval_count": max(s.IntervalCount, 1),
	}
	for key, value := range map[string]any{
		"user_id": s.UserID, "plan": s.Plan,
		"started_at": moment(s.StartedAt), "canceled_at": moment(s.CanceledAt), "changed_at": moment(s.ChangedAt),
	} {
		if value != nil && value != "" {
			item[key] = value
		}
	}

	c.mu.Lock()
	c.subscriptions = append(c.subscriptions, item)
	c.mu.Unlock()

	c.schedule(false)
}

// Flush sends what has been collected, now.
func (c *Client) Flush() bool {
	c.mu.Lock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	events, subscriptions := c.events, c.subscriptions
	c.events, c.subscriptions = nil, nil
	c.mu.Unlock()

	sent := len(events) == 0 || c.Send(events)
	if len(subscriptions) > 0 && !post(c, PathSubscriptions, "subscriptions", subscriptions, SubscriptionsBatch) {
		sent = false
	}
	return sent
}

// Close sends what is left: defer it where the app ends.
func (c *Client) Close() { c.Flush() }

// Send sends events now, in batches of 100, as mettr's ingest API takes them.
func (c *Client) Send(events []Event) bool {
	return post(c, PathEvents, "events", events, Batch)
}

// Import sends history (POST /api/v1/import), in batches of 1,000: each
// event with its TS and SourceID, so a second run adds nothing.
func (c *Client) Import(events []Event) bool {
	return post(c, PathImport, "events", events, ImportBatch)
}

// Annotation notes a change under the traffic chart, from a deploy script or CI.
func (c *Client) Annotation(title, link string, at time.Time) bool {
	body := map[string]any{"title": title}
	if link != "" {
		body["url"] = link
	}
	if ts := moment(at); ts != nil {
		body["ts"] = ts
	}
	return c.request(PathAnnotations, body)
}

func (c *Client) schedule(now bool) {
	if now {
		c.Flush()
		return
	}
	if c.flushInterval < 0 {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.timer == nil {
		c.timer = time.AfterFunc(c.flushInterval, func() { c.Flush() })
	}
}

func post[T any](c *Client, path, key string, items []T, size int) bool {
	if len(items) == 0 {
		return false
	}
	sent := true
	// Every batch is sent, even after one fails.
	for batch := range slices.Chunk(items, size) {
		if !c.request(path, map[string]any{key: batch}) {
			sent = false
		}
	}
	return sent
}

func (c *Client) request(path string, body any) bool {
	if c.secretKey == "" {
		return false
	}

	data, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+path, bytes.NewReader(data))
	if err != nil {
		c.fail(fmt.Errorf("mettr could not be reached on %s", path))
		return false
	}
	request.Header.Set("Authorization", "Bearer "+c.secretKey)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "mettr-go/"+Version)

	response, err := c.http.Do(request)
	if err != nil {
		c.fail(fmt.Errorf("mettr could not be reached on %s", path))
		return false
	}
	_ = response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode > 299 {
		c.fail(fmt.Errorf("mettr answered %d on %s", response.StatusCode, path))
		return false
	}
	return true
}

func (c *Client) fail(err error) {
	if c.onError != nil {
		c.onError(err)
	}
}

func pathOf(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Path == "" {
		return "/"
	}
	return parsed.Path
}

// IsCrawler says whether a user agent is a crawler's, as the middleware reads
// it. The pattern is long and the same few agents come back, so each answer
// is kept (up to crawlerAnswers, then the list starts again).
func (c *Client) IsCrawler(userAgent string) bool {
	if c.track.NoCrawlers || userAgent == "" {
		return false
	}

	c.answersMu.Lock()
	defer c.answersMu.Unlock()

	if answer, ok := c.answers[userAgent]; ok {
		return answer
	}
	if c.answers == nil || len(c.answers) >= crawlerAnswers {
		c.answers = make(map[string]bool)
	}
	answer := c.crawlers.MatchString(userAgent)
	c.answers[userAgent] = answer

	return answer
}

// Ignores says whether a URL or path is one mettr sends nothing for.
func (c *Client) Ignores(raw string) bool {
	if raw == "" {
		return false
	}
	target := pathOf(raw)
	for _, pattern := range c.ignore {
		glob := "/" + strings.TrimLeft(pattern, "/")
		// A * matches across slashes too, as Laravel's Request::is does.
		expression := "^" + strings.ReplaceAll(regexp.QuoteMeta(glob), `\*`, ".*") + "$"
		if matched, _ := regexp.MatchString(expression, target); matched {
			return true
		}
	}
	return false
}

// IsProxy says whether a URL is under the proxy path.
func (c *Client) IsProxy(raw string) bool {
	return c.proxyPath != "" && raw != "" && strings.HasPrefix(pathOf(raw), "/"+c.proxyPath+"/")
}

// Finished is what a middleware calls once the response is known: a
// crawler's request becomes a crawl, a 404 an error, and a sample of
// requests sends its response time. mettr's own proxy path sends none.
func (c *Client) Finished(status int, took time.Duration, route string, visitor Visitor) {
	if c.IsProxy(visitor.URL) {
		return
	}

	if c.IsCrawler(visitor.UserAgent) {
		// Its status says a 404 too: no error beside it.
		c.Crawl(status, visitor)
	} else if status == http.StatusNotFound && !c.track.NoNotFound {
		c.Record(Event{Type: "error", Name: "404"}, visitor)
	}

	if c.sample > 0 && c.random() < c.sample {
		c.Record(Event{Type: "event", Name: "response_time", Props: Props{
			"ms":     int(math.Round(float64(took.Microseconds()) / 1000)),
			"route":  or(route, "(none)"),
			"status": status,
		}}, visitor)
	}
}

// ScriptTag is the tag for the page's <head>: the script with the site's
// public key, through the proxy path when there is one; empty while mettr is off.
func (c *Client) ScriptTag() string {
	if !c.enabled || c.publicKey == "" {
		return ""
	}
	key := html.EscapeString(c.publicKey)
	if c.proxyPath == "" {
		return `<script defer data-key="` + key + `" src="` + html.EscapeString(c.endpoint+PathScript) + `"></script>`
	}
	proxy := html.EscapeString("/" + c.proxyPath)
	return `<script defer data-key="` + key + `" data-api="` + proxy + `/events" src="` + proxy + `/script.js"></script>`
}

// ProxyScript answers GET {proxy}/script.js: mettr's browser script from
// your own domain, fetched once an hour and kept in memory. While mettr
// cannot be reached the page gets an empty script, tried again in a minute.
func (c *Client) ProxyScript() (int, http.Header, string) {
	c.mu.Lock()
	script, until := c.script, c.scriptUntil
	c.mu.Unlock()

	if until.Before(time.Now()) {
		body, ok := c.fetchScript()
		if !ok {
			return javascript("/* mettr is unavailable */", ScriptRetrySeconds)
		}
		c.mu.Lock()
		c.script, c.scriptUntil = body, time.Now().Add(ScriptCacheSeconds*time.Second)
		c.mu.Unlock()
		script = body
	}

	return javascript(script, ScriptCacheSeconds)
}

func javascript(body string, maxAge int) (int, http.Header, string) {
	headers := http.Header{}
	headers.Set("Content-Type", "application/javascript; charset=utf-8")
	headers.Set("Cache-Control", fmt.Sprintf("public, max-age=%d", maxAge))
	return http.StatusOK, headers, body
}

func (c *Client) fetchScript() (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+PathScript, nil)
	if err != nil {
		return "", false
	}
	response, err := c.http.Do(request)
	if err != nil {
		return "", false
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode < 200 || response.StatusCode > 299 {
		return "", false
	}
	return string(body), true
}

// ProxyEvents answers POST {proxy}/events: the browser script's events,
// through your own domain. They go on with the secret key, carrying what
// only your server knows: the visitor's address and browser as they
// reached you, and the signed-in user. So only what a browser may say
// passes: the types and fields of the public key, never a time, a user, an
// address or revenue.
func (c *Client) ProxyEvents(raw []byte, visitor Visitor) (int, map[string]any) {
	if len(raw) > ProxyMaxBytes {
		return http.StatusRequestEntityTooLarge, map[string]any{"message": "The body is too large."}
	}

	var body map[string]any
	if json.Unmarshal(raw, &body) != nil || c.publicKey == "" || body["key"] != c.publicKey {
		return http.StatusForbidden, map[string]any{"message": "Not this site's key."}
	}

	items, isList := body["events"].([]any)
	if !isList {
		items = []any{body}
	}

	accepted := 0
	for _, item := range items[:min(len(items), ProxyMaxEvents)] {
		fields, ok := item.(map[string]any)
		kind, _ := fields["type"].(string)
		if !ok || !slices.Contains(ProxyTypes, kind) {
			continue
		}

		event := Event{Type: kind, OwnURL: true}
		event.Name, _ = fields["name"].(string)
		event.URL, _ = fields["url"].(string)
		event.Referrer, _ = fields["referrer"].(string)
		if props, ok := fields["props"].(map[string]any); ok {
			event.Props = props
		}
		if automated, ok := fields["automated"].(bool); ok {
			event.Automated = &automated
		}

		c.Record(event, visitor)
		accepted++
	}

	return http.StatusAccepted, map[string]any{"accepted": accepted}
}

// cleanPath is a request path as the proxy matches it.
func cleanPath(raw string) string { return path.Clean("/" + raw) }
