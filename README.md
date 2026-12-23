# mettr for Go

Live analytics for websites and SaaS products: who is on your site right
now, what they do, where they came from and what broke, with no delay.
This module sends a Go app's side of it to [mettr](https://mettr.app): your
product's own events, crawlers' visits (search engines and AI crawlers
seldom run the browser script), 404s, panics, response times and
subscriptions, and serves the browser script from your own domain.

```bash
go get github.com/mettrhq/mettr-go
```

Go 1.23 or later, the standard library only.

## Settings

`mettr.New` reads the environment; `Options` win.

| variable | what |
|---|---|
| `METTR_SECRET_KEY` | the site's secret key (mettr, the site's settings, Tracking); keep it on the server |
| `METTR_PUBLIC_KEY` | the site's public key, for the script tag and the proxy |
| `METTR_ENABLED` | `true` or `false`; by default on once a key is set |
| `METTR_PROXY_PATH` | the first-party path, `_live` by default; empty serves the script from mettr |
| `METTR_ENDPOINT` | where mettr runs, `https://mettr.app` |

## net/http, chi, gorilla/mux

```go
client := mettr.New(mettr.Options{})
defer client.Close()

mux := http.NewServeMux()
mux.HandleFunc("GET /posts/{id}", showPost)

http.ListenAndServe(":8080", client.Middleware(mux))
```

The route comes from `ServeMux`'s pattern; with chi, pass
`Route: func(r *http.Request) string { return chi.RouteContext(r.Context()).RoutePattern() }`
and use the middleware inside the router (`r.Use(client.Middleware)`).
Behind a proxy of your own, set `TrustForwarded: true`.

Behind Cloudflare, visitors are placed where it says they are: the country,
and the city once the zone adds visitor location headers. With a Worker in
front of the app that hands the place on (`withPlace` of
`@mettr/cloudflare`), set `METTR_WORKER=true`.

## Gin

```go
import "github.com/mettrhq/mettr-go/mettrgin"

router.Use(gin.Recovery(), mettrgin.Middleware(client))
```

## Echo

```go
import "github.com/mettrhq/mettr-go/mettrecho"

e.Use(mettrecho.Middleware(client))
```

## In the page

```go
template.HTML(client.ScriptTag())
```

The tag loads the script from `/_live/script.js` and sends its events to
`/_live/events`, which the middleware serves: ad blockers mostly leave
first-party requests alone, and the events carry the visitor's address and
user as your server saw them. Only what a browser may send passes.

## Your own events

```go
func signup(w http.ResponseWriter, r *http.Request) {
    mettr.SetUser(r.Context(), user.ID)          // the request's events carry it
    client.Event(r.Context(), "signup", mettr.Props{"plan": "pro"})
    client.Revenue(r.Context(), "order", 49.5, "EUR", nil)
}
```

Props are flat: up to 30, each a string, number, boolean or nil. Events
wait a second to go together; a program that ends calls `client.Close()`.
`client.Exception(ctx, err)` sends an error you handled, by its type.

## Subscriptions

For MRR when your billing is your own (anything but Stripe, Paddle or
Polar, which mettr reads itself), send each subscription whenever it
changes, and every one once for the history:

```go
client.Subscription(mettr.Subscription{
    ID: "sub_1", Status: "active", Amount: 19, Currency: "USD",
    Interval: "month", UserID: "42", Plan: "Pro",
})
```

## Your MCP server

If your app runs an MCP server, mettr shows how AI assistants use it:
calls, tools, clients, failures and time. Wrap the server's handler
outside its auth, so a 401 that sends a client to sign in counts too:

```go
server := mcp.NewStreamableHTTPHandler(getServer, nil)   // any MCP server's http.Handler
mux.Handle("/mcp", client.Mcp(requireAuth(server), mettr.McpOptions{
    User:   func(r *http.Request) string { return userID(r) },   // or mettr.SetUser inside
    Errors: false,                                              // true keeps failed calls' messages
}))

// Gin, Echo: mount it the same way
router.Any("/mcp", gin.WrapH(client.Mcp(server, mettr.McpOptions{})))
```

Each handshake, tool call, resource read and prompt becomes an `mcp.*`
event with the client (Claude, ChatGPT, Cursor...), how it ended and how
long it took. Only the tool's, resource's or prompt's name is sent, never
the arguments or the result, and nothing of the assistant's address or
user agent. A failed call's message is sent only with `Errors: true` (it
may quote the user), cut to 200 characters; the session id only as a
hash. The middleware and the Gin and Echo adapters send no crawl, 404 or
timing for its requests. Read with Pro: see
[MCP analytics](https://mettr.app/docs/mcp-analytics).

## History and deploys

```go
client.Import(rows)     // each with TS and SourceID: a second run adds nothing
client.Annotation("Deployed v2.4", "https://github.com/acme/app/releases/v2.4", time.Now())
```

## What is sent on its own

- A crawler's request: its page and status, as a crawl (mettr names the
  crawler and checks it against its owner's network).
- A person's 404, as an error.
- A panic, by its type only, never its message; then it panics on.
- With each error, the page the visitor came from (the `Referer` header),
  so mettr tells a broken link on your own site from a scanner's guess;
  mettr strips it of tokens and signatures before keeping it.
- One request in twenty's response time, by route.
- Nothing for `/up` (`Ignore`), for staff, or while mettr is off.

Sending never panics into your app: a failed batch answers `false` and is
told to `OnError`, without its events.

## License

MIT
