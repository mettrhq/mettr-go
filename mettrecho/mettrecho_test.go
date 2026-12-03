package mettrecho

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/labstack/echo/v5"
	mettr "github.com/mettrhq/mettr-go"
)

func fake(t *testing.T) (*mettr.Client, func() []map[string]any) {
	var mu sync.Mutex
	var events []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "/* s */")
			return
		}
		var body struct{ Events []map[string]any }
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		events = append(events, body.Events...)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(server.Close)

	on := true
	client := mettr.New(mettr.Options{
		SecretKey: "sk", PublicKey: "pk", Endpoint: server.URL, Enabled: &on, FlushInterval: -1,
		Random: func() float64 { return 0 },
	})

	return client, func() []map[string]any {
		client.Flush()
		mu.Lock()
		defer mu.Unlock()
		return events
	}
}

func TestEcho(t *testing.T) {
	client, events := fake(t)
	e := echo.New()
	e.Use(Middleware(client))
	e.GET("/posts/:id", func(c *echo.Context) error { return c.String(http.StatusOK, "post") })
	e.GET("/written", func(c *echo.Context) error { return c.NoContent(http.StatusTeapot) })
	e.GET("/silent", func(c *echo.Context) error { return nil })
	e.GET("/broken", func(c *echo.Context) error { return errors.New("secret") })
	e.GET("/forbidden", func(c *echo.Context) error { return echo.ErrForbidden })
	e.GET("/panic", func(c *echo.Context) error { panic("secret") })

	for _, path := range []string{"/posts/1", "/written", "/silent", "/broken", "/forbidden", "/nope"} {
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}
	func() {
		defer func() { _ = recover() }()
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/panic", nil))
	}()

	script := httptest.NewRecorder()
	e.ServeHTTP(script, httptest.NewRequest(http.MethodGet, "/_live/script.js", nil))
	if script.Body.String() != "/* s */" {
		t.Fatalf("script: %q", script.Body.String())
	}

	var got []string
	for _, event := range events() {
		props, _ := json.Marshal(event["props"])
		got = append(got, event["name"].(string)+" "+strings.ReplaceAll(string(props), `"ms":0,`, ""))
	}

	want := []string{
		`response_time {"route":"/posts/:id","status":200}`,
		`response_time {"route":"/written","status":418}`,
		`response_time {"route":"/silent","status":200}`,
		`exception {"class":"errors.errorString"}`,
		`response_time {"route":"/broken","status":500}`,
		`response_time {"route":"/forbidden","status":403}`,
		`404 null`,
		`response_time {"route":"(none)","status":404}`,
		`exception {"class":"string"}`,
		`response_time {"route":"/panic","status":500}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("\nwant:\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

// A writer that is not Echo's (another middleware's) still gives a status.
func TestAForeignWriter(t *testing.T) {
	e := echo.New()
	c := e.NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
	c.SetResponse(httptest.NewRecorder())

	if code, failure := status(c, nil); code != http.StatusOK || failure != nil {
		t.Fatalf("%d %v", code, failure)
	}
}
