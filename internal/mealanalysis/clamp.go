package mealanalysis

import "strings"

// CommentMaxLen is the hard cap from the contract ("до 120 символов").
const CommentMaxLen = 120

// Clamp enforces CommentMaxLen as a safety net against a model that ignores
// the prompt's and schema's length hints. Unlike internal/plan there is no
// retry-on-invalid here — the button is one-shot, so we truncate instead of
// calling Gemini again. Counted in runes so a multibyte Cyrillic character
// is never cut in half.
func Clamp(comment string) string {
	c := strings.TrimSpace(comment)
	r := []rune(c)
	if len(r) <= CommentMaxLen {
		return c
	}
	return strings.TrimSpace(string(r[:CommentMaxLen]))
}
