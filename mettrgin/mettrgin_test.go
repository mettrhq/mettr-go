package mettrgin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	mettr "github.com/mettrhq/mettr-go"
)

type paymentFailed struct{}

func (paymentFailed) Error() string { return "card 4242" }

func TestGin(t *testing.T) {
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
	defer server.Close()

	on := true
	client := mettr.New(mettr.Options{
		SecretKey: "sk", PublicKey: "pk", Endpoint: server.URL, Enabled: &on, FlushInterval: -1,
		Random: func() float64 { return 0 },
	})

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(gin.Recovery(), Middleware(client))
	router.GET("/posts/:id", func(c *gin.Context) { c.String(http.StatusOK, "post") })
	router.GET("/failed", func(c *gin.Context) {
		_ = c.Error(paymentFailed{})
		c.Status(http.StatusBadGateway)
	})
	router.GET("/invalid", func(c *gin.Context) {
		_ = c.Error(errors.New("bad input"))
		c.Status(http.StatusBadRequest)
	})
	router.GET("/panic", func(*gin.Context) { panic("secret") })

	for _, path := range []string{"/posts/1", "/failed", "/invalid", "/panic", "/nope"} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
	}

	script := httptest.NewRecorder()
	router.ServeHTTP(script, httptest.NewRequest(http.MethodGet, "/_live/script.js", nil))
	if script.Body.String() != "/* s */" {
		t.Fatalf("script: %q", script.Body.String())
	}

	client.Flush()
	var got []string
	for _, event := range events {
		props, _ := json.Marshal(event["props"])
		got = append(got, event["name"].(string)+" "+strings.ReplaceAll(string(props), `"ms":0,`, ""))
	}

	want := []string{
		`response_time {"route":"/posts/:id","status":200}`,
		`exception {"class":"mettrgin.paymentFailed"}`,
		`response_time {"route":"/failed","status":502}`,
		`response_time {"route":"/invalid","status":400}`,
		`exception {"class":"string"}`,
		`response_time {"route":"/panic","status":500}`,
		`404 null`,
		`response_time {"route":"(none)","status":404}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("\nwant:\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}
