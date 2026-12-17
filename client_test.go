package mettr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTheSharedContract(t *testing.T) {
	raw, err := os.ReadFile("sdk-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared map[string]any
	_ = json.Unmarshal(raw, &shared)

	equal(t, shared["endpoint"], DefaultEndpoint)
	equal(t, shared["paths"], map[string]string{"events": PathEvents, "import": PathImport, "subscriptions": PathSubscriptions, "annotations": PathAnnotations, "script": PathScript})
	equal(t, shared["limits"], map[string]int{"batch": Batch, "import_batch": ImportBatch, "subscriptions_batch": SubscriptionsBatch, "props": MaxProps, "prop_length": MaxPropLength})
	equal(t, shared["subscription"], map[string][]string{"statuses": SubscriptionStatuses, "intervals": SubscriptionIntervals})
	equal(t, shared["proxy"], map[string]any{
		"path": ProxyPath, "max_bytes": ProxyMaxBytes, "max_events": ProxyMaxEvents, "types": ProxyTypes, "fields": ProxyFields,
		"script_cache_seconds": ScriptCacheSeconds, "script_retry_seconds": ScriptRetrySeconds,
	})
	equal(t, shared["timeout_seconds"], TimeoutSeconds)
	equal(t, shared["response_time_sample"], ResponseTimeSample)
	equal(t, "(?i)"+shared["crawler_pattern"].(string), CrawlerPattern.String())
	equal(t, shared["cloudflare"], Cloudflare)

	mcp := shared["mcp"].(map[string]any)
	delete(mcp, "about")
	equal(t, mcp, map[string]any{
		"methods": McpMethods, "props": McpProps, "outcomes": McpOutcomes, "error_length": McpErrorLength,
		"meta":           map[string]string{"client_info": McpMetaClientInfo, "protocol_version": McpMetaProtocolVersion},
		"session_header": McpSessionHeader,
	})
}

func TestVisitorIP(t *testing.T) {
	for _, c := range []struct{ relay, connecting, want string }{
		{"104.16.0.1", "198.51.100.9", "198.51.100.9"},
		{"2a06:98c0::1", " 2001:db8::9 ", "2001:db8::9"},
		{"203.0.113.7", "198.51.100.9", "203.0.113.7"},
		{"104.16.0.1", "", "104.16.0.1"},
		{"104.16.0.1", "evil", "104.16.0.1"},
		{"", "198.51.100.9", ""},
		{"not-an-address", "", "not-an-address"},
		{"::ffff:127.0.0.1", "", "127.0.0.1"},
		{"::ffff:104.16.0.1", "::ffff:198.51.100.9", "198.51.100.9"},
		{"fe80::1%en0", "", "fe80::1"},
	} {
		if got := VisitorIP(c.relay, c.connecting); got != c.want {
			t.Errorf("VisitorIP(%q, %q) = %q, want %q", c.relay, c.connecting, got, c.want)
		}
	}

	equal(t, "198.51.100.9", ForwardedFor("198.51.100.9, 10.0.0.1"))
	equal(t, "", ForwardedFor("unknown"))
	equal(t, "203.0.113.7", hostOf("203.0.113.7:51234"))
	equal(t, "::1", hostOf("[::1]:80"))
	equal(t, "pipe", hostOf("pipe"))
}

func TestSettings(t *testing.T) {
	env(t)
	t.Setenv("METTR_SECRET_KEY", "sk_env")
	t.Setenv("METTR_PUBLIC_KEY", "pk_env")
	t.Setenv("METTR_ENDPOINT", "https://mettr.example/")
	t.Setenv("METTR_PROXY_PATH", "/stats/")
	c := New(Options{})

	equal(t, []any{"sk_env", "pk_env", "https://mettr.example", "stats", true}, []any{c.secretKey, c.publicKey, c.endpoint, c.ProxyPath(), c.Enabled()})
	equal(t, 3*time.Second, c.timeout)
}

func TestOptionsAndClose(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{Timeout: time.Second, CrawlerPattern: CrawlerPattern})
	equal(t, time.Second, c.timeout)

	c.Event(nil, "left", nil)
	c.Close()
	equal(t, 1, len(f.events()))
}

