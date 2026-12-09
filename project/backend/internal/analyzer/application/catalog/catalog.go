// Package catalog owns deterministic findings, actions and allowed explanations.
package catalog

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"golang.org/x/text/unicode/norm"
)

const Version = "recommendations-mvp-1.0.0"
const SelectionVersion = "catalog-selection-1.0.0"

type rule struct {
	id, title, consequence, action, benefit, severity, priority, complexity string
}

var rules = []rule{
	{"ACT_COMMIT_FREQ", "Низкая частота коммитов", "Изменения могут поступать нерегулярно.", "Оцените причины редких изменений и согласуйте регулярный план сопровождения.", "Более предсказуемое сопровождение.", "low", "low", "medium"},
	{"ACT_DAYS_SINCE_LAST", "Давно не было коммитов", "Текущее состояние сопровождения требует проверки.", "Проверьте актуальность проекта и обозначьте его статус сопровождения.", "Понятный статус поддержки.", "medium", "middle", "low"},
	{"ACT_TREND", "Снижение активности", "Темп изменений снизился в проверенном окне.", "Проверьте причины снижения активности и актуализируйте план работ.", "Прозрачный план дальнейшего развития.", "low", "low", "medium"},
	{"DOC_README", "Отсутствует README", "Назначение и запуск проекта могут быть непонятны.", "Добавьте корневой README с назначением и инструкцией запуска.", "Упрощение знакомства с проектом.", "medium", "middle", "low"},
	{"DOC_SUPPORT_SHARE", "Неполный набор сопроводительных документов", "Условия использования и участия могут быть неясны.", "Добавьте недостающие LICENSE, CONTRIBUTING.md и CODE_OF_CONDUCT.md.", "Ясные условия использования и участия.", "low", "low", "low"},
	{"TEST_PRESENCE", "Не найдены файловые признаки тестов", "Защита изменений от регрессий требует проверки.", "Добавьте тесты и понятную инструкцию их запуска.", "Возможность проверять изменения на регрессии.", "medium", "middle", "high"},
	{"SEC_SECRETS", "Потенциальный секрет", "Совпадение может указывать на публикацию чувствительных данных. Действительность реквизитов не проверялась.", "Проверьте совпадения и при подтверждении отзовите реквизиты и удалите чувствительные данные из истории.", "Снижение риска использования опубликованных реквизитов.", "high", "high", "high"},
	{"SEC_VULN_RISK", "Известные уязвимости зависимостей", "Используемые версии могут содержать известные уязвимости.", "Проверьте сведения OSV и обновите затронутые зависимости до исправленных совместимых версий.", "Снижение известных рисков зависимостей.", "high", "high", "medium"},
	{"SEC_SAST", "Не найдена настройка SAST", "Статические проверки безопасности могут отсутствовать.", "Добавьте поддерживаемую конфигурацию CodeQL или Semgrep в CI.", "Возможность автоматически находить признаки ошибок безопасности.", "medium", "middle", "medium"},
	{"CI_PRESENT", "Не найдена конфигурация CI", "Автоматическая проверка изменений может отсутствовать.", "Добавьте конфигурацию CI с необходимыми проверками проекта.", "Повторяемая автоматическая проверка изменений.", "medium", "middle", "medium"},
	{"CI_SUCCESS_RATE", "Низкая доля успешных запусков CI", "Автоматические проверки часто завершаются неуспешно.", "Разберите причины неуспешных запусков CI и устраните повторяющиеся сбои.", "Более надёжная обратная связь от CI.", "medium", "middle", "medium"},
	{"CI_REQUIRED_CHECKS", "Нет обязательных CI-проверок", "Изменения могут попадать в основную ветку без обязательных проверок.", "Настройте обязательные status checks для основной ветки.", "Обязательная проверка изменений перед включением в основную ветку.", "medium", "middle", "low"},
}

