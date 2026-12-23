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
	ProxyTypes  = []string{"pageview", "event", "error", "engagement", "vital", "presence"}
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

// CrawlerPattern matches the user agents sent as crawler visits: a quick
// filter held to the list of bots mettr's door knows, so people's requests
// stay home; mettr names the crawler. Long, so a Client keeps each user
// agent's answer (IsCrawler).
var CrawlerPattern = regexp.MustCompile("(?i)" +
	`(?:^|[^c]u|[^u])bot|crawl|rowler|spider|slurp|facebookexternalhit|facebookcatalog|embedly|iframely` +
	`|whatsapp|perplexity|chatgpt|claude|anthropic|cohere|diffbot|bytespider|meta-external|uptime|pingdom` +
	`|statuscake|site24x7|checkly|screaming frog|feed|rss|monitor|check|fetch|(?:^|[^m])scan|scrap` +
	`|validator|health|inspect|probe|preview|proxy|agent|research|analy[sz]|audit|exporter|prerender` +
	`|thumbnail|favicon|-user\b|-extended|-ai\b|index|grabber|parser|[-:]search\b|search ?console` +
	`|mnogosearch|searcher|synthetic|nagios|prometheus|grafana|wordpress|google-|gemini|mistral|devin` +
	`|manus|kimi|archive|dcv|verif|ssl|security|masscan|zgrab|gobuster|httpx|colly|scrapy|heritrix|\bk6\b` +
	`|apachebench|wappalyzer|builtwith|gtmetrix|siteimprove|sitebulb|seobility|seokicks|sistrix|backlink` +
	`|link ?checker|linkwalker|catchpoint|dynatrace|ruxit|thousandeyes|munin|collectd|prtg|nodeping` +
	`|httpmon|yottaa|uptimia|montastic|mshots|xenforo|yourls|matomo|phpmyadmin|tineye|grammarly|asana` +
	`|bluesky|friendica|castopod|substack|bloglovin|bloglines|netvibes|feedly|inoreader|simplepie|magpie` +
	`|freshrss|tiny tiny|commafeed|meltwater|muckrack|sprinklr|datanyze|dataprovider|lycos|startpagina` +
	`|wikido|pagepeeker|webthumbnail|miniature|shopalike|shopwiki|amzn|novaact|buyforme|copilot` +
	`|character-ai|phantomas|spinn3r|sitesucker|detectify|assetnote|recordedfuture|valimail|paypal ipn` +
	`|seekport|mixnode|webmon|browsershots|twingly|opengraph|img2dataset|whatcms|hypestat|marketgoo` +
	`|wpmu dev|ezgif|functionize|-google|owler|lookup|domain|measurement|detector|dummy connection|bubing` +
	`|webzio|sparkler|nuzzel|blogtrottr|bazqux|addthis|arachni|l9tcpid|l9explore|xpanse|barracuda` +
	`|clickagy|workona|apps script|ltx71|riddler|adbeat|dataxu|pingadmin|webdatastats|cincraw|abonti` +
	`|internetmeasurement|adstxt|macocu|pigafetta|cotoyogi|sbider|imagesift|evc-batch|ezooms|kouio|wotbox` +
	`|vagabondo|tracemyfile|brandverity|emailwolf|hackermention|htmlyse|fontradar|copyvio|rootevidence` +
	`|prorata|poggio|googleother|yandex|qwantify|yeti|mastodon`)

// crawlerAnswers is how many user agents' IsCrawler answers a Client keeps.
const crawlerAnswers = 1024

// Cloudflare is Cloudflare's addresses, from cloudflare.com/ips (October 2026).
var Cloudflare = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18",
	"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17",
	"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
	"2a06:98c0::/29", "2c0f:f248::/32",
}

// PlaceHeader carries the visitor's place from a Cloudflare Worker to the app behind it.
const PlaceHeader = "Mettr-Place"
