package mettr

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const mcpUA = "Claude-User (claude-code/2.1; +https://support.anthropic.com/)"

var mcpMeta = map[string]any{"_meta": map[string]any{
	"io.modelcontextprotocol/clientInfo":      map[string]any{"name": "claude-ai", "version": "1.0.0"},
	"io.modelcontextprotocol/protocolVersion": "2026-07-28",
}}

func rpc(method string, params map[string]any, id any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
}

func with(params map[string]any, more map[string]any) map[string]any {
	merged := map[string]any{}
	for key, value := range params {
		merged[key] = value
	}
	for key, value := range more {
		merged[key] = value
	}
	return merged
}

func mcpAnswer(id any, result map[string]any) string {
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	return string(data)
}

// mcpServer answers each call as the test says, behind Middleware.
type mcpServer struct {
	status  int
	headers map[string]string
	body    string
	seen    string
}

func (s *mcpServer) handler(c *Client, options McpOptions) http.Handler {
	routes := http.NewServeMux()
	routes.Handle("/mcp", c.Mcp(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.seen = string(raw)
		if r.Header.Get("X-Boom") != "" {
			panic("secret")
		}
		if r.Header.Get("X-User") != "" {
			SetUser(r.Context(), r.Header.Get("X-User"))
		}
		for name, value := range s.headers {
			w.Header().Set(name, value)
		}
		if s.status != 0 {
			w.WriteHeader(s.status)
		}
		_, _ = io.WriteString(w, s.body)
	}), options))
	return c.Middleware(routes)
}

// calls sends one request to the MCP server and answers the events it made.
func (s *mcpServer) calls(t *testing.T, f *fake, c *Client, options McpOptions, body any, headers map[string]string) []map[string]any {
	t.Helper()
	data, _ := json.Marshal(body)
	all := map[string]string{"User-Agent": mcpUA}
	for name, value := range headers {
		all[name] = value
	}
	skip := len(f.events())
	serve(s.handler(c, options), http.MethodPost, "/mcp", string(data), all)
	c.Flush()
	events := f.events()[skip:]
	for _, event := range events {
		if props, ok := event["props"].(map[string]any); ok {
			if _, ok := props["duration_ms"]; ok {
				props["duration_ms"] = float64(0)
			}
		}
	}
	return events
}

func TestMcpSendsAToolCallWithItsClientOutcomeAndTimeNeverWhatItCarried(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	s := &mcpServer{body: mcpAnswer(1, map[string]any{"content": []any{}})}

	events := s.calls(t, f, c, McpOptions{User: func(*http.Request) string { return "7" }},
		rpc("tools/call", with(mcpMeta, map[string]any{"name": "validate_xml", "arguments": map[string]any{"xml": "<secret/>"}}), 1), nil)

	equal(t, []map[string]any{{
		"type": "event", "name": "mcp.tool", "user_id": "7",
		"props": map[string]any{
			"tool": "validate_xml", "client": "claude-ai", "client_version": "1.0.0",
			"protocol": "2026-07-28", "outcome": "ok", "duration_ms": 0,
		},
	}}, events)
	equal(t, false, strings.Contains(asJSON(t, events), "secret"))
	// The server still reads the whole body.
	equal(t, true, strings.Contains(s.seen, `"arguments":{"xml"`))
}

func TestMcpNamesEachKindOfCallAndLeavesListsPingsAndNotificationsOut(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	s := &mcpServer{}

	events := s.calls(t, f, c, McpOptions{}, []any{
		rpc("server/discover", mcpMeta, 1),
		rpc("resources/read", with(mcpMeta, map[string]any{"uri": "docs://schemas/ubl?token=abc#part"}), 2),
		rpc("prompts/get", with(mcpMeta, map[string]any{"name": "review"}), "3"),
		rpc("tools/list", mcpMeta, 4),
		rpc("ping", nil, 5),
		map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"},
		"not a message",
		rpc("tools/call", map[string]any{"name": ""}, 6),
	}, nil)

	var names []any
	for _, event := range events {
		names = append(names, event["name"])
	}
	equal(t, []string{"mcp.connect", "mcp.resource", "mcp.prompt", "mcp.tool"}, names)
	equal(t, "docs://schemas/ubl", events[1]["props"].(map[string]any)["resource"])
	equal(t, "review", events[2]["props"].(map[string]any)["prompt"])
	equal(t, nil, events[3]["props"].(map[string]any)["tool"])
}

