package scoring

import (
	"encoding/json"
	"fmt"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

// CICategory calculates scores from the same normalized inputs saved in the snapshot.
func (e *Engine) CICategory(versions domain.Versions, inputs []domain.MetricInput) (domain.Category, error) {
	e, err := e.ForVersions(versions)
	if err != nil {
		return domain.Category{}, err
	}
	for _, cfg := range e.config.Categories {
		if cfg.ID != "ci_cd" {
			continue
		}
		metrics := make([]domain.Metric, 0, len(cfg.Metrics))
		for _, spec := range cfg.Metrics {
			var input domain.MetricInput
			for _, candidate := range inputs {
				if candidate.ID == spec.ID {
					if input.ID != "" {
						return domain.Category{}, invalid("duplicate CI input")
					}
					input = candidate
				}
			}
			metric, err := e.ciMetric(input, spec)
			if err != nil {
				return domain.Category{}, err
			}
			metrics = append(metrics, metric)
		}
		return summarizeCategory(cfg, metrics, "CI/CD", "Проверяем настройку CI, запуски GitHub Actions и правила основной ветки."), nil
	}
	return domain.Category{}, invalid("missing CI category configuration")
}

func (e *Engine) ciMetric(input domain.MetricInput, spec metricConfig) (domain.Metric, error) {
	if err := input.Validate(); err != nil {
		return domain.Metric{}, err
	}
	metric := domain.Metric{Input: input, RuleVersion: e.config.MethodologyVersion,
		Rule: "true → 100, false → 0", Explanation: unscoredExplanation}
	if threshold, ok := e.config.FindingThresholds[spec.ID]; ok {
		metric.Threshold = &threshold
	}
	if spec.Normalization == "share" {
		metric.Rule = "100 × успешные / учитываемые завершённые запуски"
	}
	sampleOnly := spec.ID == "CI_SUCCESS_RATE" && input.Status == "partial"
	version := e.config.ScoringConfigVersion
	provenRequired := spec.ID == "CI_REQUIRED_CHECKS" && input.Status == "partial" &&
		(version == domain.CIRequiredProofScoringVersion || version == domain.CIBranchProtectionScoringVersion)
	if input.Status != "complete" && !sampleOnly && !provenRequired {
		return metric, nil
	}

	raw, _ := input.RawValue.MarshalJSON()
	switch spec.Normalization {
	case "boolean":
		var present *bool
		if input.Unit != "bool" || json.Unmarshal(raw, &present) != nil {
			return domain.Metric{}, invalid("CI boolean raw_value")
		}
		if provenRequired {
			if present != nil && *present {
				metric.NormalizedScore = new(100.0)
				metric.Explanation = "Для оценки достаточно одной подтверждённой обязательной проверки."
			}
			if version == domain.CIBranchProtectionScoringVersion && present == nil &&
				input.Reason != nil && input.Reason.Code == domain.CIBranchProtectionReason {
				metric.NormalizedScore = new(100.0)
				metric.Rule = "Подтверждённая защита ветки при закрытых настройках → 100"
				metric.Explanation = "Балл начислен за защиту основной ветки."
			}
			return metric, nil
		}
		if present == nil {
			return domain.Metric{}, invalid("CI boolean raw_value")
		}
		score := 0.0
		metric.Explanation = "В репозитории не найден файл настройки CI."
		if input.ID == "CI_REQUIRED_CHECKS" {
			metric.Explanation = "Правила основной ветки не требуют обязательных проверок CI."
		}
		if *present {
			score = 100
			metric.Explanation = "В репозитории есть файл настройки CI."
			if input.ID == "CI_REQUIRED_CHECKS" {
				metric.Explanation = "В правилах основной ветки есть обязательные проверки CI."
			}
		}
		metric.NormalizedScore = &score
	case "share":
		var share *float64
		numerator, denominator := input.Sample.Numerator, input.Sample.Denominator
		if err := json.Unmarshal(raw, &share); err != nil {
			return domain.Metric{}, invalid("CI success raw_value")
		}
		if sampleOnly && share == nil {
			return metric, nil
		}
		expected, ok := input.Sample.CIRunSuccessRatio()
		if input.Unit != "ratio" || share == nil || !ok || *share != expected {
			return domain.Metric{}, invalid("CI success sample/raw_value mismatch")
		}
		score := *share * 100
		if sampleOnly {
			metric.SampleScore = &score
			metric.Explanation = domain.CISampleExplanation
		} else {
			metric.NormalizedScore = &score
			metric.Explanation = fmt.Sprintf("Успешно завершились %d из %d запусков, взятых в расчёт.", *numerator, *denominator)
		}
	}
	return metric, nil
}
