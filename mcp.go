package mettr

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// McpSessions is how many older clients' sessions are remembered at once.
const McpSessions = 10_000

// McpMaxAnswer is how much of an answer is read for its outcome; the rest
// still goes to the client.
const McpMaxAnswer = 1 << 20

var (
	mcpTargets = map[string]string{"mcp.tool": "tool", "mcp.resource": "resource", "mcp.prompt": "prompt"}
	mcpWord    = regexp.MustCompile(`^[^\s/;(]+`)
	mcpQuery   = regexp.MustCompile(`(?s)[?#].*$`)
)

// McpOptions are the settings of Client.Mcp.
type McpOptions struct {
	// User is the signed-in user's id, read once the server has answered;
	// else SetUser's, else the client's Options.User.
	User func(*http.Request) string
	// Errors sends a failed call's message (it may quote the user), cut to
	// McpErrorLength characters.
	Errors bool
}

// Mcp wraps your own MCP server's handler, outside its auth, so the 401
// that sends a client to sign in is counted too:
//
//	mux.Handle("/mcp", client.Mcp(server, mettr.McpOptions{}))
//
// Each call an AI assistant makes (the handshake, a tool, a resource, a
// prompt) is sent as an mcp.* event with the client, how the call ended and
// how long it took. What a call was about is sent (the tool's, resource's
// or prompt's name), never what it carried or what came back. Nothing of
// the client's address or user agent is sent: they are the assistant's
// servers', not the person's. Lists and pings are not sent. Middleware (and
// the gin and echo adapters) send no crawl, 404 or timing for its requests.
func (c *Client) Mcp(next http.Handler, options McpOptions) http.Handler {
	m := &mcp{client: c, options: options, clients: map[string]*list.Element{}, order: list.New()}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, ok := r.Context().Value(stateKey{}).(*state)
		if !ok {
			// So SetUser works without Middleware around it.
			s = &state{client: c}
			r = r.WithContext(context.WithValue(r.Context(), stateKey{}, s))
			s.request = r
		}
		s.mu.Lock()
		s.mcp = true
		s.mu.Unlock()

		if r.Method != http.MethodPost || r.Body == nil {
			next.ServeHTTP(w, r)
			return
		}

		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var calls []map[string]any
		for _, message := range mcpMessages(raw) {
			call, ok := message.(map[string]any)
			method, _ := call["method"].(string)
			if ok && call["id"] != nil && McpMethods[method] != "" {
				calls = append(calls, call)
			}
		}
		if len(calls) == 0 {
			next.ServeHTTP(w, r)
			return
		}

		started := time.Now()
		answer := &mcpWriter{ResponseWriter: w}

		defer func() {
			failure := recover()
			status := or0(answer.status, http.StatusOK)
			if failure != nil {
				status = http.StatusInternalServerError
			}
			m.record(r, calls, status, answer.header, answer.body.Bytes(), time.Since(started))
			if failure != nil {
				panic(failure)
			}
		}()

		next.ServeHTTP(answer, r)
	})
}

type mcp struct {
	client  *Client
	options McpOptions

	mu      sync.Mutex
	clients map[string]*list.Element
	order   *list.List
}

type mcpClient struct {
	session, name, version string
}

func (m *mcp) record(r *http.Request, calls []map[string]any, status int, header http.Header, raw []byte, took time.Duration) {
	answers := mcpAnswers(raw, header.Get("Content-Type"))
	session := or(r.Header.Get(McpSessionHeader), header.Get(McpSessionHeader))
	hashed := ""
	if session != "" {
		sum := sha256.Sum256([]byte(session))
		hashed = hex.EncodeToString(sum[:])
	}

	visitor := m.client.VisitorFromRequest(r)
	if m.options.User != nil {
		visitor.UserID = m.options.User(r)
	}

	for _, call := range calls {
		method := call["method"].(string)
		name := McpMethods[method]
		params, _ := call["params"].(map[string]any)
		meta, _ := params["_meta"].(map[string]any)
		said := m.clientOf(method, params, meta, hashed, r.UserAgent())
		field := "name"
		if method == "resources/read" {
			field = "uri"
		}
		what := mcpText(params[field], 200)
		if method == "resources/read" {
			what = mcpQuery.ReplaceAllString(what, "")
		}
		protocol, _ := meta[McpMetaProtocolVersion].(string)
		if initial, _ := params["protocolVersion"].(string); protocol == "" && method == "initialize" {
			protocol = initial
		}

		props := Props{"duration_ms": int(math.Round(float64(took.Microseconds()) / 1000))}
		for key, value := range map[string]string{
			mcpTargets[name]: what,
			"client":         said.name,
			"client_version": said.version,
			"protocol":       mcpText(or(protocol, r.Header.Get("MCP-Protocol-Version")), 20),
			// Names the visitor when no user is signed in; never the session itself.
			"session": hashed,
		} {
			if key != "" && value != "" {
				props[key] = value
			}
		}
		for key, value := range m.outcome(status, answers[mcpKey(call["id"])]) {
			props[key] = value
		}

		// Never the assistant's address, user agent or a page.
		m.client.Record(Event{Type: "event", Name: name, OwnURL: true, Props: props}, Visitor{UserID: visitor.UserID, Staff: visitor.Staff})
	}
}

