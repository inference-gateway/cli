package render

import "testing"

func TestTruncate(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		maxLen int
		suffix []string
		want   string
	}{
		{"short input is untouched", "abc", 10, nil, "abc"},
		{"rune cut, default ellipsis", "héllo wörld", 5, nil, "héllo…"},
		{"explicit suffix", "exit status 2", 4, []string{"... [truncated]"}, "exit... [truncated]"},
		{"suffix ignored when short", "ok", 10, []string{"... [truncated]"}, "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Truncate(tt.in, tt.maxLen, tt.suffix...); got != tt.want {
				t.Errorf("Truncate(%q, %d) = %q, want %q", tt.in, tt.maxLen, got, tt.want)
			}
		})
	}
}
