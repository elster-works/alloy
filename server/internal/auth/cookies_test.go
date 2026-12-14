package auth

import (
	"net/http"
	"strings"
	"testing"
)

// read must agree with net/http's r.Cookie on every header, valid or not.
func TestReadMatchesRequestCookie(t *testing.T) {
	headers := [][]string{
		nil,
		{""},
		{"alloy_session=abc"},
		{"  alloy_session = abc  "},
		{"theme=dark; alloy_session=abc; other=1"},
		{"alloy_session=\"abc\""},
		{"alloy_session=\""},
		{"alloy_session=\"\""},
		{"alloy_session=a\"b"},
		{"alloy_session=a\\b; alloy_session=second"},
		{"alloy_session=café; alloy_session=ok"},
		{"alloy_session"},
		{"alloy_session="},
		{";;; alloy_session=x;;"},
		{"alloy_sessionx=1; xalloy_session=2"},
		{"Alloy_Session=upper"},
		{"theme=dark", "alloy_session=line2"},
		{"alloy_session=one", "alloy_session=two"},
		{"\talloy_session=tab\r"},
		{"alloy_session=a b"},
		{"alloy_session=a=b=c"},
		{strings.Repeat("a=1;", 3000) + "alloy_session=over"},
		{strings.Repeat("a=1;", 2998) + "alloy_session=at"},
	}
	for _, lines := range headers {
		r, _ := http.NewRequest("GET", "/", nil)
		for _, line := range lines {
			r.Header.Add("Cookie", line)
		}
		want := ""
		if c, err := r.Cookie(SessionCookie); err == nil {
			want = c.Value
		}
		if got := read(r, SessionCookie); got != want {
			t.Errorf("read(%q) = %q, r.Cookie gives %q", lines, got, want)
		}
	}
}

func BenchmarkSessionToken(b *testing.B) {
	r, _ := http.NewRequest("GET", "/", nil)
	r.Header.Set("Cookie", "theme=dark; alloy_is_authenticated=true; alloy_session=0123456789abcdef0123456789abcdef0123456789a")
	c := Cookies{}
	b.ReportAllocs()
	for b.Loop() {
		if c.SessionToken(r) == "" {
			b.Fatal("no token")
		}
	}
}
