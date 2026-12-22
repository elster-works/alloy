// Package remoteimage streams bounded HTTP image downloads. Callers supply
// the dialer that enforces their own address policy.
package remoteimage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const Timeout = 10 * time.Second

// privatePrefixes is address space an attacker-influenced URL must never
// reach from the server: unspecified, RFC 1918/6598 private, loopback,
// link-local and IPv6 unique-local. IPv4-mapped IPv6 (a classic guard
// bypass encoding) is unwrapped to its IPv4 address before the check.
var privatePrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
}

// IsPublicAddress reports whether addr is outside privatePrefixes.
func IsPublicAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return false
	}
	for _, prefix := range privatePrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// Transport deliberately leaves Proxy nil so dial checks see the target.
func Transport(dial func(context.Context, string, string) (net.Conn, error), maxIdle int) *http.Transport {
	return &http.Transport{
		DialContext:           dial,
		TLSHandshakeTimeout:   Timeout,
		ResponseHeaderTimeout: Timeout,
		MaxIdleConns:          maxIdle,
		IdleConnTimeout:       30 * time.Second,
		ForceAttemptHTTP2:     true,
	}
}

func Client(transport *http.Transport, label string, follow bool) *http.Client {
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			switch {
			case !follow:
				return fmt.Errorf("%s: redirect refused", label)
			case len(via) > 5:
				return fmt.Errorf("%s: too many redirects", label)
			case req.URL.Scheme != "http" && req.URL.Scheme != "https":
				return fmt.Errorf("%s: URL must use http or https", label)
			}
			return nil
		},
	}
}

type Info struct {
	Size        int64
	ContentType string
}

// Copy checks the response status, declared media type and both declared
// and actual sizes. On error the caller discards any partial body.
func Copy(ctx context.Context, client *http.Client, u *url.URL, dst io.Writer, maxBytes int64) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return Info{}, err
	}
	req.Header.Set("Accept", "image/*")
	req.Header.Set("User-Agent", "Funkbild")
	res, err := client.Do(req)
	if err != nil {
		return Info{}, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return Info{}, fmt.Errorf("fetch failed with status %d", res.StatusCode)
	}
	contentType := strings.ToLower(res.Header.Get("Content-Type"))
	if !strings.HasPrefix(contentType, "image/") {
		return Info{}, errors.New("expected image content type")
	}
	if res.ContentLength > maxBytes {
		return Info{}, errors.New("image exceeds byte limit")
	}
	n, err := io.Copy(dst, io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return Info{}, err
	}
	if n > maxBytes {
		return Info{}, errors.New("image exceeds byte limit")
	}
	mediaType, _, _ := strings.Cut(contentType, ";")
	return Info{Size: n, ContentType: strings.TrimSpace(mediaType)}, nil
}
