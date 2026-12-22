package web

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"sync"

	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/identity"
)

// Markers the web build leaves in index.html for the server.
const (
	nonceMarker     = "__FUNKBILD_CSP_NONCE__"
	headOpenMarker  = "<!-- funkbild:head -->"
	headCloseMarker = "<!-- /funkbild:head -->"
	bootstrapMarker = "<!-- funkbild:bootstrap -->"
)

type slot uint8

const (
	slotEnd slot = iota
	slotHead
	slotBootstrap
)

// Each segment is literal text split at nonce markers, followed by a slot.
type segment struct {
	parts []string
	next  slot
}

type shellTemplate struct {
	plain, withHead []segment
	size            int
}

// Split once at startup. Removing the default metadata can also remove
// a bootstrap marker, so compile both forms independently.
func compileShell(html string) shellTemplate {
	plain := splitShell(html)
	t := shellTemplate{plain: plain, withHead: plain, size: len(html)}
	if prefix, rest, ok := strings.Cut(html, headOpenMarker); ok {
		if _, suffix, ok := strings.Cut(rest, headCloseMarker); ok {
			t.withHead = splitShell(prefix, suffix)
		}
	}
	return t
}

// A clip head fills the gap between sections. Only the first remaining
// bootstrap marker is replaced.
func splitShell(sections ...string) []segment {
	var out []segment
	bootstrap := false
	for i, text := range sections {
		if before, after, ok := strings.Cut(text, bootstrapMarker); ok && !bootstrap {
			out = append(out, segment{strings.Split(before, nonceMarker), slotBootstrap})
			bootstrap = true
			text = after
		}
		next := slotEnd
		if i+1 < len(sections) {
			next = slotHead
		}
		out = append(out, segment{strings.Split(text, nonceMarker), next})
	}
	return out
}

// newNonce returns a fresh CSP nonce. Standard base64 needs no HTML escaping
// inside a double-quoted attribute.
func newNonce() string {
	var raw [16]byte
	rand.Read(raw[:]) //nolint:errcheck // never fails since Go 1.24
	return base64.StdEncoding.EncodeToString(raw[:])
}

var shellBuffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// Don't keep unusually large buffers (a pathological config) in the pool.
const maxPooledBuffer = 1 << 20

// render writes the document into buf, including the clip metadata if present.
func (t *shellTemplate) render(buf *bytes.Buffer, nonce string, head []byte, config identity.PublicAuthConfig) error {
	segs := t.plain
	if len(head) > 0 {
		segs = t.withHead
	}
	buf.Grow(t.size + len(head) + 512)
	for _, seg := range segs {
		for i, part := range seg.parts {
			if i > 0 {
				buf.WriteString(nonce)
			}
			buf.WriteString(part)
		}
		switch seg.next {
		case slotHead:
			buf.Write(head)
		case slotBootstrap:
			// The web app reads the config once at boot and deletes it, which
			// saves a blocking config request on first paint.
			buf.WriteString(`<script nonce="`)
			buf.WriteString(nonce)
			buf.WriteString(`">globalThis.__FUNKBILD_PUBLIC_CONFIG__=`)
			data, err := httpx.AppendJSONValue(buf.AvailableBuffer(), config)
			if err != nil {
				return err
			}
			// encoding/json already escapes U+2028 and U+2029. Only '<' needs
			// extra escaping for a script element. Leave '&' and '>' intact.
			if bytes.IndexByte(data, '<') >= 0 {
				data = bytes.ReplaceAll(data, []byte("<"), []byte(`\u003c`))
			}
			buf.Write(data)
			buf.WriteString(`</script>`)
		}
	}
	return nil
}
