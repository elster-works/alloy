package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"syscall"

	"github.com/elster-works/funkbild/server/internal/remoteimage"
)

const remoteImageMaxBytes = 10 << 20

// IsPublicAddress also checks scoped IPv6 addresses without their zone.
func IsPublicAddress(addr netip.Addr) bool {
	return remoteimage.IsPublicAddress(addr.WithZone(""))
}

// resolver is the DNS resolver the guard uses; tests replace it.
var resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
} = net.DefaultResolver

// errNonPublic is wrapped by every refusal of a non-public address.
var errNonPublic = errors.New("does not resolve to a public address")

// resolvePublic resolves host and fails unless every address is public.
func resolvePublic(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		if !IsPublicAddress(addr) {
			return nil, fmt.Errorf("%s %w", host, errNonPublic)
		}
		return []netip.Addr{addr}, nil
	}
	addrs, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%s %w", host, errNonPublic)
	}
	for _, addr := range addrs {
		if !IsPublicAddress(addr) {
			return nil, fmt.Errorf("%s %w", host, errNonPublic)
		}
	}
	return addrs, nil
}

// guardedDial resolves the host itself, refuses it unless every address is
// public, and connects to exactly the addresses it checked, so a DNS answer
// that changes between a pre-flight check and the connection (rebinding)
// cannot slip through. The socket's Control hook checks the final address
// once more.
func guardedDial(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addrs, err := resolvePublic(ctx, host)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: remoteimage.Timeout, Control: publicOnlyControl}
	var firstErr error
	for _, addr := range addrs {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.String(), port))
		if err == nil {
			return conn, nil
		}
		if firstErr == nil {
			firstErr = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, firstErr
}

// publicOnlyControl runs just before connect(2) with the literal address.
func publicOnlyControl(_, address string, _ syscall.RawConn) error {
	addrPort, err := netip.ParseAddrPort(address)
	if err != nil || !IsPublicAddress(addrPort.Addr()) {
		return fmt.Errorf("%s %w", address, errNonPublic)
	}
	return nil
}

// Separate connection pools keep open requests out of the guarded path.
var (
	guardedTransport = remoteimage.Transport(guardedDial, 8)
	openTransport    = remoteimage.Transport((&net.Dialer{Timeout: remoteimage.Timeout}).DialContext, 8)
)

// RemoteImageOptions configures FetchRemoteImage.
type RemoteImageOptions struct {
	// Label prefixes error messages, e.g. "oauth avatar".
	Label string
	// MaxBytes caps the download; zero means 10 MiB.
	MaxBytes int64
	// AllowPrivate lifts the public-address rule, for deployments whose
	// identity provider serves avatars from the LAN.
	AllowPrivate bool
	// RefuseRedirects fails on any redirect instead of following up to five
	// (each re-checked by the guarded dial).
	RefuseRedirects bool
}

// FetchRemoteImage downloads an http(s) image into dst, bounded by a 10s
// timeout and opts.MaxBytes, and returns its media type (lowercase, no
// parameters). Unless AllowPrivate is set, every connection, including each
// followed redirect, may only reach public addresses. On error dst may hold
// a partial body; the caller discards it.
func FetchRemoteImage(ctx context.Context, rawURL string, dst io.Writer, opts RemoteImageOptions) (string, error) {
	label := opts.Label
	if label == "" {
		label = "remote image"
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = remoteImageMaxBytes
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("%s: invalid URL: %w", label, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%s: URL must use http or https", label)
	}

	transport := guardedTransport
	if opts.AllowPrivate {
		transport = openTransport
	}
	client := remoteimage.Client(transport, label, !opts.RefuseRedirects)
	info, err := remoteimage.Copy(ctx, client, u, dst, maxBytes)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return "", fmt.Errorf("%s: %w", label, err)
	}
	return info.ContentType, nil
}
