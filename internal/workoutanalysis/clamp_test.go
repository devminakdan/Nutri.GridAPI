package workoutanalysis

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClamp_Verdict(t *testing.T) {
	tests := []struct {
		name    string
		verdict string
		wantLen int
		wantEq  bool
	}{
		{
			name:    "under limit unchanged",
			verdict: "Сильная тренировка, жим лёжа растёт третью неделю подряд.",
			wantLen: utf8.RuneCountInString("Сильная тренировка, жим лёжа растёт третью неделю подряд."),
			wantEq:  true,
		},
		{
			name:    "over limit truncated to VerdictMaxLen runes",
			verdict: strings.Repeat("а", VerdictMaxLen+80),
			wantLen: VerdictMaxLen,
			wantEq:  false,
		},
		{
			name:    "whitespace trimmed",
			verdict: "  вердикт с пробелами  ",
			wantLen: utf8.RuneCountInString("вердикт с пробелами"),
			wantEq:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Clamp(Response{Verdict: tt.verdict, Notes: []string{}}).Verdict

			if !utf8.ValidString(got) {
				t.Fatalf("Clamp() produced invalid UTF-8 verdict: %q", got)
			}
			gotLen := utf8.RuneCountInString(got)
			if gotLen != tt.wantLen {
				t.Errorf("verdict rune len = %d, want %d", gotLen, tt.wantLen)
			}
			if gotLen > VerdictMaxLen {
				t.Errorf("verdict exceeds VerdictMaxLen: %d > %d", gotLen, VerdictMaxLen)
			}
			if tt.wantEq && got != strings.TrimSpace(tt.verdict) {
				t.Errorf("verdict = %q, want unchanged (trimmed)", got)
			}
		})
	}
}

func TestClamp_Notes(t *testing.T) {
	tests := []struct {
		name      string
		notes     []string
		wantCount int
	}{
		{
			name:      "nil notes become empty non-nil slice",
			notes:     nil,
			wantCount: 0,
		},
		{
			name:      "within limit unchanged count",
			notes:     []string{"застой в приседе", "нет данных по планке"},
			wantCount: 2,
		},
		{
			name: "over three notes truncated to first three",
			notes: []string{
				"заметка один", "заметка два", "заметка три", "заметка четыре — лишняя",
			},
			wantCount: MaxNotes,
		},
		{
			name:      "blank note after clamp is dropped",
			notes:     []string{"валидная заметка", "   "},
			wantCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Clamp(Response{Verdict: "ok", Notes: tt.notes}).Notes

			if got == nil {
				t.Fatal("Clamp() left Notes nil, want a non-nil (possibly empty) slice")
			}
			if len(got) != tt.wantCount {
				t.Errorf("len(Notes) = %d, want %d (%v)", len(got), tt.wantCount, got)
			}
			if len(got) > MaxNotes {
				t.Errorf("len(Notes) = %d exceeds MaxNotes = %d", len(got), MaxNotes)
			}
			for _, n := range got {
				if utf8.RuneCountInString(n) > NoteMaxLen {
					t.Errorf("note %q exceeds NoteMaxLen %d", n, NoteMaxLen)
				}
			}
		})
	}
}

func TestClamp_NoteLength(t *testing.T) {
	long := strings.Repeat("ё", NoteMaxLen+40)
	got := Clamp(Response{Verdict: "ok", Notes: []string{long}}).Notes
	if len(got) != 1 {
		t.Fatalf("expected 1 note, got %d", len(got))
	}
	if n := utf8.RuneCountInString(got[0]); n != NoteMaxLen {
		t.Errorf("note rune len = %d, want %d", n, NoteMaxLen)
	}
}
