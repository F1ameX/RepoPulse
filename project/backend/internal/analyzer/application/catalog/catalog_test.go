package catalog

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

func versions() domain.Versions {
	return domain.Versions{RecommendationCatalog: Version, ExplanationSchema: SelectionVersion, Prompt: SelectionVersion}
}
func control(t *testing.T) domain.ReportData {
	t.Helper()
	report := domain.ReportData{OverallScore: new(42.0)}
	for _, spec := range rules {
		report.Categories = append(report.Categories, domain.Category{ID: "category:" + spec.id, Metrics: []domain.Metric{{
			Input:           domain.MetricInput{ID: spec.id, Status: "complete", Evidence: []domain.Evidence{{ID: spec.id + ":one"}, {ID: spec.id + ":two"}}},
			NormalizedScore: new(0.0), Threshold: new(50.0),
		}}})
	}
	if err := Build(&report, versions(), nil); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestTwelveRuleBoundaries(t *testing.T) {
	report := control(t)
	if len(report.Findings) != 12 || len(report.Recommendations) != 12 {
		t.Fatal("catalog size")
	}
	if *report.OverallScore != 42 {
		t.Fatal("catalog changed score")
	}
	for index, spec := range rules {
		t.Run(spec.id, func(t *testing.T) {
			description := report.Categories[index].Metrics[0].Description
			findingDescription := report.Findings[index].Description
			if description == "" || findingDescription == "" || strings.Contains(findingDescription, spec.id) {
				t.Fatalf("missing user-facing text for %s", spec.id)
			}
			for _, tc := range []struct {
				status string
				score  *float64
				count  int
			}{
				{"complete", new(49.0), 1}, {"complete", new(50.0), 0}, {"complete", new(100.0), 0},
				{"partial", new(0.0), 0}, {"unavailable", nil, 0}, {"not_applicable", nil, 0},
			} {
				r := domain.ReportData{Categories: []domain.Category{{ID: spec.id, Metrics: []domain.Metric{report.Categories[index].Metrics[0]}}}}
				r.Categories[0].Metrics[0].Input.Status = tc.status
				r.Categories[0].Metrics[0].NormalizedScore = tc.score
				if err := Build(&r, versions(), nil); err != nil {
					t.Fatal(err)
				}
				if len(r.Findings) != tc.count || len(r.Recommendations) != tc.count {
					t.Fatalf("status %s score %v", tc.status, tc.score)
				}
				if tc.count == 1 {
					f, rec := r.Findings[0], r.Recommendations[0]
					if f.RuleID != spec.id || len(f.EvidenceIDs) != 2 || rec.FindingID != f.ID || rec.Action != spec.action ||
						rec.ExpectedBenefit != spec.benefit || rec.Priority != spec.priority || rec.Complexity != spec.complexity {
						t.Fatal("catalog linkage")
					}
				}
			}
		})
	}
}

func selections(r domain.ReportData) string {
	var items []selection
	for _, pair := range r.Recommendations {
		items = append(items, selection{pair.FindingID, pair.ID, "expanded"})
	}
	body, _ := json.Marshal(struct {
		Items []selection `json:"explanation_selections"`
	}{items})
	return string(body)
}

func TestSelectionIsAtomicAndStrict(t *testing.T) {
	baseline := control(t)
	valid := selections(baseline)
	var decoded map[string]any
	_ = json.Unmarshal([]byte(valid), &decoded)
	items := decoded["explanation_selections"].([]any)
	mutate := func(f func(map[string]any)) string {
		var d map[string]any
		_ = json.Unmarshal([]byte(valid), &d)
		f(d)
		b, _ := json.Marshal(d)
		return string(b)
	}
	bad := []string{
		"", "null", "[]", valid + "{}", strings.Replace(valid, "explanation_selections", "EXPLANATION_SELECTIONS", 1), strings.Replace(valid, "variant_id", "VARIANT_ID", 1), strings.Replace(valid, "expanded", "free text", 1),
		strings.Replace(valid, baseline.Recommendations[0].ID, baseline.Recommendations[1].ID, 1),
		mutate(func(d map[string]any) { d["score"] = 100 }),
		mutate(func(d map[string]any) { d["explanation_selections"] = items[:11] }),
		mutate(func(d map[string]any) { d["explanation_selections"] = append(items, items[0]) }),
		mutate(func(d map[string]any) { a := d["explanation_selections"].([]any); a[1] = a[0] }),
		mutate(func(d map[string]any) {
			d["explanation_selections"].([]any)[0].(map[string]any)["action"] = "new action"
		}),
		strings.Replace(valid, `"variant_id":"expanded"`, `"variant_id":"short","variant_id":"expanded"`, 1),
		strings.Replace(valid, `"finding_id":"ACT_COMMIT_FREQ"`, `"finding_id":null`, 1),
		mutate(func(d map[string]any) { delete(d["explanation_selections"].([]any)[0].(map[string]any), "variant_id") }),
		strings.Repeat(" ", 65537),
	}
	ai := control(t)
	if err := ApplySelections(&ai, []byte(valid), "test-model"); err != nil {
		t.Fatal(err)
	}
	for _, body := range bad {
		// Start with expanded selections to prove that even late validation errors
		// revert the entire set, without leaking a previous successful choice.
		r := ai
		if err := ApplySelections(&r, []byte(body), "test-model"); err == nil {
			t.Fatalf("invalid response accepted: %.100s", body)
		}
		if r.Explanation.Mode != "deterministic_fallback" || *r.Explanation.FallbackReason != "ai_invalid_response" {
			t.Fatal("fallback metadata")
		}
		for i, rec := range r.Recommendations {
			if !reflect.DeepEqual(rec, baseline.Recommendations[i]) {
				t.Fatal("fallback changed action, priority or text")
			}
		}
		if !reflect.DeepEqual(r.Categories, baseline.Categories) || !reflect.DeepEqual(r.Findings, baseline.Findings) || *r.OverallScore != 42 {
			t.Fatal("model changed facts or score")
		}
	}
	for i, rec := range ai.Recommendations {
		if rec.VariantID != "expanded" || rec.Explanation == baseline.Recommendations[i].Explanation || rec.Action != baseline.Recommendations[i].Action {
			t.Fatal("valid selection")
		}
	}
	empty := domain.ReportData{Findings: []domain.Finding{}, Recommendations: []domain.Recommendation{}}
	if err := Build(&empty, versions(), nil); err != nil {
		t.Fatal(err)
	}
	if err := ApplySelections(&empty, []byte("unneeded"), ""); err != nil || empty.Explanation.Model != nil || *empty.Explanation.FallbackReason != "no_findings" {
		t.Fatal("empty catalog invoked selection")
	}
}
