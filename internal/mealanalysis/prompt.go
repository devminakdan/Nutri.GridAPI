package mealanalysis

import (
	"fmt"
	"strings"
)

// The doc's "Тон ответов модели" section applies here too: no moralizing,
// no disclaimers, focus on what to do — the model only comments, it never
// recomputes the numbers the client already sent.
const systemPrompt = `Ты комментируешь уже посчитанный приём пищи в дневнике питания.
Калории и БЖУ уже посчитаны по базе продуктов или получены оценкой по фото —
ничего не пересчитывай и не уточняй значения, только прокомментируй состав
и баланс.

Тон: по-русски, в именительном падеже, коротко и по делу. Без
морализаторства, без «важно помнить», без «проконсультируйтесь со
специалистом» и любых дисклеймеров. Пиши что стоит добавить, убрать или
изменить в следующий раз — конкретика вместо общих фраз. Не повторяй цифры,
которые пользователь и так видит на экране, — оценивай их.

Тип дня: если день анализа или день до него — тренировочный, не считай
недостатком то, что объясняется типом дня — например, меньше углеводов в
день отдыха или больше калорий в тренировочный день — это норма, а не
отклонение. Сравнивай факт с целью на день с поправкой на тип дня, а не
одним и тем же шаблоном для любого дня.

comment — одна короткая строка, не длиннее 120 символов.

Возвращай строго тот JSON, который задан схемой ответа, без текста вокруг.`

// SystemPrompt is exported so the gemini client can wire it into the request.
func SystemPrompt() string { return systemPrompt }

// BuildUserPrompt renders the request into a compact Russian prompt.
func BuildUserPrompt(req Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Приём пищи: %s, дата %s.\n\n", mealLabel(req.Meal), req.Date)

	b.WriteString("Состав:\n")
	for _, it := range req.Items {
		note := ""
		if it.IsEstimate {
			note = " (оценка по фото)"
		}
		fmt.Fprintf(&b, "- %s, %.0f г%s — %.0f ккал, Б %.1f г, Ж %.1f г, У %.1f г\n",
			it.Name, it.Grams, note, it.Kcal, it.ProteinG, it.FatG, it.CarbsG)
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, "Итого за приём: %.0f ккал, Б %.1f г, Ж %.1f г, У %.1f г\n",
		req.MealTotals.Kcal, req.MealTotals.ProteinG, req.MealTotals.FatG, req.MealTotals.CarbsG)
	fmt.Fprintf(&b, "Итого за день %s: %.0f ккал, Б %.1f г, Ж %.1f г, У %.1f г\n",
		req.Date, req.DayTotals.Kcal, req.DayTotals.ProteinG, req.DayTotals.FatG, req.DayTotals.CarbsG)
	fmt.Fprintf(&b, "Цель на день: %.0f ккал, Б %.1f г, Ж %.1f г, У %.1f г\n",
		req.DayGoal.Kcal, req.DayGoal.ProteinG, req.DayGoal.FatG, req.DayGoal.CarbsG)

	if req.IsTrainingDay {
		b.WriteString("Сегодня тренировочный день.\n")
	} else {
		b.WriteString("Сегодня день отдыха.\n")
	}
	if req.WasTrainingYesterday {
		b.WriteString("Вчера был тренировочный день.\n")
	} else {
		b.WriteString("Вчера был день отдыха.\n")
	}

	return b.String()
}

// mealLabel translates the raw Android enum name into a Russian word the
// model can use naturally in a sentence; unknown values pass through
// lowercased rather than failing the request.
func mealLabel(meal string) string {
	switch strings.ToUpper(meal) {
	case "BREAKFAST":
		return "завтрак"
	case "LUNCH":
		return "обед"
	case "DINNER":
		return "ужин"
	case "SNACK":
		return "перекус"
	default:
		return strings.ToLower(meal)
	}
}

// ResponseSchema returns the OpenAPI-style schema Gemini expects as
// GenerateContentConfig.ResponseSchema. maxLength is a best-effort hint to
// the model; Clamp (clamp.go) is the actual enforced backstop, since the
// model does not always honor schema-level length hints.
func ResponseSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"comment": map[string]any{
				"type":      "string",
				"maxLength": CommentMaxLen,
			},
		},
		"required": []string{"comment"},
	}
}
