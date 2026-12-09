package catalog

import (
	"slices"
	"testing"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

func TestPublishedCatalogOrder(t *testing.T) {
	r := domain.ReportData{}
	for _, entry := range []struct{ category, rule string }{
		{"activity", "ACT_COMMIT_FREQ"}, {"testing", "TEST_PRESENCE"},
		{"documentation", "DOC_README"}, {"security", "SEC_SECRETS"},
		{"security", "SEC_VULN_RISK"}, {"ci_cd", "CI_PRESENT"},
	} {
		r.Categories = append(r.Categories, domain.Category{ID: entry.category, Metrics: []domain.Metric{{
			Input: domain.MetricInput{ID: entry.rule, Status: "complete"}, NormalizedScore: new(0.0),
		}}})
	}
	if err := Build(&r, versions(), []domain.Vulnerability{{Severity: new("low")}}); err != nil {
		t.Fatal(err)
	}
	var findings, actions []string
	for _, f := range r.Findings {
		findings = append(findings, f.RuleID)
	}
	for _, rec := range r.Recommendations {
		actions = append(actions, rec.FindingID)
	}
	if want := []string{"SEC_SECRETS", "CI_PRESENT", "DOC_README", "TEST_PRESENCE", "ACT_COMMIT_FREQ", "SEC_VULN_RISK"}; !slices.Equal(findings, want) {
		t.Errorf("findings: got %v, want %v", findings, want)
	}
	if want := []string{"SEC_VULN_RISK", "SEC_SECRETS", "CI_PRESENT", "TEST_PRESENCE", "DOC_README", "ACT_COMMIT_FREQ"}; !slices.Equal(actions, want) {
		t.Errorf("recommendations: got %v, want %v", actions, want)
	}
}

func TestCatalogTiesUseNormalizedTitleThenOriginalID(t *testing.T) {
	a := domain.Finding{ID: "Z", Category: "testing", Severity: "medium", Title: "йод"}
	b := domain.Finding{ID: "a", Category: "testing", Severity: "medium", Title: "И\u0306ОД"}
	if compareFindings(a, b) >= 0 {
		t.Fatal("equivalent finding titles must tie-break by original ID")
	}
	x := domain.Recommendation{ID: a.ID, Priority: "middle", Title: a.Title}
	y := domain.Recommendation{ID: b.ID, Priority: "middle", Title: b.Title}
	if compareRecommendations(x, y) >= 0 {
		t.Fatal("equivalent recommendation titles must tie-break by original ID")
	}
}
