package workoutanalysis

import (
	"fmt"
	"strings"
)

// Same tone rule as mealanalysis and internal/plan: the doc's "Тон ответов
// модели" section applies — no moralizing, no disclaimers, focus on
// specifics. The model only comments on a trend, it never recomputes sets.
const systemPrompt = `Ты анализируешь одну завершённую тренировку в дневнике тренировок.
Подходы за сегодня и история по каждому упражнению уже даны — ничего не
пересчитывай, оценивай тренд: растёт рабочий вес или число повторений,
стоит на месте или падает по сравнению с историей.

Тон: по-русски, в именительном падеже, без морализаторства, без «важно
помнить», без «проконсультируйтесь со специалистом» и любых дисклеймеров.
Конкретика вместо общих фраз: называй конкретное упражнение и что именно
изменилось (вес, повторения, число подходов), а не «есть прогресс» без
деталей.

verdict — одна строка с общим итогом тренировки, ориентир ~150 символов.
notes — от 0 до 3 коротких пунктов с конкретными наблюдениями по отдельным
упражнениям (прогресс, застой, отсутствие истории и т.п.). Если сказать
нечего сверх общего вердикта, верни пустой список — не выдумывай наблюдения.

Возвращай строго тот JSON, который задан схемой ответа, без текста вокруг.`

// SystemPrompt is exported so the gemini client can wire it into the request.
func SystemPrompt() string { return systemPrompt }

// BuildUserPrompt renders the request into a compact Russian prompt.
func BuildUserPrompt(req Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Тренировка %s, длительность %d мин.\n\n", req.Date, req.DurationMin)

	for _, ex := range req.Exercises {
		fmt.Fprintf(&b, "Упражнение: %s (группа %s, оборудование %s, тип %s)\n",
			ex.Name, ex.MuscleGroup, ex.Equipment, ex.Kind)
		fmt.Fprintf(&b, "Подходы сегодня: %s\n", formatSets(ex.Sets))

		if len(ex.History) == 0 {
			b.WriteString("История: нет прошлых тренировок с этим упражнением.\n")
		} else {
			b.WriteString("История (от новых к старым):\n")
			for _, h := range ex.History {
				fmt.Fprintf(&b, "- %s: %s\n", h.Date, formatSets(h.Sets))
			}
		}
		b.WriteString("\n")
	}

	return b.String()
}

// formatSets renders a list of sets as a "; "-separated summary.
func formatSets(sets []SetLog) string {
	if len(sets) == 0 {
		return "нет данных"
	}
	parts := make([]string, 0, len(sets))
	for _, s := range sets {
		parts = append(parts, formatSet(s))
	}
	return strings.Join(parts, "; ")
}

// formatSet renders whichever fields are populated on a single set. It does
// not switch on Exercise.Kind — the contract says not all fields are always
// present together, so formatting from what's actually there stays correct
// even if kind and populated fields ever disagree.
func formatSet(s SetLog) string {
	var parts []string
	if s.WeightKg != nil {
		parts = append(parts, fmt.Sprintf("%.1f кг", *s.WeightKg))
	}
	if s.Reps != nil {
		parts = append(parts, fmt.Sprintf("%d повт.", *s.Reps))
	}
	if s.Seconds != nil {
		parts = append(parts, fmt.Sprintf("%d с", *s.Seconds))
	}
	if s.Meters != nil {
		parts = append(parts, fmt.Sprintf("%.0f м", *s.Meters))
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, ", ")
}

// ResponseSchema returns the OpenAPI-style schema Gemini expects as
// GenerateContentConfig.ResponseSchema. maxLength/maxItems are best-effort
// hints to the model; Clamp (clamp.go) is the actual enforced backstop,
// since the model does not always honor schema-level length hints.
func ResponseSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"verdict": map[string]any{
				"type":      "string",
				"maxLength": VerdictMaxLen,
			},
			"notes": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":      "string",
					"maxLength": NoteMaxLen,
				},
				"maxItems": MaxNotes,
			},
		},
		"required": []string{"verdict", "notes"},
	}
}
