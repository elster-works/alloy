package httpx

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
)

// ClientIPResolver finds the client address as far as trusted proxies vouch
// for it. Forwarding headers count only when the socket peer is a trusted
// proxy; then X-Forwarded-For is walked right to left, skipping trusted hops,
// so a client cannot pick its own address by prepending entries.
type ClientIPResolver struct {
	trusted []netip.Prefix
	log     *slog.Logger
	warned  sync.Once
}

// NewClientIPResolver trusts the given proxy addresses and ranges.
func NewClientIPResolver(trusted []netip.Prefix, log *slog.Logger) *ClientIPResolver {
	return &ClientIPResolver{trusted: trusted, log: log}
}

func (c *ClientIPResolver) isTrusted(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, prefix := range c.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func parseIP(value string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// joinedHeader returns every line of a header as one comma-separated list.
// A proxy may add its own X-Forwarded-For line instead of appending to the
// client's; reading only the first line would then trust what the client
// wrote.
func joinedHeader(h http.Header, name string) string {
	values := h.Values(name)
	switch len(values) {
	case 0:
		return ""
	case 1:
		return values[0]
	}
	return strings.Join(values, ",")
}

// ClientIP returns the request's client address, or "" when the socket
// address is unknown.
func (c *ClientIPResolver) ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	nearest, ok := parseIP(host)
	if !ok {
		return ""
	}
	forwardedFor := joinedHeader(r.Header, "X-Forwarded-For")
	if !c.isTrusted(nearest) {
		if strings.TrimSpace(forwardedFor) != "" {
			// Behind a reverse proxy that is not listed, every request looks
			// like it comes from the proxy, so all clients share one
			// rate-limit bucket. Clients can send the header themselves too,
			// so say it only once.
			c.warned.Do(func() {
				c.log.Warn("ignoring X-Forwarded-For from " + nearest.String() +
					", which is not in FUNKBILD_TRUSTED_PROXIES. If Funkbild runs behind a reverse proxy, " +
					"add its address there; until then rate limits and session addresses use the proxy's address.")
			})
		}
		return nearest.String()
	}

	if strings.TrimSpace(strings.ReplaceAll(forwardedFor, ",", "")) == "" {
		if realIP, ok := parseIP(joinedHeader(r.Header, "X-Real-Ip")); ok {
			return realIP.String()
		}
		return nearest.String()
	}
	hops := strings.Split(forwardedFor, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		addr, ok := parseIP(hops[i])
		// An unparseable hop ends the chain the trusted proxies vouch for.
		if !ok {
			return nearest.String()
		}
		if !c.isTrusted(addr) {
			return addr.String()
		}
		nearest = addr
	}
	return nearest.String()
}
