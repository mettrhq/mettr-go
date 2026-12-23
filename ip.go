package mettr

import (
	"net/netip"
	"slices"
	"strings"
)

var cloudflare = func() []netip.Prefix {
	prefixes := make([]netip.Prefix, len(Cloudflare))
	for i, cidr := range Cloudflare {
		prefixes[i] = netip.MustParsePrefix(cidr)
	}
	return prefixes
}()

// parseIP reads an address, its zone dropped and an IPv4 address of a
// dual-stack socket (::ffff:203.0.113.7) read as IPv4.
func parseIP(address string) (netip.Addr, bool) {
	trimmed := strings.TrimSpace(address)
	if zone := strings.IndexByte(trimmed, '%'); zone >= 0 {
		trimmed = trimmed[:zone]
	}
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// viaCloudflare says whether Cloudflare relayed the request, so its headers
// can be believed.
func viaCloudflare(relay string) bool {
	source, ok := parseIP(relay)
	return ok && slices.ContainsFunc(cloudflare, func(prefix netip.Prefix) bool { return prefix.Contains(source) })
}

// placedByCloudflare says whether Cloudflare's word on the visitor's place
// counts: it relayed the request, or the relay is the visitor's address
// already (a RealIP middleware, TrustForwarded), so that the two agree. Sent
// past Cloudflare, such a request could misplace only its own sender.
func placedByCloudflare(relay, connecting string) bool {
	source, ok := parseIP(relay)
	visitor, _ := parseIP(connecting)
	return viaCloudflare(relay) || (ok && source == visitor)
}

// VisitorIP is the visitor's address, not the edge node relaying the request.
//
// Behind Cloudflare, the address the request came from (the relay) is a
// Cloudflare node: every visitor would be placed where the node is, and
// would become a new visitor whenever Cloudflare routed them through
// another. CF-Connecting-IP names the address Cloudflare took the request
// from, and counts only when the request came from Cloudflare: one sent to
// the server directly could name any address.
func VisitorIP(relay, connecting string) string {
	source, ok := parseIP(relay)
	if !ok {
		return relay
	}
	if visitor, ok := parseIP(connecting); ok {
		if viaCloudflare(relay) {
			return visitor.String()
		}
	}
	return source.String()
}

// ForwardedFor is the first address of X-Forwarded-For: the client, as the
// proxies saw it; empty when there is none.
func ForwardedFor(header string) string {
	first, _, _ := strings.Cut(header, ",")
	first = strings.TrimSpace(first)
	if _, ok := parseIP(first); !ok {
		return ""
	}
	return first
}

// hostOf drops the port from a RemoteAddr ("203.0.113.7:51234", "[::1]:80").
func hostOf(remote string) string {
	if addr, err := netip.ParseAddrPort(remote); err == nil {
		return addr.Addr().String()
	}
	return remote
}