func TestEnabledOnceAKeyIsSetUnlessTold(t *testing.T) {
	env(t)
	off, empty := false, ""

	equal(t, false, New(Options{}).Enabled())
	equal(t, true, New(Options{PublicKey: "pk"}).Enabled())
	equal(t, "_live", New(Options{}).ProxyPath())
	equal(t, "", New(Options{ProxyPath: &empty}).ProxyPath())

	t.Setenv("METTR_ENABLED", "off")
	equal(t, false, New(Options{SecretKey: "sk"}).Enabled())
	t.Setenv("METTR_ENABLED", "true")
	equal(t, true, New(Options{}).Enabled())
	equal(t, false, New(Options{Enabled: &off}).Enabled())
}

func TestEventsCarryTheVisitor(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	visitor := Visitor{URL: "https://example.com/pricing", IP: "203.0.113.7", UserAgent: "Mozilla/5.0", UserID: "42"}

	c.Record(Event{Type: "event", Name: "signup", Props: Props{"plan": "pro"}}, visitor)
	c.Event(context.Background(), "export", nil)
	c.Error(nil, "PaymentFailed", Props{})
	c.Revenue(context.Background(), "order", 49.5, "EUR", Props{"items": 2})
	c.Record(Event{Type: "presence", OwnURL: true}, visitor)
	c.Record(Event{Type: "event", Name: "b", UserID: "7", IP: "198.51.100.1", UserAgent: "X"}, visitor)
	c.Crawl(200, Visitor{URL: "https://example.com/", UserAgent: "GPTBot", UserID: "42"})
	equal(t, true, c.Flush())

	equal(t, []map[string]any{
		{"type": "event", "name": "signup", "url": "https://example.com/pricing", "user_id": "42", "ip": "203.0.113.7", "user_agent": "Mozilla/5.0", "props": map[string]any{"plan": "pro"}},
		{"type": "event", "name": "export"},
		{"type": "error", "name": "PaymentFailed"},
		{"type": "revenue", "name": "order", "props": map[string]any{"items": 2}, "revenue": map[string]any{"amount": 49.5, "currency": "EUR"}},
		{"type": "presence", "user_id": "42", "ip": "203.0.113.7", "user_agent": "Mozilla/5.0"},
		{"type": "event", "name": "b", "url": "https://example.com/pricing", "user_id": "7", "ip": "198.51.100.1", "user_agent": "X"},
		{"type": "crawl", "url": "https://example.com/", "user_agent": "GPTBot", "props": map[string]any{"status": 200}},
	}, f.events())
	equal(t, "Bearer sk_test", f.headers[0].Get("Authorization"))
	equal(t, "mettr-go/"+Version, f.headers[0].Get("User-Agent"))
}

func TestNothingWhileOffForStaffOrOnAnIgnoredPath(t *testing.T) {
	f := newFake(t)
	off := false
	quiet := f.client(Options{Enabled: &off})
	quiet.Event(nil, "a", nil)
	quiet.Subscription(Subscription{ID: "s"})
	quiet.Flush()
	equal(t, 0, f.count())

	c := f.client(Options{Ignore: []string{"up", "/health/*"}})
	c.Record(Event{Type: "event", Name: "staff"}, Visitor{Staff: true})
	c.Record(Event{Type: "event", Name: "up"}, Visitor{URL: "https://example.com/up?x=1"})
	c.Record(Event{Type: "event", Name: "health"}, Visitor{URL: "/health/db/primary"})
	c.Record(Event{Type: "event", Name: "kept"}, Visitor{URL: "/upgrade"})
	c.Record(Event{Type: "event", Name: "root"}, Visitor{URL: "https://example.com"})
	c.Record(Event{Type: "event", Name: "odd"}, Visitor{URL: "%zz"})
	c.Flush()

	var names []string
	for _, event := range f.events() {
		names = append(names, event["name"].(string))
	}
	equal(t, []string{"kept", "root", "odd"}, names)
}

type notFound struct{}

func (notFound) Error() string   { return "gone" }
func (notFound) StatusCode() int { return 404 }

type paymentFailed struct{}

func (*paymentFailed) Error() string { return "card 4242" }