func TestMcpSendsNothingForOtherRequestsAndNeverACrawlOrTimingForItsPath(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{Random: func() float64 { return 0 }})
	handler := (&mcpServer{}).handler(c, McpOptions{})
	headers := map[string]string{"User-Agent": mcpUA}
	list, _ := json.Marshal(rpc("tools/list", nil, 1))
	call, _ := json.Marshal(rpc("tools/call", map[string]any{"name": "a"}, 1))

	serve(handler, http.MethodGet, "/mcp", "", headers)
	serve(handler, http.MethodPost, "/mcp", "not json", headers)
	serve(handler, http.MethodPost, "/mcp", string(list), headers)
	serve(handler, http.MethodPost, "/elsewhere", string(call), headers)
	c.Flush()

	var kinds []string
	for _, event := range f.events() {
		kinds = append(kinds, fmt.Sprint(event["type"], " ", event["name"]))
	}
	equal(t, []string{"crawl <nil>", "event response_time"}, kinds)
}

func TestMcpTellsAToolsOwnErrorKeepingItsMessageOnlyWhenToldTo(t *testing.T) {
	for _, errors := range []bool{false, true} {
		f := newFake(t)
		c := f.client(Options{})
		failed := &mcpServer{body: mcpAnswer(1, map[string]any{"isError": true, "content": []any{map[string]any{"type": "text", "text": "  Schema missing.  "}}})}
		bare := &mcpServer{body: mcpAnswer(1, map[string]any{"isError": true, "content": []any{"odd"}})}

		first := failed.calls(t, f, c, McpOptions{Errors: errors}, rpc("tools/call", map[string]any{"name": "a"}, 1), nil)[0]["props"].(map[string]any)
		second := bare.calls(t, f, c, McpOptions{Errors: errors}, rpc("tools/call", map[string]any{"name": "a"}, 1), nil)[0]["props"].(map[string]any)

		equal(t, "tool_error", first["outcome"])
		if errors {
			equal(t, "Schema missing.", first["error"])
		} else {
			equal(t, nil, first["error"])
		}
		equal(t, nil, second["error"])
	}
}

func TestMcpTellsAJsonRpcErrorByItsCodeAndStatus(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	long, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": -32602, "message": strings.Repeat("é", 300)}})

	first := (&mcpServer{status: 400, body: string(long)}).calls(t, f, c, McpOptions{Errors: true}, rpc("tools/call", map[string]any{"name": "a"}, 1), nil)[0]["props"].(map[string]any)
	second := (&mcpServer{body: `{"jsonrpc":"2.0","id":1,"error":{"code":"odd","message":"   "}}`}).calls(t, f, c, McpOptions{Errors: true}, rpc("tools/call", map[string]any{"name": "a"}, 1), nil)[0]["props"].(map[string]any)

	equal(t, []any{"error", 400, -32602, 200}, []any{first["outcome"], first["status"], first["error_code"], len([]rune(first["error"].(string)))})
	equal(t, []any{"error", nil, nil, nil}, []any{second["outcome"], second["status"], second["error_code"], second["error"]})
}

func TestMcpTellsACallRefusedAtTheDoor(t *testing.T) {
	for status, outcome := range map[int]string{401: "sign_in", 403: "forbidden", 429: "throttled", 502: "failed"} {
		f := newFake(t)
		c := f.client(Options{})
		event := (&mcpServer{status: status}).calls(t, f, c, McpOptions{},
			rpc("initialize", map[string]any{"clientInfo": map[string]any{"name": "claude-ai", "version": "0.1"}, "protocolVersion": "2025-06-18"}, 1), nil)[0]
		props := event["props"].(map[string]any)

		equal(t, []any{"mcp.connect", "claude-ai", "0.1", "2025-06-18", outcome, status},
			[]any{event["name"], props["client"], props["client_version"], props["protocol"], props["outcome"], props["status"]})
	}
}

func TestMcpReadsAStreamedAnswerAndGoesWithoutAnOutcomeWhenItCannot(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	call := rpc("tools/call", map[string]any{"name": "a"}, 1)
	outcome := func(s *mcpServer) any {
		return s.calls(t, f, c, McpOptions{}, call, nil)[0]["props"].(map[string]any)["outcome"]
	}

	equal(t, "tool_error", outcome(&mcpServer{headers: map[string]string{"Content-Type": "text/event-stream"}, body: ": ping\r\n\r\nevent: message\r\ndata: " + mcpAnswer(1, map[string]any{"isError": true}) + "\r\n\r\n"}))
	equal(t, nil, outcome(&mcpServer{body: "not json"}))
	equal(t, nil, outcome(&mcpServer{body: `[1, {"id": 9, "result": {}}]`}))
	equal(t, nil, outcome(&mcpServer{body: " " + strings.Repeat(" ", McpMaxAnswer) + mcpAnswer(1, nil)}))
}

