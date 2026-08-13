package gemini

func dishSchema() map[string]any {
	num := map[string]any{"type": "number"}
	str := map[string]any{"type": "string"}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"items": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":             str,
						"grams":            num,
						"kcal_per_100g":    num,
						"carbs_per_100g":   num,
						"protein_per_100g": num,
						"fat_per_100g":     num,
					},
					"required": []string{
						"name", "grams", "kcal_per_100g",
						"carbs_per_100g", "protein_per_100g", "fat_per_100g",
					},
				},
			},
		},
		"required": []string{"items"},
	}
}

func labelSchema() map[string]any {
	num := map[string]any{"type": "number"}
	str := map[string]any{"type": "string"}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":             str,
			"kcal_per_100g":    num,
			"carbs_per_100g":   num,
			"protein_per_100g": num,
			"fat_per_100g":     num,
		},
		"required": []string{
			"name", "kcal_per_100g", "carbs_per_100g",
			"protein_per_100g", "fat_per_100g",
		},
	}
}

const dishPrompt = `Ты помогаешь вести дневник питания. На фотографии — блюдо или тарелка с едой.

Перечисли отдельные продукты, которые видишь, по-русски и в именительном падеже
(например «гречка отварная», «куриная грудка», «огурец»). Для каждого оцени вес
порции в граммах по видимому объёму и приведи справочные значения на 100 г.

Правила:
— считай только съедобное; посуду, приборы и упаковку игнорируй;
— соусы и масло учитывай отдельной позицией, если они заметны;
— если блюдо составное и разделить его нельзя, дай одну позицию с общим весом;
— оценивай честно: лучше приблизительный вес, чем пропущенный продукт;
— если еды на фото нет, верни пустой список.`

const labelPrompt = `На фотографии — упаковка продукта с таблицей пищевой ценности.

Считай название продукта и значения на 100 г: калорийность, углеводы, белки, жиры.

Правила:
— бери колонку «на 100 г», а не «на порцию»;
— если значения даны в кДж, переведи в ккал (1 ккал = 4,184 кДж);
— название приведи по-русски, кратко, без рекламных слов;
— если какое-то значение не читается, поставь 0.`
