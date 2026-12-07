package mettr

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func mux(c *Client) http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /posts/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "7" {
			SetUser(r.Context(), "7")
			c.Event(r.Context(), "read", nil)
		}
		_, _ = io.WriteString(w, "post")
	})
	routes.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) {
		panic("secret")
	})
	routes.HandleFunc("GET /abort", func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	routes.HandleFunc("GET /teapot", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		w.WriteHeader(http.StatusOK)
	})
	routes.HandleFunc("GET /empty", func(http.ResponseWriter, *http.Request) {})
	return c.Middleware(routes)
}

func serve(handler http.Handler, method, target string, body string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	func() {
		defer func() { _ = recover() }()
		handler.ServeHTTP(response, request)
	}()
	return response
}

func TestTheMiddlewareSends404sCrawlsPanicsAndTimingsByRoute(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{Random: func() float64 { return 0 }, User: func(r *http.Request) string { return r.Header.Get("X-User") }})
	handler := mux(c)

	serve(handler, "GET", "/nope?x=1", "", map[string]string{"User-Agent": "Mozilla/5.0", "X-User": "42", "Referer": "https://example.com/docs"})
	serve(handler, "GET", "/posts/1", "", map[string]string{"User-Agent": "Mozilla/5.0 (compatible; bingbot/2.0)"})
	serve(handler, "GET", "/posts/7", "", nil)
	serve(handler, "GET", "/teapot", "", nil)
	serve(handler, "GET", "/empty", "", nil)
	serve(handler, "GET", "/boom", "", nil)
	serve(handler, "GET", "/abort", "", nil)
	c.Flush()

	var got [][]any
	for _, event := range untimed(f.events()) {
		got = append(got, []any{event["type"], event["name"], event["props"], event["user_id"]})
	}
	timing := func(route string, status int) map[string]any {
		return map[string]any{"ms": 0, "route": route, "status": status}
	}
	equal(t, [][]any{
		{"error", "404", nil, "42"},
		{"event", "response_time", timing("(none)", 404), "42"},
		{"crawl", nil, map[string]any{"status": 200}, nil},
		{"event", "response_time", timing("/posts/{id}", 200), nil},
		{"event", "read", nil, "7"},
		{"event", "response_time", timing("/posts/{id}", 200), "7"},
		{"event", "response_time", timing("/teapot", 418), nil},
		{"event", "response_time", timing("/empty", 200), nil},
		{"error", "exception", map[string]any{"class": "string"}, nil},
		{"event", "response_time", timing("/boom", 500), nil},
		{"event", "response_time", timing("/abort", 500), nil},
	}, got)
	equal(t, "http://example.com/nope?x=1", f.events()[0]["url"])
	// The 404 goes with the page the visitor came from; its timing does not.
	equal(t, "https://example.com/docs", f.events()[0]["referrer"])
	equal(t, nil, f.events()[1]["referrer"])
}

func TestTheMiddlewareServesTheProxy(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{TrustForwarded: true, Staff: func(*http.Request) bool { return false }})
	handler := mux(c)

	script := serve(handler, "GET", "/_live/script.js", "", nil)
	equal(t, []any{200, "/* s */", "public, max-age=3600"}, []any{script.Code, script.Body.String(), script.Header().Get("Cache-Control")})

	posted := serve(handler, "POST", "/_live/events", `{"key":"pk_test","type":"pageview","url":"https://example.com/"}`,
		map[string]string{"X-Forwarded-For": "198.51.100.9", "Content-Type": "text/plain"})
	equal(t, []any{202, `{"accepted":1}` + "\n"}, []any{posted.Code, posted.Body.String()})

	large := serve(handler, "POST", "/_live/events", strings.Repeat("a", 70000), nil)
	equal(t, 413, large.Code)

	c.Flush()
	equal(t, []map[string]any{{"type": "pageview", "url": "https://example.com/", "ip": "198.51.100.9"}}, f.events())
}

func TestStaffSendNothingAndTheRouteCanBeRead(t *testing.T) {
	f := newFake(t)
	staff := f.client(Options{Staff: func(*http.Request) bool { return true }})
	serve(mux(staff), "GET", "/nope", "", nil)
	staff.Flush()
	equal(t, 0, f.count())

	c := f.client(Options{Random: func() float64 { return 0 }, Route: func(*http.Request) string { return "/chi/{id}" }})
	serve(mux(c), "GET", "/posts/1", "", nil)
	c.Flush()
	equal(t, "/chi/{id}", f.events()[0]["props"].(map[string]any)["route"])
}

func TestWithoutAProxyThePathIsTheApps(t *testing.T) {
	f := newFake(t)
	empty := ""
	c := f.client(Options{ProxyPath: &empty})

	equal(t, 404, serve(mux(c), "GET", "/_live/script.js", "", nil).Code)
}

func TestTheVisitorReadsTLSAndForwardedHeaders(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})

	secure := httptest.NewRequest("GET", "https://example.com/a", nil)
	secure.TLS = &tls.ConnectionState{}
	equal(t, "https://example.com/a", c.VisitorFromRequest(secure).URL)

	forwarded := httptest.NewRequest("GET", "/a", nil)
	forwarded.Header.Set("X-Forwarded-Proto", "https, http")
	forwarded.Header.Set("X-Forwarded-Host", "example.org")
	forwarded.Host = ""
	equal(t, "https://example.org/a", c.VisitorFromRequest(forwarded).URL)

	bare := httptest.NewRequest("GET", "/a", nil)
	bare.Host = ""
	equal(t, "http://localhost/a", c.VisitorFromRequest(bare).URL)

	equal(t, Visitor{}, VisitorFrom(httptest.NewRequest("GET", "/", nil).Context()))
	SetUser(bare.Context(), "ignored")
	SetRoute(bare.Context(), "ignored")
}

func TestAnAdapterSetsTheRoute(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{Random: func() float64 { return 0 }})

	r, end := c.Begin(httptest.NewRequest("GET", "/x", nil))
	SetRoute(r.Context(), "/gin/:id")
	end(200, nil)
	c.Flush()

	equal(t, "/gin/:id", f.events()[0]["props"].(map[string]any)["route"])
}

func TestTheRecorderReachesTheWriterBeneath(t *testing.T) {
	inner := httptest.NewRecorder()
	equal(t, true, (&recorder{ResponseWriter: inner}).Unwrap() == http.ResponseWriter(inner))
}