func TestMcpCountsACallTheServerPanickedOnAndPanicsOn(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	data, _ := json.Marshal(rpc("tools/call", map[string]any{"name": "a"}, 1))

	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(data)))
	request.Header.Set("X-Boom", "1")
	func() {
		defer func() { equal(t, "secret", recover()) }()
		(&mcpServer{}).handler(c, McpOptions{}).ServeHTTP(httptest.NewRecorder(), request)
	}()
	c.Flush()

	var got []any
	for _, event := range f.events() {
		props, _ := event["props"].(map[string]any)
		got = append(got, []any{event["name"], props["outcome"], props["status"]})
	}
	equal(t, []any{[]any{"mcp.tool", "failed", 500}, []any{"exception", nil, nil}}, got)
}

func TestMcpRemembersAnOlderClientBySessionSendingAHashOfItNeverTheSession(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	s := &mcpServer{headers: map[string]string{"Mcp-Session-Id": "session-1"}, body: mcpAnswer(1, nil)}
	handler := s.handler(c, McpOptions{})
	connect, _ := json.Marshal(rpc("initialize", map[string]any{"clientInfo": map[string]any{"name": "Cursor", "version": "1.7"}, "protocolVersion": "2025-06-18"}, 1))
	call, _ := json.Marshal(rpc("tools/call", map[string]any{"name": "a"}, 1))

	serve(handler, http.MethodPost, "/mcp", string(connect), nil)
	s.headers = nil
	serve(handler, http.MethodPost, "/mcp", string(call), map[string]string{"Mcp-Session-Id": "session-1", "MCP-Protocol-Version": "2025-06-18"})
	c.Flush()

	sum := sha256.Sum256([]byte("session-1"))
	events := f.events()
	equal(t, 2, len(events))
	for _, event := range events {
		props := event["props"].(map[string]any)
		equal(t, []any{"Cursor", "1.7", "2025-06-18", hex.EncodeToString(sum[:])},
			[]any{props["client"], props["client_version"], props["protocol"], props["session"]})
	}
	equal(t, false, strings.Contains(asJSON(t, events), "session-1"))
}

func TestMcpRemembersOnlySoManySessions(t *testing.T) {
	m := &mcp{client: New(Options{}), clients: map[string]*list.Element{}, order: list.New()}
	initialize := func(session string) {
		m.clientOf("initialize", map[string]any{"clientInfo": map[string]any{"name": "client-" + session}}, nil, session, mcpUA)
	}

	for n := 0; n <= McpSessions; n++ {
		initialize(fmt.Sprint(n))
	}
	initialize("1")

	equal(t, "Claude-User", m.clientOf("tools/call", nil, nil, "0", mcpUA).name)
	equal(t, "client-1", m.clientOf("tools/call", nil, nil, "1", mcpUA).name)
}

func TestMcpNamesAClientThatNeverSaidByItsUserAgentsFirstWordOrNotAtAll(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	s := &mcpServer{}

	named := s.calls(t, f, c, McpOptions{}, rpc("tools/call", map[string]any{"name": "a", "_meta": map[string]any{McpMetaClientInfo: map[string]any{"name": ""}}}, 1), nil)[0]
	none := s.calls(t, f, c, McpOptions{}, rpc("tools/call", map[string]any{"name": "a"}, 1), map[string]string{"User-Agent": ""})[0]

	equal(t, "Claude-User", named["props"].(map[string]any)["client"])
	equal(t, nil, none["props"].(map[string]any)["client"])
}

func TestMcpTakesTheUserFromSetUserAndLeavesStaffOut(t *testing.T) {
	f := newFake(t)
	staff := f.client(Options{Staff: func(r *http.Request) bool { return r.Header.Get("X-Staff") != "" }})
	s := &mcpServer{}

	equal(t, 0, len(s.calls(t, f, staff, McpOptions{}, rpc("tools/call", map[string]any{"name": "a"}, 1), map[string]string{"X-Staff": "1"})))

	// Without Middleware around it.
	c := f.client(Options{})
	data, _ := json.Marshal(rpc("tools/call", map[string]any{"name": "a"}, 1))
	handler := c.Mcp(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { SetUser(r.Context(), "42") }), McpOptions{})
	serve(handler, http.MethodPost, "/mcp", string(data), nil)
	c.Flush()

	equal(t, "42", f.events()[0]["user_id"])
}

func TestMcpPassesFlushOnAndTakesARequestWithNoBody(t *testing.T) {
	f := newFake(t)
	c := f.client(Options{})
	handler := c.Mcp(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "data: {}\n\n")
		w.(http.Flusher).Flush()
		equal(t, true, w.(interface{ Unwrap() http.ResponseWriter }).Unwrap() != nil)
	}), McpOptions{})
	data, _ := json.Marshal(rpc("tools/call", map[string]any{"name": "a"}, 1))

	response := serve(handler, http.MethodPost, "/mcp", string(data), nil)
	equal(t, true, response.Flushed)

	bodiless := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	bodiless.Body = nil
	response = httptest.NewRecorder()
	c.Mcp(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusAccepted) }), McpOptions{}).ServeHTTP(response, bodiless)
	equal(t, http.StatusAccepted, response.Code)
}