func TestAnExceptionGoesByItsTypeNeverAClients(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})

	c.Exception(nil, fmt.Errorf("charging: %w", &paymentFailed{}))
	c.Exception(nil, notFound{})
	c.Exception(nil, "a string panic")
	c.Exception(nil, errors.New("plain"))
	c.Flush()

	var classes []any
	for _, event := range f.events() {
		classes = append(classes, event["props"].(map[string]any)["class"])
	}
	equal(t, []string{"mettr.paymentFailed", "string", "errors.errorString"}, classes)

	silent := f.client(Options{Track: Track{NoExceptions: true}})
	silent.Exception(nil, errors.New("x"))
	equal(t, true, silent.Flush())
}

func TestSending(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})

	events := make([]Event, 250)
	for i := range events {
		events[i] = Event{Type: "event", Name: "e"}
	}
	equal(t, true, c.Send(events))
	equal(t, 3, f.count())

	for range 100 {
		c.Event(nil, "e", nil)
	}
	equal(t, 4, f.count())
}

func TestWaitsTheFlushIntervalInTheBackground(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{FlushInterval: 20 * time.Millisecond})
	c.Event(nil, "a", nil)
	c.Event(nil, "b", nil)
	equal(t, 0, f.count())

	deadline := time.Now().Add(2 * time.Second)
	for f.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	equal(t, 2, len(f.events()))
}

func TestFailuresAnswerFalseAndTellOnErrorWithoutTheEvents(t *testing.T) {
	f := newFake(t)
	var told []string
	onError := func(err error) { told = append(told, err.Error()) }

	f.status = 422
	equal(t, false, f.client(Options{OnError: onError}).Send([]Event{{Type: "event", Name: "secret-thing"}}))

	equal(t, false, f.client(Options{Endpoint: "http://127.0.0.1:1", OnError: onError}).Send([]Event{{Type: "event"}}))
	equal(t, false, f.client(Options{Endpoint: "http://[::1", OnError: onError}).Send([]Event{{Type: "event"}}))
	equal(t, false, f.client(Options{}).Send([]Event{{Type: "event"}}))

	f.status = http.StatusMovedPermanently
	equal(t, false, f.client(Options{}).Send([]Event{{Type: "event"}}))

	equal(t, []string{
		"mettr answered 422 on /api/v1/events",
		"mettr could not be reached on /api/v1/events",
		"mettr could not be reached on /api/v1/events",
	}, told)

	off := New(Options{SecretKey: "", Endpoint: f.server.URL})
	off.secretKey = ""
	equal(t, false, off.Send([]Event{{Type: "event"}}))
	equal(t, false, f.client(Options{}).Send(nil))
	equal(t, true, f.client(Options{}).Flush())
}

func TestSubscriptionsHistoryAndAnnotations(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})

	c.Subscription(Subscription{
		ID: "sub_1", Status: "active", Amount: 19, Currency: "USD", UserID: "42", Plan: "Pro",
		StartedAt:  time.Date(2026, 1, 2, 5, 4, 5, 0, time.FixedZone("Kyiv", 2*3600)),
		CanceledAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), ChangedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	})
	c.Subscription(Subscription{ID: "sub_2", Status: "trialing", Amount: 190, Currency: "USD", Interval: "year", IntervalCount: 2})
	f.status = 500
	equal(t, false, c.Flush())
	f.status = 202

	equal(t, map[string]any{"subscriptions": []map[string]any{
		{"amount": 19, "canceled_at": "2026-12-01T00:00:00Z", "changed_at": "2026-12-01T00:00:00Z", "currency": "USD", "id": "sub_1", "interval": "month",
			"interval_count": 1, "plan": "Pro", "started_at": "2026-01-02T03:04:05Z", "status": "active", "user_id": "42"},
		{"amount": 190, "currency": "USD", "id": "sub_2", "interval": "year", "interval_count": 2, "status": "trialing"},
	}}, f.sent[0].body)

	rows := make([]Event, 1500)
	for i := range rows {
		rows[i] = Event{Type: "pageview", URL: "https://example.com/", TS: "2025-01-01T00:00:00Z", SourceID: fmt.Sprint(i)}
	}
	equal(t, true, c.Import(rows))
	equal(t, true, c.Annotation("Deployed v2", "https://example.com/v2", time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)))
	equal(t, true, c.Annotation("Hotfix", "", time.Time{}))

	equal(t, PathImport, f.sent[1].path)
	equal(t, 1000, len(f.sent[1].body["events"].([]any)))
	equal(t, 500, len(f.sent[2].body["events"].([]any)))
	equal(t, map[string]any{"title": "Deployed v2", "ts": "2026-12-03T10:00:00Z", "url": "https://example.com/v2"}, f.sent[3].body)
	equal(t, map[string]any{"title": "Hotfix"}, f.sent[4].body)
}

