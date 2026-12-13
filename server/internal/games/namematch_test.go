package games

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestExactNameKey(t *testing.T) {
	tests := []struct{ a, b string }{
		{"Counter-Strike 2", "counter-strike 2"},
		{"  ELDEN RING  ", "elden ring"},
		{"\u00a0Hades\u3000", "hades"},
		{"\u0085Celeste", "celeste"},
	}
	for _, tt := range tests {
		if got := exactNameKey(tt.a); got != tt.b {
			t.Errorf("exactNameKey(%q) = %q, want %q", tt.a, got, tt.b)
		}
	}
	// Punctuation still matters for the exact key.
	if exactNameKey("Half-Life") == exactNameKey("Half Life") {
		t.Errorf("exact key ignores punctuation")
	}
}

func TestNormalizedNameKey(t *testing.T) {
	tests := []struct {
		name, want string
	}{
		// Drop marks before NFKC expands them.
		{"DOOM™ Eternal", "doom eternal"},
		{"Tom Clancy's Rainbow Six® Siege", "tom clancy s rainbow six siege"},
		{"Minecraft©", "minecraft"},
		{"Assassin™s", "assassins"},
		{"Assassin®s", "assassins"},
		// Runs of punctuation and spaces collapse to one space, trimmed.
		{"Half-Life: Alyx", "half life alyx"},
		{"  Ratchet & Clank:   Rift Apart  ", "ratchet clank rift apart"},
		{"S.T.A.L.K.E.R. 2", "s t a l k e r 2"},
		{"Grand Theft Auto V", "grand theft auto v"},
		// NFKC folds compatibility forms (full-width letters, ligatures,
		// superscripts, Roman numerals).
		{"ＦＩＮＡＬ ＦＡＮＴＡＳＹ", "final fantasy"},
		{"Ｆｉｎａｌ\u3000Ｆａｎｔａｓｙ Ⅶ", "final fantasy vii"},
		{"ﬁfa 23", "fifa 23"},
		{"Portal²", "portal2"},
		// Letters of any script and accents survive (NFKC composes).
		{"Pokémon Legends: Arceus", "pokémon legends arceus"},
		{"Pokémon", "pokémon"},
		{"原神", "原神"},
		{"Ведьмак 3: Дикая Охота", "ведьмак 3 дикая охота"},
		{"", ""},
		{"™®©", ""},
		{"®©", ""},
	}
	for _, tt := range tests {
		if got := normalizedNameKey(tt.name); got != tt.want {
			t.Errorf("normalizedNameKey(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
	if normalizedNameKey("Half_Life") != normalizedNameKey("Half-Life") {
		t.Errorf("underscore and dash should normalize alike")
	}
}

func TestUniqueLookupNames(t *testing.T) {
	got := uniqueLookupNames([]string{" Hades ", "", "   ", "HADES", "Celeste", "hades", "Hollow Knight"}, 50)
	want := []string{"Hades", "Celeste", "Hollow Knight"}
	if !slices.Equal(got, want) {
		t.Fatalf("uniqueLookupNames = %q, want %q", got, want)
	}
	if got := uniqueLookupNames([]string{"a", "b", "c"}, 2); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("max not applied: %q", got)
	}
	// Distinct exact keys stay distinct even when they normalize alike.
	if got := uniqueLookupNames([]string{"Half-Life", "Half Life"}, 50); len(got) != 2 {
		t.Fatalf("normalized duplicates merged: %q", got)
	}
}

func TestSlug(t *testing.T) {
	tests := []struct{ name, want string }{
		{"Counter-Strike 2", "counter-strike-2"},
		{"Half-Life: Alyx", "half-life-alyx"},
		{"Pokémon Legends: Arceus", "pokemon-legends-arceus"},
		{"Tom Clancy's Rainbow Six® Siege", "tom-clancy-s-rainbow-six-siege"},
		{"  --Hades--  ", "hades"},
		{"ＦＩＮＡＬ ＦＡＮＴＡＳＹ Ⅶ", "final-fantasy-vii"},
		{"Ærsk", "rsk"}, // Æ has no decomposition, so it is dropped
		{"原神", "game"},
		{"", "game"},
		{"!!!", "game"},
		{"Grand   Theft___Auto", "grand-theft-auto"},
		// Cut at 48 before trimming: a cut ending in a dash loses it.
		{strings.Repeat("a", 47) + " b", strings.Repeat("a", 47)},
		{strings.Repeat("abc ", 20), "abc-abc-abc-abc-abc-abc-abc-abc-abc-abc-abc-abc"},
	}
	for _, tt := range tests {
		if got := Slug(tt.name); got != tt.want {
			t.Errorf("Slug(%q) = %q, want %q", tt.name, got, tt.want)
		}
		if len(Slug(tt.name)) > slugMaxLen {
			t.Errorf("Slug(%q) longer than %d", tt.name, slugMaxLen)
		}
	}
}

func TestPickSlug(t *testing.T) {
	reserved := map[string]struct{}{}
	if got := pickSlug("hades", reserved); got != "hades" {
		t.Fatalf("free base: %q", got)
	}
	reserved["hades"] = struct{}{}
	if got := pickSlug("hades", reserved); got != "hades-variant" {
		t.Fatalf("first collision: %q", got)
	}
	reserved["hades-variant"] = struct{}{}
	reserved["hades-variant-2"] = struct{}{}
	if got := pickSlug("hades", reserved); got != "hades-variant-3" {
		t.Fatalf("third collision: %q", got)
	}
	for i := 3; i < 10_000; i++ {
		reserved["hades-variant-"+strconv.Itoa(i)] = struct{}{}
	}
	got := pickSlug("hades", reserved)
	if !strings.HasPrefix(got, "hades-") || len(got) != len("hades-")+8 || strings.Contains(got, "variant") {
		t.Fatalf("exhausted variants: %q", got)
	}
}

func TestRankSearchResults(t *testing.T) {
	yes := true
	date := int64(1600000000)
	results := []SearchResult{
		{ID: 1, Name: "Hades II Soundtrack", Types: []string{"dlc"}},
		{ID: 2, Name: "Hades II", Verified: &yes, Types: []string{"game"}, ReleaseDate: &date},
		{ID: 3, Name: "The Hades Mod", Types: []string{"MOD"}},
		{ID: 4, Name: "Hades® II"},
		{ID: 7, Name: "Hades™ II"},
		{ID: 5, Name: "Unrelated"},
		{ID: 6, Name: "Unrelated Too"},
	}
	got := rankSearchResults(results, " hades ii ")
	var ids []int32
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	// Trademark variants tie and retain upstream order.
	want := []int32{2, 4, 7, 1, 5, 6, 3}
	if !slices.Equal(ids, want) {
		t.Fatalf("ranked ids = %v, want %v", ids, want)
	}
	if out := rankSearchResults(results, "®:"); out[0].ID != 1 {
		t.Fatalf("empty normalized query must keep upstream order")
	}
}

func TestNormalizeSearchText(t *testing.T) {
	tests := map[string]string{
		"Pokémon® Legends: Arceus": "pokemon legends arceus",
		"Pokémon™":                 "pokemon",
		"  Half-Life 2  ":          "half life 2",
		"原神 Genshin":               "genshin",
		"Ærsk":                     "rsk",
	}
	for in, want := range tests {
		if got := normalizeSearchText(in); got != want {
			t.Errorf("normalizeSearchText(%q) = %q, want %q", in, got, want)
		}
	}
}
