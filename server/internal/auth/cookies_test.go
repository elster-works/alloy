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
		{"funkbild_session=abc"},
		{"  funkbild_session = abc  "},
		{"theme=dark; funkbild_session=abc; other=1"},
		{"funkbild_session=\"abc\""},
		{"funkbild_session=\""},
		{"funkbild_session=\"\""},
		{"funkbild_session=a\"b"},
		{"funkbild_session=a\\b; funkbild_session=second"},
		{"funkbild_session=café; funkbild_session=ok"},
		{"funkbild_session"},
		{"funkbild_session="},
		{";;; funkbild_session=x;;"},
		{"funkbild_sessionx=1; xfunkbild_session=2"},
		{"Funkbild_Session=upper"},
		{"theme=dark", "funkbild_session=line2"},
		{"funkbild_session=one", "funkbild_session=two"},
		{"\tfunkbild_session=tab\r"},
		{"funkbild_session=a b"},
		{"funkbild_session=a=b=c"},
		{strings.Repeat("a=1;", 3000) + "funkbild_session=over"},
		{strings.Repeat("a=1;", 2998) + "funkbild_session=at"},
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
	r.Header.Set("Cookie", "theme=dark; funkbild_is_authenticated=true; funkbild_session=0123456789abcdef0123456789abcdef0123456789a")
	c := Cookies{}
	b.ReportAllocs()
	for b.Loop() {
		if c.SessionToken(r) == "" {
			b.Fatal("no token")
		}
	}
}
