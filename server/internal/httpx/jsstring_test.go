package httpx

import "testing"

func TestEncodeExtValue(t *testing.T) {
	for in, want := range map[string]string{
		"plain-name_1.0~x.mp4": "plain-name_1.0~x.mp4",
		"!#$&+^`|":             "!#$&+^`|",
		// Safe in a URI component, but not in RFC 8187's attr-char.
		"*'()": "%2A%27%28%29",
		// Allowed in a header token, but not in attr-char either.
		"%":      "%25",
		" \"\\/": "%20%22%5C%2F",
		"ü😀":     "%C3%BC%F0%9F%98%80",
	} {
		if got := EncodeExtValue(in); got != want {
			t.Errorf("EncodeExtValue(%q) = %q, want %q", in, got, want)
		}
	}
}