func TestAFinishedRequest(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{Random: func() float64 { return 0.01 }})

	c.Finished(404, 3*time.Millisecond, "", Visitor{URL: "https://example.com/x", UserAgent: "Googlebot/2.1"})
	c.Finished(404, 12600*time.Microsecond, "/posts/{id}", Visitor{URL: "https://example.com/y"})
	c.Finished(404, time.Millisecond, "", Visitor{URL: "https://example.com/_live/nope"})
	c.Flush()

	equal(t, []map[string]any{
		{"type": "crawl", "url": "https://example.com/x", "user_agent": "Googlebot/2.1", "props": map[string]any{"status": 404}},
		{"type": "event", "name": "response_time", "url": "https://example.com/x", "user_agent": "Googlebot/2.1", "props": map[string]any{"ms": 3, "route": "(none)", "status": 404}},
		{"type": "error", "name": "404", "url": "https://example.com/y"},
		{"type": "event", "name": "response_time", "url": "https://example.com/y", "props": map[string]any{"ms": 13, "route": "/posts/{id}", "status": 404}},
	}, f.events())

	quiet := f.client(Options{Track: Track{NoNotFound: true, NoCrawlers: true}, ResponseTimeSample: -1})
	quiet.Finished(404, 0, "", Visitor{})
	quiet.Finished(200, 0, "", Visitor{UserAgent: "GPTBot"})
	equal(t, true, quiet.Flush())
	equal(t, false, quiet.IsCrawler(""))
	empty := ""
	equal(t, false, f.client(Options{ProxyPath: &empty}).IsProxy("/_live/x"))
	equal(t, false, c.IsProxy(""))
}

func TestAFeedReaderIsACrawlerAndACubotPhoneAPerson(t *testing.T) {
	c := newFake(t).client(Options{})
	cubot := "Mozilla/5.0 (Linux; Android 13; CUBOT KINGKONG 9) AppleWebKit/537.36 Chrome/120.0 Mobile Safari/537.36"

	equal(t, true, c.IsCrawler("Feedly/1.0 (+http://www.feedly.com/fetcher.html; 3 subscribers)"))
	equal(t, true, c.IsCrawler("Mozilla/5.0 (compatible; Amzn-User/0.1)"))
	equal(t, false, c.IsCrawler(cubot))
	// Asked again, the answer comes from what was kept.
	equal(t, false, c.IsCrawler(cubot))
}

func TestTheAnswersKeptStartAgainOnceFull(t *testing.T) {
	c := newFake(t).client(Options{})

	for i := 0; i < crawlerAnswers; i++ {
		c.IsCrawler(fmt.Sprintf("Agent %d", i))
	}
	equal(t, true, c.IsCrawler("Googlebot/2.1"))
	equal(t, 1, len(c.answers))
}

func TestAnErrorGoesWithThePageTheVisitorCameFrom(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{ResponseTimeSample: -1})
	came := Visitor{URL: "https://example.com/old", Referrer: "https://example.com/docs"}

	c.Finished(404, 0, "", came)
	c.Record(Event{Type: "error", Name: "PaymentFailed"}, came)
	// One the event names wins, even on another kind of event.
	c.Record(Event{Type: "pageview", Referrer: "https://www.google.com/"}, came)
	c.Record(Event{Type: "event", Name: "signup"}, came)
	// Longer than mettr takes: left out.
	c.Record(Event{Type: "error", Name: "404"}, Visitor{Referrer: "https://example.com/" + strings.Repeat("a", MaxReferrer)})
	c.Flush()

	var got []any
	for _, event := range f.events() {
		got = append(got, event["referrer"])
	}
	equal(t, []any{"https://example.com/docs", "https://example.com/docs", "https://www.google.com/", nil, nil}, got)
}

