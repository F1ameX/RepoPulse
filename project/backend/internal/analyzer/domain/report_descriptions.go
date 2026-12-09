package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

type metricText struct {
	description string
	finding     string
}

var metricTexts = map[string]metricText{
	"ACT_COMMIT_FREQ": {
		"Среднее число коммитов в основной ветке за неделю в пределах периода анализа.",
		"За период анализа в основной ветке было мало коммитов.",
	},
	"ACT_DAYS_SINCE_LAST": {
		"Число полных суток с последнего коммита основной ветки до момента оценки.",
		"Последний коммит основной ветки сделан давно.",
	},
	"ACT_TREND": {
		"Изменение числа коммитов в основной ветке при сравнении более свежих и предыдущих недель.",
		"Взвешенное число коммитов в более свежих неделях ниже, чем в предыдущих.",
	},
	"DOC_README": {
		"Наличие файла README в корне репозитория.",
		"В корне репозитория не найден файл README.",
	},
	"DOC_SUPPORT_SHARE": {
		"Доля найденных сопроводительных документов среди трёх видов — лицензии, инструкции для участников и кодекса поведения.",
		"Лицензия, инструкция для участников и кодекс поведения представлены не в полном объёме.",
	},
	"TEST_PRESENCE": {
		"Наличие файлов и каталогов с признаками тестов в дереве репозитория.",
		"В дереве репозитория не найдены файлы или каталоги с признаками тестов.",
	},
	"SEC_SECRETS": {
		"Совпадения с шаблонами потенциальных секретов в истории Git.",
		"В истории Git найдены совпадения с шаблонами потенциальных секретов.",
	},
	"SEC_VULN_RISK": {
		"Суммарный риск уязвимостей прямых зависимостей по данным OSV с учётом их серьёзности.",
		"В проверенных версиях прямых зависимостей найдены известные уязвимости.",
	},
	"SEC_SAST": {
		"Наличие настройки статического анализа безопасности, например CodeQL или Semgrep.",
		"Поддерживаемая настройка статического анализа безопасности не найдена.",
	},
	"CI_PRESENT": {
		"Наличие поддерживаемой конфигурации для автоматических проверок в репозитории.",
		"В дереве репозитория не найдена поддерживаемая конфигурация CI.",
	},
	"CI_SUCCESS_RATE": {
		"Доля успешных запусков GitHub Actions среди учитываемых завершённых запусков за период анализа.",
		"За период анализа доля успешных запусков GitHub Actions была низкой.",
	},
	"CI_REQUIRED_CHECKS": {
		"Наличие обязательных проверок CI по правилам основной ветки.",
		"Правила для основной ветки не требуют обязательных проверок CI.",
	},
}

func (input MetricInput) FindingDescription() string {
	numerator, denominator := input.Sample.Numerator, input.Sample.Denominator
	switch input.ID {
	case "DOC_SUPPORT_SHARE":
		if numerator != nil && denominator != nil {
			return fmt.Sprintf("Найдено %d из %d видов сопроводительных документов. Проверяются лицензия, инструкция для участников и кодекс поведения.", *numerator, *denominator)
		}
	case "ACT_COMMIT_FREQ":
		if numerator != nil {
			return fmt.Sprintf("Число коммитов основной ветки за период анализа — %d.", *numerator)
		}
	case "ACT_DAYS_SINCE_LAST":
		var days *int
		if body, err := input.RawValue.MarshalJSON(); err == nil && json.Unmarshal(body, &days) == nil && days != nil {
			return fmt.Sprintf("Число полных суток с последнего коммита основной ветки — %d.", *days)
		}
	case "SEC_SECRETS":
		if denominator != nil {
			return fmt.Sprintf("Число совпадений с шаблонами потенциальных секретов в истории Git — %d.", *denominator)
		}
	case "CI_SUCCESS_RATE":
		if numerator != nil && denominator != nil {
			return fmt.Sprintf("Число успешных запусков GitHub Actions — %d из %d учитываемых.", *numerator, *denominator)
		}
	}
	return metricTexts[input.ID].finding
}

// PopulateDescriptions also updates findings saved with the previous catalog template.
func (r *ReportData) PopulateDescriptions() {
	for i := range r.Categories {
		category := &r.Categories[i]
		for j := range category.Metrics {
			metric := &category.Metrics[j]
			if metric.Description == "" {
				metric.Description = metricTexts[metric.Input.ID].description
			}
			for k := range r.Findings {
				finding := &r.Findings[k]
				if finding.Category == category.ID && finding.RuleID == metric.Input.ID &&
					strings.HasPrefix(finding.Description, "Оценка подтверждённого показателя "+finding.RuleID+" — ") {
					finding.Description = metric.Input.FindingDescription()
				}
			}
		}
	}
}
