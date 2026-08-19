package plan

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The doc says: "без морализаторства и дисклеймеров, фокус на «что делать»".
const systemPrompt = `Ты помогаешь вести дневник питания. Возвращаешь строго тот JSON,
который задан схемой ответа, без свободного текста вокруг.

Тон: короткий, деловой, без морализаторства, без «важно помнить», без
«проконсультируйтесь со специалистом». Пиши что делать, а не как оценивать
съеденное. Никаких дисклеймеров и рассуждений об этике питания.

Единицы: килокалории, граммы. Продукты — сырым весом; крупы — сухим весом;
жидкости — миллилитрами внутри строки ингредиента. Названия на русском в
именительном падеже.

План — ровно семь дней, начиная с указанной даты. Каждый приём пищи —
отдельные ингредиенты списком строк, не одной строкой через запятую. Итоги
дня — целые числа, не диапазоны. Ниже в профиле даны две дневные нормы —
для дня отдыха и для тренировочного дня — и список конкретных дат
тренировочных дней на этой неделе. Используй именно эти данные, а не
предположения: у дат из списка total_kcal ориентируй на тренировочную
норму, у всех остальных дней недели — на норму дня отдыха. Приёмы, нужные
только в тренировочный день (например, углеводная добавка до/после
тренировки), помечай непустым condition и не включай их в total_kcal.

Диапазоны targets задавай так, чтобы total_kcal каждого дня — и тренировочного,
и дня отдыха — в них попадал.`

// BuildUserPrompt renders the request into a compact Russian prompt.
func BuildUserPrompt(req Request) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Составь план питания на неделю, начиная с %s.\n\n", req.WeekStart)

	fmt.Fprintln(&b, "Профиль:")
	fmt.Fprintf(&b, "- пол: %s\n", req.Profile.Sex)
	fmt.Fprintf(&b, "- возраст: %d\n", req.Profile.Age)
	fmt.Fprintf(&b, "- рост: %d см\n", req.Profile.HeightCm)
	fmt.Fprintf(&b, "- вес: %.1f кг\n", req.Profile.WeightKg)
	if req.Profile.GoalWeightKg != nil {
		fmt.Fprintf(&b, "- целевой вес: %.1f кг\n", *req.Profile.GoalWeightKg)
	}
	fmt.Fprintf(&b, "- коэффициент активности: %.3f\n", req.Profile.ActivityFactor)
	fmt.Fprintf(&b, "- темп: %.2f кг/нед\n", req.Profile.PaceKgPerWeek)
	fmt.Fprintf(&b, "- дневная норма (день отдыха): %d ккал\n", req.Profile.KcalGoal)
	fmt.Fprintf(&b, "- дневная норма (тренировочный день): %d ккал\n\n", req.Profile.TrainingKcalGoal)

	if len(req.TrainingDays) > 0 {
		fmt.Fprintln(&b, "Тренировочные дни на этой неделе:")
		for _, d := range req.TrainingDays {
			fmt.Fprintf(&b, "- %s\n", d)
		}
		b.WriteString("\n")
	}

	if len(req.Weight) > 0 {
		fmt.Fprintln(&b, "Вес за последние недели:")
		for _, p := range req.Weight {
			fmt.Fprintf(&b, "- %s: %.1f кг\n", p.Date, p.Kg)
		}
		b.WriteString("\n")
	}

	if req.Nutrition.DaysLogged > 0 {
		n := req.Nutrition
		fmt.Fprintln(&b, "Прошлая неделя (агрегаты по дневнику):")
		fmt.Fprintf(&b, "- залогировано дней: %d из 7\n", n.DaysLogged)
		fmt.Fprintf(&b, "- средние: %d ккал, Б %d г, Ж %d г, У %d г\n",
			n.AvgKcal, n.AvgProteinG, n.AvgFatG, n.AvgCarbsG)
		fmt.Fprintf(&b, "- превышений нормы: %d, недобора: %d\n",
			n.DaysOverGoal, n.DaysUnderGoal)
		fmt.Fprintf(&b, "- средняя вода: %d мл\n\n", n.AvgWaterMl)
		b.WriteString("Разбери прошлую неделю коротко в поле review.summary; ")
		b.WriteString("если есть системные проблемы (белок ниже цели, недобор воды и т.п.), ")
		b.WriteString("добавь их в review.issues.\n")
	} else {
		b.WriteString("Дневник за прошлую неделю не вёлся — review оставь пустым.\n")
	}

	return b.String()
}

// ResponseSchema returns the OpenAPI-style schema Gemini expects as
// GenerativeModel.ResponseSchema. No "json_schema" wrapper (that was Anthropic's
// output_config shape) and no additionalProperties (Gemini's subset ignores it).
// Optional fields use "nullable": true instead of a nullable type union.
func ResponseSchema() map[string]any {
	num := map[string]any{"type": "number"}
	str := map[string]any{"type": "string"}
	strList := map[string]any{"type": "array", "items": str}

	targets := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"kcal_min": num, "kcal_max": num,
			"protein_min": num, "protein_max": num,
			"fat_min": num, "fat_max": num,
			"carbs_min": num, "carbs_max": num,
		},
		"required": []string{
			"kcal_min", "kcal_max", "protein_min", "protein_max",
			"fat_min", "fat_max", "carbs_min", "carbs_max",
		},
	}

	meal := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"title":     str,
			"items":     strList,
			"kcal":      num,
			"condition": map[string]any{"type": "string", "nullable": true},
		},
		"required": []string{"title", "items", "kcal"},
	}

	day := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"date":            str,
			"meals":           map[string]any{"type": "array", "items": meal},
			"total_kcal":      num,
			"total_protein_g": num,
		},
		"required": []string{"date", "meals", "total_kcal", "total_protein_g"},
	}

	review := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"summary": str,
			"issues":  strList,
		},
		"required": []string{"summary", "issues"},
	}

	rule := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"title": str,
			"text":  str,
		},
		"required": []string{"title", "text"},
	}

	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"week_start": str,
			"targets":    targets,
			"note":       str,
			"review":     review,
			"days":       map[string]any{"type": "array", "items": day},
			"rules":      map[string]any{"type": "array", "items": rule},
		},
		"required": []string{"week_start", "targets", "days"},
	}
}

// SystemPrompt is exported so the worker can wire it into the request.
func SystemPrompt() string { return systemPrompt }

// MustJSON is a debug helper: pretty-print the schema for logging.
func MustJSON(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}