func TestTheScriptTag(t *testing.T) {
	f := newFake(t)
	empty, off := "", false

	equal(t, `<script defer data-key="pk_test" data-api="/_live/events" src="/_live/script.js"></script>`, f.client(Options{}).ScriptTag())
	equal(t, `<script defer data-key="pk_&#34;x&#34;" src="https://mettr.app/script.js"></script>`,
		f.client(Options{ProxyPath: &empty, PublicKey: `pk_"x"`, Endpoint: "https://mettr.app"}).ScriptTag())
	equal(t, "", f.client(Options{Enabled: &off}).ScriptTag())
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("cut") }
func (failingBody) Close() error             { return nil }

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTheProxyServesTheScriptKeptForAnHour(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})

	status, headers, body := c.ProxyScript()
	equal(t, []any{200, "/* s */", "public, max-age=3600", "application/javascript; charset=utf-8"}, []any{status, body, headers.Get("Cache-Control"), headers.Get("Content-Type")})
	c.ProxyScript()
	equal(t, 1, f.gets)

	c.scriptUntil = time.Now().Add(-time.Second)
	c.ProxyScript()
	equal(t, 2, f.gets)

	for _, broken := range []*Client{
		f.client(Options{Endpoint: "http://127.0.0.1:1"}),
		f.client(Options{Endpoint: "http://[::1"}),
		f.client(Options{HTTPClient: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: failingBody{}}, nil
		})}}),
		f.client(Options{HTTPClient: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}}),
	} {
		_, headers, body := broken.ProxyScript()
		equal(t, []string{"/* mettr is unavailable */", "public, max-age=60"}, []string{body, headers.Get("Cache-Control")})
	}
}

func TestTheProxyPassesOnOnlyWhatABrowserMaySend(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	visitor := Visitor{IP: "203.0.113.7", UserAgent: "Mozilla/5.0", UserID: "42"}

	status, body := c.ProxyEvents([]byte(`{"key":"pk_test","events":[
		{"type":"pageview","url":"https://example.com/a","referrer":"https://google.com/","user_id":"forged","ts":"2020-01-01","automated":true},
		{"type":"revenue","name":"fake","revenue":{"amount":1000,"currency":"USD"}},
		{"type":"error","name":"js_error","url":"https://example.com/a","props":{"message":"x is not defined","class":"ReferenceError","line":3}},
		{"type":"vital","url":"https://example.com/a","props":{"lcp":1200}},
		{"type":"presence","url":42},
		"nonsense"
	]}`), visitor)
	c.Flush()

	equal(t, []any{202, map[string]any{"accepted": 4}}, []any{status, body})
	equal(t, []map[string]any{
		{"type": "pageview", "url": "https://example.com/a", "referrer": "https://google.com/", "user_id": "42", "ip": "203.0.113.7", "user_agent": "Mozilla/5.0", "automated": true},
		{"type": "error", "name": "js_error", "url": "https://example.com/a", "user_id": "42", "ip": "203.0.113.7", "user_agent": "Mozilla/5.0", "props": map[string]any{"message": "x is not defined", "class": "ReferenceError", "line": 3}},
		{"type": "vital", "url": "https://example.com/a", "user_id": "42", "ip": "203.0.113.7", "user_agent": "Mozilla/5.0", "props": map[string]any{"lcp": 1200}},
		{"type": "presence", "user_id": "42", "ip": "203.0.113.7", "user_agent": "Mozilla/5.0"},
	}, f.events())

	many := `{"key":"pk_test","events":[` + strings.Repeat(`{"type":"event","name":"x"},`, 29) + `{"type":"event","name":"x"}]}`
	_, body = c.ProxyEvents([]byte(many), Visitor{})
	equal(t, map[string]any{"accepted": 20}, body)
	_, body = c.ProxyEvents([]byte(`{"key":"pk_test","type":"event","name":"x"}`), Visitor{})
	equal(t, map[string]any{"accepted": 1}, body)

	for _, refused := range []string{`{"key":"pk_other"}`, `{nope`, `"pk_test"`} {
		status, _ := c.ProxyEvents([]byte(refused), Visitor{})
		equal(t, 403, status)
	}
	status, _ = f.client(Options{PublicKey: " "}).ProxyEvents([]byte(`{"key":""}`), Visitor{})
	equal(t, 403, status)
	status, body = c.ProxyEvents([]byte(strings.Repeat("a", 70000)), Visitor{})
	equal(t, []any{413, map[string]any{"message": "The body is too large."}}, []any{status, body})
}
