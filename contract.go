package mettr

import "regexp"

// What every mettr SDK shares: the app's resources/sdk-contract.json, copied
// to this repository's sdk-contract.json (contract_test.go holds the two
// together).

// DefaultEndpoint is where mettr runs.
const DefaultEndpoint = "https://mettr.app"

// The API's paths.
const (
	PathEvents        = "/api/v1/events"
	PathImport        = "/api/v1/import"
	PathSubscriptions = "/api/v1/subscriptions"
	PathAnnotations   = "/api/v1/annotations"
	PathScript        = "/script.js"
)

// The ingest's limits.
const (
	Batch              = 100
	ImportBatch        = 1000
	SubscriptionsBatch = 100
	MaxProps           = 30
	MaxPropLength      = 500
)

// SubscriptionStatuses are the statuses mettr takes; active and past_due pay.
var SubscriptionStatuses = []string{"active", "trialing", "past_due", "paused", "canceled"}

// SubscriptionIntervals are the billing intervals mettr takes.
var SubscriptionIntervals = []string{"day", "week", "month", "year"}

// The first-party proxy.
const (
	ProxyPath          = "_live"
	ProxyMaxBytes      = 65536
	ProxyMaxEvents     = 20
	ScriptCacheSeconds = 3600
	ScriptRetrySeconds = 60
)

// ProxyTypes and ProxyFields are what a browser may send through the proxy.
var (
	ProxyTypes  = []string{"pageview", "event", "engagement", "vital", "presence"}
	ProxyFields = []string{"type", "name", "url", "referrer", "props", "automated"}
)

// McpMethods are the calls to the customer's own MCP server that are sent
// (Client.Mcp), each as its event.
var McpMethods = map[string]string{
	"initialize":      "mcp.connect",
	"server/discover": "mcp.connect",
	"tools/call":      "mcp.tool",
	"resources/read":  "mcp.resource",
	"prompts/get":     "mcp.prompt",
}

// McpProps and McpOutcomes are what an MCP call's event says.
var (
	McpProps    = []string{"tool", "resource", "prompt", "client", "client_version", "protocol", "outcome", "status", "duration_ms", "error_code", "error", "session"}
	McpOutcomes = []string{"ok", "tool_error", "error", "sign_in", "forbidden", "throttled", "failed"}
)

// The MCP calls' limits, _meta keys and session header.
const (
	McpErrorLength         = 200
	McpMetaClientInfo      = "io.modelcontextprotocol/clientInfo"
	McpMetaProtocolVersion = "io.modelcontextprotocol/protocolVersion"
	McpSessionHeader       = "Mcp-Session-Id"
)

// TimeoutSeconds is how long a batch waits for mettr.
const TimeoutSeconds = 3

// ResponseTimeSample is the share of requests whose response time is sent.
const ResponseTimeSample = 0.05

// CrawlerPattern matches the user agents sent as crawler visits.
var CrawlerPattern = regexp.MustCompile("(?i)bot|crawl|spider|slurp|facebookexternalhit|facebookcatalog|embedly|iframely|whatsapp|perplexity|chatgpt|claude|anthropic|cohere|diffbot|bytespider|meta-external|uptime|pingdom|statuscake|site24x7|checkly|screaming frog")

// Cloudflare is Cloudflare's addresses, from cloudflare.com/ips (October 2026).
var Cloudflare = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
}
