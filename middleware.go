package mettr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type stateKey struct{}

// state is what the middleware keeps of a request while it is served.
type state struct {
	mu      sync.Mutex
	client  *Client
	request *http.Request
	userID  string
	route   string
	// mcp: the request went to Client.Mcp, whose calls are no page visits.
	mcp bool
}

// SetUser ties the request's events to the signed-in user, from a handler
// or an auth middleware inside mettr's: mettr.SetUser(r.Context(), "42").
func SetUser(ctx context.Context, userID string) {
	if s, ok := ctx.Value(stateKey{}).(*state); ok {
		s.mu.Lock()
		s.userID = userID
		s.mu.Unlock()
	}
}

// SetRoute names the matched route's pattern, for the response time sample
// (the gin and echo adapters do).
func SetRoute(ctx context.Context, route string) {
	if s, ok := ctx.Value(stateKey{}).(*state); ok {
		s.mu.Lock()
		s.route = route
		s.mu.Unlock()
	}
}

// VisitorFrom is the visitor of the request being served in ctx, or none.
func VisitorFrom(ctx context.Context) Visitor {
	if ctx == nil {
		return Visitor{}
	}
	if s, ok := ctx.Value(stateKey{}).(*state); ok {
		return s.client.VisitorFromRequest(s.request)
	}
	return Visitor{}
}

// VisitorFromRequest is the visitor as a request shows them: its URL, the
// address (behind Cloudflare its visitor's), browser and signed-in user.
func (c *Client) VisitorFromRequest(r *http.Request) Visitor {
	relay := ""
	if c.options.TrustForwarded {
		relay = ForwardedFor(r.Header.Get("X-Forwarded-For"))
	}
	if relay == "" {
		relay = hostOf(r.RemoteAddr)
	}

	visitor := Visitor{
		URL:       requestURL(r),
		IP:        VisitorIP(relay, r.Header.Get("CF-Connecting-IP")),
		UserAgent: r.UserAgent(),
		Referrer:  r.Referer(),
		Place:     VisitorPlace(relay, r.Header),
	}

	if s, ok := r.Context().Value(stateKey{}).(*state); ok {
		s.mu.Lock()
		visitor.UserID = s.userID
		s.mu.Unlock()
	}
	if visitor.UserID == "" && c.options.User != nil {
		visitor.UserID = c.options.User(r)
	}
	if c.options.Staff != nil {
		visitor.Staff = c.options.Staff(r)
	}

	return visitor
}

func requestURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ","); forwarded != "" {
		scheme = strings.TrimSpace(forwarded)
	}
	host := or(r.Header.Get("X-Forwarded-Host"), or(r.Host, "localhost"))

	return scheme + "://" + host + r.URL.RequestURI()
}

// recorder keeps the status a handler wrote.
type recorder struct {
	http.ResponseWriter
	status int
}

func (w *recorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *recorder) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

// Unwrap lets http.ResponseController reach the writer's Flush, Hijack and deadlines.
func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ServeProxy answers the first-party proxy's two paths, and says whether
// the request was one of them.
func (c *Client) ServeProxy(w http.ResponseWriter, r *http.Request) bool {
	if c.proxyPath == "" {
		return false
	}

	switch target := cleanPath(r.URL.Path); {
	case r.Method == http.MethodGet && target == "/"+c.proxyPath+"/script.js":
		status, headers, body := c.ProxyScript()
		for name, values := range headers {
			w.Header()[name] = values
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
		return true

	case r.Method == http.MethodPost && target == "/"+c.proxyPath+"/events":
		// No further than one byte past the cap.
		raw, _ := io.ReadAll(io.LimitReader(r.Body, ProxyMaxBytes+1))
		status, body := c.ProxyEvents(raw, c.VisitorFromRequest(r))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
		return true
	}

	return false
}

// Begin starts tracking a request: the context the handler should get
// (SetUser, SetRoute and the client's event methods read it), and the
// function that ends it with the status written. A framework adapter calls
// it; net/http apps use Middleware.
func (c *Client) Begin(r *http.Request) (*http.Request, func(status int, failure any)) {
	s := &state{client: c}
	r = r.WithContext(context.WithValue(r.Context(), stateKey{}, s))
	s.request = r
	started := time.Now()

	return r, func(status int, failure any) {
		if failure != nil && failure != http.ErrAbortHandler {
			c.Exception(r.Context(), failure)
		}

		s.mu.Lock()
		route, mcp := s.route, s.mcp
		s.mu.Unlock()
		if mcp {
			return
		}
		if c.options.Route != nil {
			route = c.options.Route(r)
		} else if route == "" {
			// ServeMux's "GET /posts/{id}": the path, not the method.
			route = r.Pattern[strings.LastIndexByte(r.Pattern, ' ')+1:]
		}

		c.Finished(status, time.Since(started), route, c.VisitorFromRequest(r))
	}
}

// Middleware wraps an http.Handler (a ServeMux, chi, gorilla/mux, echo
// through echo.WrapMiddleware): serves the first-party proxy, and sends a
// crawler's visit as a crawl, a 404 as an error, a panic by its type (then
// panics on) and a sample of response times.
func (c *Client) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.ServeProxy(w, r) {
			return
		}

		r, end := c.Begin(r)
		written := &recorder{ResponseWriter: w}

		defer func() {
			if failure := recover(); failure != nil {
				end(http.StatusInternalServerError, failure)
				panic(failure)
			}
			end(or0(written.status, http.StatusOK), nil)
		}()

		next.ServeHTTP(written, r)
	})
}

func or0(value, fallback int) int {
	if value == 0 {
		return fallback
	}
	return value
}
