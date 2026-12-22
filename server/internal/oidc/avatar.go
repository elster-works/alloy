package oidc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"

	"github.com/elster-works/funkbild/server/internal/remoteimage"
)

// ErrNonPublicAddress: the avatar host is, or resolves to, an address the
// server must not reach. The caller logs it and skips the avatar.
var ErrNonPublicAddress = errors.New("oauth avatar: URL resolves to a non-public address")

// Provider avatars also exclude multicast, reserved, protocol and
// benchmarking ranges in addition to the shared private addresses.
var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("ff00::/8"),
}

func IsPublicAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range nonPublic {
		if p.Contains(addr) {
			return false
		}
	}
	return remoteimage.IsPublicAddress(addr)
}

// AvatarFetcher downloads provider avatars. The avatar URL is an IdP claim
// end users can influence on permissive IdPs, so unless private URLs are
// allowed (FUNKBILD_OAUTH_AVATAR_ALLOW_PRIVATE_URLS, for LAN IdPs) every
// connection may only reach public addresses and redirects are refused.
//
// The check runs on the socket address actually dialled (net.Dialer's
// Control hook), after DNS resolution, so neither a DNS answer that changes
// between a check and the connection (rebinding) nor a literal or mapped IP
// gets past it, and no proxy is used. The hook covers every address the
// dialler falls back to.
type AvatarFetcher struct {
	client *http.Client
}

// NewAvatarFetcher builds a fetcher; allowPrivate is
// env.OAuthAvatarAllowPrivateURLs.
func NewAvatarFetcher(allowPrivate bool) *AvatarFetcher {
	if allowPrivate {
		return newAvatarFetcher(true, nil)
	}
	return newAvatarFetcher(false, IsPublicAddress)
}

// newAvatarFetcher: allowed nil disables the address guard; follow controls
// redirects (followed only when private URLs are allowed in production).
func newAvatarFetcher(follow bool, allowed func(netip.Addr) bool) *AvatarFetcher {
	dialer := &net.Dialer{Timeout: remoteimage.Timeout, KeepAlive: 30 * time.Second}
	if allowed != nil {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !allowed(ap.Addr()) {
				return fmt.Errorf("%w (%s)", ErrNonPublicAddress, address)
			}
			return nil
		}
	}
	transport := remoteimage.Transport(dialer.DialContext, 4)
	return &AvatarFetcher{client: remoteimage.Client(transport, "oauth avatar", follow)}
}

// Fetch downloads an http(s) image of at most maxBytes within ten seconds.
// It fails on a non-2xx status, a content type other than image/*, a
// declared or actual size over maxBytes, a refused redirect, or an address
// the guard refuses (errors.Is(err, ErrNonPublicAddress)).
func (f *AvatarFetcher) Fetch(ctx context.Context, rawURL string, dst io.Writer, maxBytes int64) (remoteimage.Info, error) {
	u, err := url.Parse(rawURL)
	if err != nil || !isHTTPScheme(u.Scheme) || u.Host == "" {
		return remoteimage.Info{}, errors.New("oauth avatar: URL must use http or https")
	}
	info, err := remoteimage.Copy(ctx, f.client, u, dst, maxBytes)
	if errors.Is(err, ErrNonPublicAddress) {
		return remoteimage.Info{}, fmt.Errorf("%w: %s", ErrNonPublicAddress, u.Redacted())
	}
	if err != nil {
		return remoteimage.Info{}, fmt.Errorf("oauth avatar: %w", err)
	}
	return info, nil
}
