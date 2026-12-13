package linkpreview

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf16"
)

// AppendHTMLEscaped appends s escaped for an HTML attribute value or element
// content: & < > and ". The single quote is left alone; every attribute this
// package writes is double-quoted.
func AppendHTMLEscaped(dst []byte, s string) []byte {
	last := 0
	for i := 0; i < len(s); i++ {
		var repl string
		switch s[i] {
		case '&':
			repl = "&amp;"
		case '<':
			repl = "&lt;"
		case '>':
			repl = "&gt;"
		case '"':
			repl = "&quot;"
		default:
			continue
		}
		dst = append(dst, s[last:i]...)
		dst = append(dst, repl...)
		last = i + 1
	}
	return append(dst, s[last:]...)
}

// Accent colour of embeds: each game keeps a stable hue at a fixed OKLCH
// lightness and chroma; clips without a game share hue 220.
const (
	accentLightness = 0.7
	accentChroma    = 0.15
	accentNoGameHue = 220
)

// AccentColor is the theme-color of a clip embed for a game name (the linked
// game's name, else the clip's free-text game).
func AccentColor(gameName string) string {
	name := strings.TrimSpace(gameName)
	hue := accentNoGameHue
	if name != "" {
		hue = int(StableHash(name) % 360)
	}
	return OKLCHToHex(accentLightness, accentChroma, float64(hue))
}

// StableHash is the web app's string hash, over UTF-16 code units so it agrees
// with JavaScript: h = (h*31 + unit) mod 2^32.
func StableHash(s string) uint32 {
	var h uint32
	for _, r := range s {
		if r1, r2 := utf16.EncodeRune(r); r1 != unicode.ReplacementChar || r2 != unicode.ReplacementChar {
			h = h*31 + uint32(r1)
			h = h*31 + uint32(r2)
			continue
		}
		h = h*31 + uint32(r)
	}
	return h
}

// OKLCHToHex converts an OKLCH colour to lower-case sRGB #rrggbb, through
// OKLab and Björn Ottosson's matrices. Out-of-gamut channels are clipped,
// which is fine for accent colours. It mirrors the web app's oklchToHex so
// both produce the same hex for a hue.
func OKLCHToHex(lightness, chroma, hueDegrees float64) string {
	hue := hueDegrees * math.Pi / 180
	a := chroma * math.Cos(hue)
	b := chroma * math.Sin(hue)

	l := math.Pow(lightness+0.3963377774*a+0.2158037573*b, 3)
	m := math.Pow(lightness-0.1055613458*a-0.0638541728*b, 3)
	s := math.Pow(lightness-0.0894841775*a-1.291485548*b, 3)

	channels := [3]float64{
		4.0767416621*l - 3.3077115913*m + 0.2309699292*s,
		-1.2684380046*l + 2.6097574011*m - 0.3413193965*s,
		-0.0041960863*l - 0.7034186147*m + 1.707614701*s,
	}
	const hexDigits = "0123456789abcdef"
	out := []byte{'#', 0, 0, 0, 0, 0, 0}
	for i, channel := range channels {
		srgb := 12.92 * channel
		if channel > 0.0031308 {
			srgb = 1.055*math.Pow(channel, 1/2.4) - 0.055
		}
		// Math.round: half rounds up.
		v := int(math.Floor(math.Min(1, math.Max(0, srgb))*255 + 0.5))
		out[1+2*i] = hexDigits[v>>4]
		out[2+2*i] = hexDigits[v&15]
	}
	return string(out)
}