// Build changes only findings, recommendations and explanation metadata.
// Scores, weights, facts and coverage remain the calculator's responsibility.
func Build(r *domain.ReportData, v domain.Versions, vulnerabilities []domain.Vulnerability) error {
	if v.RecommendationCatalog != Version || v.ExplanationSchema != SelectionVersion || v.Prompt != SelectionVersion {
		return fmt.Errorf("%w: catalog versions", domain.ErrInvalidData)
	}
	findings := []domain.Finding{}
	recommendations := []domain.Recommendation{}
	seen := map[string]bool{}
	for _, spec := range rules {
		for _, category := range r.Categories {
			for _, metric := range category.Metrics {
				if metric.Input.ID != spec.id || metric.Input.Status != "complete" || metric.NormalizedScore == nil {
					continue
				}
				if seen[spec.id] {
					return fmt.Errorf("%w: duplicate catalog metric", domain.ErrInvalidData)
				}
				seen[spec.id] = true
				threshold := 100.0
				if metric.Threshold != nil {
					threshold = *metric.Threshold
				}
				if *metric.NormalizedScore >= threshold {
					continue
				}
				evidence := []string{}
				for _, item := range metric.Input.Evidence {
					if !slices.Contains(evidence, item.ID) {
						evidence = append(evidence, item.ID)
					}
				}
				finding := domain.Finding{ID: spec.id, RuleID: spec.id, Category: category.ID, Title: spec.title,
					Description: fmt.Sprintf("Оценка подтверждённого показателя %s — %g баллов, ниже порога %g.", spec.id, *metric.NormalizedScore, threshold),
					Severity:    spec.severity, PossibleConsequence: spec.consequence, EvidenceIDs: evidence, Vulnerabilities: []domain.Vulnerability{}}
				if spec.id == "SEC_VULN_RISK" {
					finding.Vulnerabilities = append(finding.Vulnerabilities, vulnerabilities...)
					levels := []string{"informational", "low", "medium", "high", "critical"}
					finding.Severity = "informational"
					for _, item := range vulnerabilities {
						if item.Severity != nil && slices.Index(levels, *item.Severity) > slices.Index(levels, finding.Severity) {
							finding.Severity = *item.Severity
						}
					}
				}
				findings = append(findings, finding)
				recommendations = append(recommendations, domain.Recommendation{
					ID: "recommendation:" + spec.id, FindingID: spec.id, Title: spec.title, Action: spec.action,
					ExpectedBenefit: spec.benefit, Priority: spec.priority, Complexity: spec.complexity,
					VariantID: "short", Explanation: spec.consequence,
				})
			}
		}
	}
	slices.SortFunc(findings, compareFindings)
	slices.SortFunc(recommendations, compareRecommendations)
	r.Findings, r.Recommendations = findings, recommendations
	r.Explanation = domain.Explanation{Mode: "deterministic_fallback", FallbackReason: new("ai_not_configured"),
		CatalogVersion: v.RecommendationCatalog, SchemaVersion: v.ExplanationSchema, PromptVersion: v.Prompt}
	if len(findings) == 0 {
		r.Explanation.FallbackReason = new("no_findings")
	}
	return nil
}

var severityRank = map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3, "informational": 4}
var priorityRank = map[string]int{"high": 0, "middle": 1, "low": 2}
var categoryTitle = map[string]string{
	"activity": "Активность и регулярность", "documentation": "Документация",
	"testing": "Тестирование", "security": "Безопасность", "ci_cd": "CI/CD",
}

func titleKey(title string) string { return strings.ToLower(norm.NFC.String(title)) }

func compareFindings(a, b domain.Finding) int {
	return cmp.Or(cmp.Compare(severityRank[a.Severity], severityRank[b.Severity]),
		strings.Compare(titleKey(categoryTitle[a.Category]), titleKey(categoryTitle[b.Category])),
		strings.Compare(titleKey(a.Title), titleKey(b.Title)), strings.Compare(a.ID, b.ID))
}

func compareRecommendations(a, b domain.Recommendation) int {
	return cmp.Or(cmp.Compare(priorityRank[a.Priority], priorityRank[b.Priority]),
		strings.Compare(titleKey(a.Title), titleKey(b.Title)), strings.Compare(a.ID, b.ID))
}

// Variants describes the only texts selectable for an existing pair.
type Variants struct {
	FindingID        string `json:"finding_id"`
	RecommendationID string `json:"recommendation_id"`
	Short            string `json:"short"`
	Expanded         string `json:"expanded"`
}

func Options(r domain.ReportData) []Variants {
	options := []Variants{}
	for _, item := range r.Recommendations {
		for _, f := range r.Findings {
			if f.ID == item.FindingID {
				for _, spec := range rules {
					if spec.id == f.RuleID {
						options = append(options, Variants{FindingID: f.ID, RecommendationID: item.ID, Short: spec.consequence,
							Expanded: spec.title + ". " + spec.consequence + fmt.Sprintf(" Сохранённых оснований: %d. ", len(f.EvidenceIDs)) + spec.benefit})
					}
				}
			}
		}
	}
	return options
}