// outcome is how the call ended: refused at the door (sign_in, forbidden,
// throttled, failed, with the status), a JSON-RPC error, the tool's own
// error, or ok.
func (m *mcp) outcome(status int, answer map[string]any) Props {
	props := Props{}
	if status >= http.StatusBadRequest {
		props["status"] = status
	}

	if failure, ok := answer["error"].(map[string]any); ok {
		props["outcome"] = "error"
		number, _ := failure["code"].(json.Number)
		if code, err := number.Int64(); err == nil {
			props["error_code"] = code
		}
		m.message(props, failure["message"])
		return props
	}

	switch {
	case status == http.StatusUnauthorized:
		props["outcome"] = "sign_in"
	case status == http.StatusForbidden:
		props["outcome"] = "forbidden"
	case status == http.StatusTooManyRequests:
		props["outcome"] = "throttled"
	case status >= http.StatusBadRequest:
		props["outcome"] = "failed"
	case answer == nil:
	default:
		result, _ := answer["result"].(map[string]any)
		props["outcome"] = "ok"
		if result["isError"] == true {
			props["outcome"] = "tool_error"
			content, _ := result["content"].([]any)
			var first map[string]any
			if len(content) > 0 {
				first, _ = content[0].(map[string]any)
			}
			m.message(props, first["text"])
		}
	}

	return props
}

func (m *mcp) message(props Props, message any) {
	text, _ := message.(string)
	if kept := mcpCut(strings.TrimSpace(text), McpErrorLength); m.options.Errors && kept != "" {
		props["error"] = kept
	}
}

// clientOf is the client by what it said of itself: in each request since
// MCP 2026-07-28, in its initialize before (remembered for its session),
// else the first word of its user agent ("Claude-User", "Cursor").
func (m *mcp) clientOf(method string, params, meta map[string]any, session, userAgent string) mcpClient {
	info, _ := meta[McpMetaClientInfo].(map[string]any)
	if info == nil && method == "initialize" {
		info, _ = params["clientInfo"].(map[string]any)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if name := mcpText(info["name"], 100); name != "" {
		said := mcpClient{session: session, name: name, version: mcpText(info["version"], 50)}
		if session != "" {
			if known, ok := m.clients[session]; ok {
				m.order.Remove(known)
			}
			m.clients[session] = m.order.PushBack(said)
			if m.order.Len() > McpSessions {
				oldest := m.order.Remove(m.order.Front()).(mcpClient)
				delete(m.clients, oldest.session)
			}
		}
		return said
	}

	if known, ok := m.clients[session]; ok {
		return known.Value.(mcpClient)
	}

	return mcpClient{name: mcpCut(mcpWord.FindString(userAgent), 100)}
}

// mcpWriter keeps the status, the headers and the start of the answer.
type mcpWriter struct {
	http.ResponseWriter
	status int
	header http.Header
	body   bytes.Buffer
}

func (w *mcpWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.header = w.Header().Clone()
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *mcpWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if room := McpMaxAnswer - w.body.Len(); room > 0 {
		w.body.Write(data[:min(room, len(data))])
	}
	return w.ResponseWriter.Write(data)
}

// Flush passes a streamed answer on as it comes.
func (w *mcpWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the writer's Hijack and deadlines.
func (w *mcpWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func mcpMessages(raw []byte) []any {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var body any
	if decoder.Decode(&body) != nil {
		return nil
	}
	if list, ok := body.([]any); ok {
		return list
	}
	return []any{body}
}

// mcpAnswers are the JSON-RPC answers by the id they answer, from JSON or a
// stream of events.
func mcpAnswers(raw []byte, contentType string) map[string]map[string]any {
	var found []any
	if strings.HasPrefix(contentType, "text/event-stream") {
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			if data, ok := strings.CutPrefix(line, "data:"); ok {
				found = append(found, mcpMessages([]byte(strings.TrimSpace(data)))...)
			}
		}
	} else {
		found = mcpMessages(raw)
	}

	answers := map[string]map[string]any{}
	for _, message := range found {
		if answer, ok := message.(map[string]any); ok {
			if id, ok := answer["id"]; ok {
				answers[mcpKey(id)] = answer
			}
		}
	}
	return answers
}

func mcpKey(id any) string {
	data, _ := json.Marshal(id)
	return string(data)
}

func mcpText(value any, length int) string {
	text, _ := value.(string)
	return mcpCut(text, length)
}

// mcpCut keeps the first length characters.
func mcpCut(text string, length int) string {
	if runes := []rune(text); len(runes) > length {
		return string(runes[:length])
	}
	return text
}
