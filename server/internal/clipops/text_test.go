package clipops

import (
	"strings"
	"testing"

	"github.com/zekurio/alloy/server/internal/httpx"
)

func TestTextLength(t *testing.T) {
	cases := map[string]int{"abc": 3, "é": 1, "😀": 2, "日本": 2, "": 0}
	for in, want := range cases {
		if got := httpx.JSLength(in); got != want {
			t.Errorf("httpx.JSLength(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestUpdateValidation(t *testing.T) {
	req := UpdateRequest{}
	req.Title.Set, req.Title.Value = true, "\u0085"+strings.Repeat("😀", 50)+"\u3000" // 100 code units
	req.Description.Set, req.Description.Value = true, "   "
	req.GameID.Set, req.GameID.Null = true, true
	req.MentionedUserIDs.Set = true
	req.MentionedUserIDs.Value = []string{"0B5C1A52-8F6E-4D3C-9A1B-2C3D4E5F6A7B"}
	u, err := req.validate()
	if err != nil {
		t.Fatal(err)
	}
	if u.title == nil || !u.descriptionSet || u.description != nil || !u.gameSet || u.gameID != nil ||
		len(u.mentions) != 1 || u.mentions[0] != "0b5c1a52-8f6e-4d3c-9a1b-2c3d4e5f6a7b" {
		t.Fatalf("update = %+v", u)
	}
	req.Title.Value += "x"
	if _, err := req.validate(); err == nil {
		t.Fatal("101-unit title accepted")
	}
}

func TestMentionCandidates(t *testing.T) {
	got := mentionCandidates([]string{"b", "a", "b", "me", "c"}, "me")
	if strings.Join(got, ",") != "b,a,c" {
		t.Fatalf("mentionCandidates = %v", got)
	}
}

func TestTrimValidation(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		req TrimRequest
		ok  bool
	}{
		{TrimRequest{f(0), f(1000)}, true},
		{TrimRequest{f(0), f(999)}, false},
		{TrimRequest{f(-1), f(5000)}, false},
		{TrimRequest{f(0.5), f(5000)}, false},
		{TrimRequest{f(0), f(0)}, false},
		{TrimRequest{nil, f(5000)}, false},
		{TrimRequest{f(0), f(1 << 54)}, false},
	}
	for _, tc := range cases {
		if _, _, err := tc.req.validate(); (err == nil) != tc.ok {
			t.Errorf("validate(%v, %v) err = %v", tc.req.StartMs, tc.req.EndMs, err)
		}
	}
}
