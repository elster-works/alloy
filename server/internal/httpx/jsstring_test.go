package httpx

import "testing"

func TestJSLength(t *testing.T) {
	tests := []struct {
		name, in string
		want     int
	}{
		{"empty", "", 0},
		{"ascii", "funkbild", 8},
		{"latin-1 supplement", "é", 1},
		{"Japanese", "日本", 2},
		{"emoji", "😀", 2},
		{"mixed", "aé😀", 4},
		{"invalid utf-8 byte", "\xff", 1},
		{"two emoji", "😀😀", 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := JSLength(tt.in); got != tt.want {
				t.Errorf("JSLength(%q) = %d, want %d", tt.in, got, tt.want)
			}
		})
	}
}
