package mealanalysis

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClamp(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantLen int  // in runes
		wantEq  bool // true: want == in (after trim), false: want is a prefix
	}{
		{
			name:    "under limit unchanged",
			in:      "Маловато белка для обеда.",
			wantLen: utf8.RuneCountInString("Маловато белка для обеда."),
			wantEq:  true,
		},
		{
			name:    "exactly at limit unchanged",
			in:      strings.Repeat("а", CommentMaxLen),
			wantLen: CommentMaxLen,
			wantEq:  true,
		},
		{
			name:    "over limit truncated to CommentMaxLen runes",
			in:      strings.Repeat("а", CommentMaxLen+50),
			wantLen: CommentMaxLen,
			wantEq:  false,
		},
		{
			name:    "leading/trailing whitespace trimmed",
			in:      "   короткий комментарий   ",
			wantLen: utf8.RuneCountInString("короткий комментарий"),
			wantEq:  false,
		},
		{
			name:    "empty stays empty",
			in:      "",
			wantLen: 0,
			wantEq:  true,
		},
		{
			name:    "multibyte cyrillic not split mid-rune over limit",
			in:      strings.Repeat("ё", CommentMaxLen*2),
			wantLen: CommentMaxLen,
			wantEq:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Clamp(tt.in)

			if !utf8.ValidString(got) {
				t.Fatalf("Clamp(%q) produced invalid UTF-8: %q", tt.in, got)
			}
			gotLen := utf8.RuneCountInString(got)
			if gotLen != tt.wantLen {
				t.Errorf("Clamp(%q) rune len = %d, want %d", tt.in, gotLen, tt.wantLen)
			}
			if gotLen > CommentMaxLen {
				t.Errorf("Clamp(%q) exceeds CommentMaxLen: %d > %d", tt.in, gotLen, CommentMaxLen)
			}
			if tt.wantEq && got != strings.TrimSpace(tt.in) {
				t.Errorf("Clamp(%q) = %q, want unchanged (trimmed)", tt.in, got)
			}
		})
	}
}
