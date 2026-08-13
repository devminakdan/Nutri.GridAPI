package workoutanalysis

import "strings"

const (
	// VerdictMaxLen is a hard cap on the single verdict string. The contract
	// only gives a soft target ("ориентир ~150 символов"), not a hard limit
	// like meal comment's "до 120". 220 leaves headroom above the target so
	// a truncation usually lands after a full clause rather than mid-word,
	// while still bounding the worst case. Not validated against a live
	// Gemini sample — revisit if 220 turns out too tight or too loose.
	VerdictMaxLen = 220

	// NoteMaxLen bounds a single note. The contract only says "короткий
	// пункт" without a number; picked to be looser than the meal comment
	// (a note is one clause about one exercise, comment is a whole-meal
	// takeaway) but still clearly "short".
	NoteMaxLen = 160

	// MaxNotes matches the contract's "0–3 коротких пункта".
	MaxNotes = 3
)

// Clamp enforces VerdictMaxLen/NoteMaxLen/MaxNotes as a safety net against a
// model that ignores the prompt's and schema's hints. Same one-shot
// reasoning as mealanalysis.Clamp: no retry-on-invalid, just truncate.
func Clamp(resp Response) Response {
	resp.Verdict = clampRunes(resp.Verdict, VerdictMaxLen)

	if len(resp.Notes) > MaxNotes {
		resp.Notes = resp.Notes[:MaxNotes]
	}
	// Rebuild into a fresh, always-non-nil slice: encodes as "[]" rather
	// than "null" when there are zero notes, and drops any note that
	// clamps down to nothing.
	notes := make([]string, 0, len(resp.Notes))
	for _, n := range resp.Notes {
		if n = clampRunes(n, NoteMaxLen); n != "" {
			notes = append(notes, n)
		}
	}
	resp.Notes = notes

	return resp
}

func clampRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return strings.TrimSpace(string(r[:max]))
}
