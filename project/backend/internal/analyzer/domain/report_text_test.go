package domain

import "testing"

func TestRefreshPresentationForProtectedBranchScore(t *testing.T) {
	report := Report{ReportData: ReportData{Categories: []Category{{
		ID: "ci_cd",
		Metrics: []Metric{{
			Description: "Наличие обязательных проверок CI по правилам основной ветки.",
			Input: MetricInput{ID: "CI_REQUIRED_CHECKS", Status: "partial", Reason: &Reason{
				Code: CIBranchProtectionReason, Message: "Старый текст", CannotConclude: "Старый текст",
			}},
			NormalizedScore: new(100.0),
		}},
	}}}}

	report.RefreshPresentation()

	metric := report.Categories[0].Metrics[0]
	if metric.Description != "Нужно ли пройти проверки CI перед слиянием в основную ветку." ||
		metric.Input.Reason.Message != "Защита ветки учитывается в оценке CI/CD." ||
		metric.Input.Reason.CannotConclude != "GitHub не предоставил настройки обязательных проверок." {
		t.Fatalf("wrong branch protection text: %+v, %+v", metric, metric.Input.Reason)
	}
	raw, _ := metric.Input.RawValue.MarshalJSON()
	if metric.Input.Status != "partial" || string(raw) != "null" ||
		metric.NormalizedScore == nil || *metric.NormalizedScore != 100 {
		t.Fatalf("saved branch protection result changed: %+v, raw=%s", metric, raw)
	}
}

func TestGitHubCILimitMessageDependsOnCollectedRuns(t *testing.T) {
	for _, tc := range []struct {
		name, scope string
		sample      Sample
		want        string
	}{
		{"runs received", ActionsScope, Sample{Collected: new(4)}, "Удалось получить часть запусков GitHub Actions"},
		{"no runs", ActionsScope, Sample{Collected: new(0), Excluded: new(1)}, "Не удалось получить запуски GitHub Actions"},
		{"branch rules", BranchRulesScope, Sample{Collected: new(3)}, "Не удалось получить правила основной ветки"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reason := GitHubCIReasonForSample(tc.scope, GitHubCIRequestLimitCode, tc.sample)
			if reason.Code != GitHubCIRequestLimitCode || reason.Message != tc.want {
				t.Fatalf("unexpected collection message: %+v", reason)
			}
		})
	}
}
