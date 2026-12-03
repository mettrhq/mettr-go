package mettr

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
)

// fake is mettr as the tests see it: it keeps what was sent and answers as told.
type fake struct {
	mu      sync.Mutex
	server  *httptest.Server
	status  int
	script  string
	gets    int
	sent    []sent
	headers []http.Header
}

type sent struct {
	path string
	body map[string]any
}

func newFake(t *testing.T) *fake {
	f := &fake{status: http.StatusAccepted, script: "/* s */"}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodGet {
			f.gets++
			_, _ = io.WriteString(w, f.script)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.sent = append(f.sent, sent{r.URL.Path, body})
		f.headers = append(f.headers, r.Header.Clone())
		// Where a redirect would send the key, if it were followed.
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(f.status)
	}))
	t.Cleanup(f.server.Close)
	return f
}

// client is on, with both keys, sending only on Flush.
func (f *fake) client(options Options) *Client {
	on := true
	if options.Enabled == nil {
		options.Enabled = &on
	}
	options.SecretKey = or(options.SecretKey, "sk_test")
	options.PublicKey = or(options.PublicKey, "pk_test")
	options.Endpoint = or(options.Endpoint, f.server.URL)
	if options.FlushInterval == 0 {
		options.FlushInterval = -1
	}
	if options.Random == nil {
		options.Random = func() float64 { return 1 }
	}
	return New(options)
}

// events is everything sent to the events endpoint, as JSON reads it.
func (f *fake) events() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var events []map[string]any
	for _, item := range f.sent {
		if item.path == PathEvents {
			for _, event := range item.body["events"].([]any) {
				events = append(events, event.(map[string]any))
			}
		}
	}
	return events
}

func (f *fake) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

// untimed sets a response time's milliseconds to 0: the clock is the machine's.
func untimed(events []map[string]any) []map[string]any {
	for _, event := range events {
		if props, ok := event["props"].(map[string]any); ok {
			if _, ok := props["ms"]; ok {
				props["ms"] = float64(0)
			}
		}
	}
	return events
}

func asJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func equal(t *testing.T, want, got any) {
	t.Helper()
	if w, g := asJSON(t, want), asJSON(t, got); w != g {
		t.Fatalf("\nwant %s\ngot  %s", w, g)
	}
}

// env unsets mettr's variables for the test (t.Setenv restores them after).
func env(t *testing.T) {
	for _, name := range []string{"METTR_SECRET_KEY", "METTR_PUBLIC_KEY", "METTR_ENDPOINT", "METTR_ENABLED", "METTR_PROXY_PATH"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
}
