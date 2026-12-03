package explanation

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/worker"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

type testProvider struct {
	configured bool
	calls      int
	response   Response
	err        error
}

func (p *testProvider) Configured() bool { return p.configured }
func (p *testProvider) Select(context.Context, Request) (Response, error) {
	p.calls++
	return p.response, p.err
}

// Test-only catalogue implements the #18536 boundary. It is not a production
// catalogue or a claim that the missing strict response validator is implemented.
type testCatalog struct {
	request    Request
	selections []Selection
	reject     error
	validated  []byte
}

func (c *testCatalog) Prepare(domain.Analysis, domain.SnapshotData, domain.ReportData) (Request, error) {
	return c.request, nil
}
func (c *testCatalog) Validate(_ Request, payload []byte) ([]Selection, error) {
	c.validated = payload
	return c.selections, c.reject
}

func fixture() (domain.Analysis, worker.Output, *testCatalog) {
	a := domain.Analysis{Versions: domain.Versions{RecommendationCatalog: "catalog", ExplanationSchema: "schema", Prompt: "prompt"}}
	score := 75.0
	output := worker.Output{Report: domain.ReportData{OverallScore: &score, Summary: "confirmed summary", Coverage: domain.Coverage{Calculated: 1, Total: 12},
		Findings:        []domain.Finding{{ID: "f1", EvidenceIDs: []string{"e1"}}, {ID: "f2", EvidenceIDs: []string{"e2"}}},
		Recommendations: []domain.Recommendation{{ID: "r1", FindingID: "f1", Action: "action1", Priority: "high", Complexity: "low"}, {ID: "r2", FindingID: "f2", Action: "action2", Priority: "low", Complexity: "high"}}}}
	catalog := &testCatalog{request: Request{CatalogVersion: "catalog", SchemaVersion: "schema", PromptVersion: "prompt", Pairs: []Pair{
		{FindingID: "f1", RecommendationID: "r1", Variants: []Variant{{ID: "short", Text: "short1"}, {ID: "expanded", Text: "expanded1"}}},
		{FindingID: "f2", RecommendationID: "r2", Variants: []Variant{{ID: "short", Text: "short2"}, {ID: "expanded", Text: "expanded2"}}},
	}}, selections: []Selection{{FindingID: "f1", RecommendationID: "r1", VariantID: "expanded"}, {FindingID: "f2", RecommendationID: "r2", VariantID: "short"}}}
	return a, output, catalog
}

func TestCatalogueSelectionChangesOnlyTextsAndMetadata(t *testing.T) {
	a, original, catalog := fixture()
	model := "GigaChat-2"
	p := &testProvider{configured: true, response: Response{Payload: []byte("validated by catalogue"), Model: &model}}
	result, err := NewProcessor(nil, p, catalog).Explain(t.Context(), a, original)
	if err != nil || p.calls != 1 || result.Report.Explanation.Mode != "ai_catalog_selection" || result.Report.Explanation.FallbackReason != nil || result.Report.Explanation.Model == nil {
		t.Fatal("AI selection was not applied")
	}
	if result.Report.Recommendations[0].Explanation != "expanded1" || result.Report.Recommendations[1].Explanation != "short2" {
		t.Fatal("incorrect variant rendering")
	}
	for i := range result.Report.Recommendations {
		result.Report.Recommendations[i].Explanation = original.Report.Recommendations[i].Explanation
		result.Report.Recommendations[i].VariantID = original.Report.Recommendations[i].VariantID
	}
	result.Report.Explanation = original.Report.Explanation
	if !reflect.DeepEqual(result, original) {
		t.Fatal("AI changed facts, scores, evidence, actions, priorities or coverage")
	}
}

func TestValidatorRejectsWholeResponseWithoutPartialApplication(t *testing.T) {
	a, original, catalog := fixture()
	catalog.reject = errors.New("strict validator rejected response")
	model := "GigaChat-2"
	raw := []byte(`{"explanation_selections":[{"finding_id":"f1","recommendation_id":"r1","variant_id":"expanded"},{"finding_id":"unknown","recommendation_id":"r2","variant_id":"short"}],"Score":100}`)
	p := &testProvider{configured: true, response: Response{Payload: raw, Model: &model}}
	result, err := NewProcessor(nil, p, catalog).Explain(t.Context(), a, original)
	if err != nil || string(catalog.validated) != string(raw) || *result.Report.Explanation.FallbackReason != "ai_invalid_response" || result.Report.Explanation.Model == nil {
		t.Fatal("catalogue validation was bypassed")
	}
	assertShort(t, result)
	if original.Report.Recommendations[0].Explanation != "" {
		t.Fatal("original report mutated before validation")
	}
}

func TestProviderErrorsPreserveShortAndKnownModel(t *testing.T) {
	for _, tc := range []struct {
		err    error
		reason string
	}{{ErrTimeout, "ai_timeout"}, {ErrBudget, "ai_timeout"}, {ErrUnavailable, "ai_unavailable"}, {ErrNotConfigured, "ai_not_configured"}, {ErrInvalidResponse, "ai_invalid_response"}} {
		t.Run(tc.reason+tc.err.Error(), func(t *testing.T) {
			a, output, catalog := fixture()
			model := "GigaChat-2"
			p := &testProvider{configured: true, err: tc.err, response: Response{Model: &model}}
			result, err := NewProcessor(nil, p, catalog).Explain(t.Context(), a, output)
			if err != nil || *result.Report.Explanation.FallbackReason != tc.reason || result.Report.Explanation.Model == nil {
				t.Fatal("provider failure metadata lost")
			}
			assertShort(t, result)
		})
	}
}

func TestSkippedGenerationDoesNotCallProvider(t *testing.T) {
	for _, name := range []string{"no findings", "not configured", "missing catalogue", "deadline", "budget", "wrong versions", "partial plan"} {
		t.Run(name, func(t *testing.T) {
			a, output, catalog := fixture()
			p := &testProvider{configured: true}
			ctx := domain.WithHTTPInputBudget(t.Context())
			reason := "ai_timeout"
			switch name {
			case "no findings":
				output.Report.Findings = nil
				output.Report.Recommendations = []domain.Recommendation{}
				reason = "no_findings"
			case "not configured":
				p.configured = false
				reason = "ai_not_configured"
			case "missing catalogue":
				catalog = nil
				reason = "ai_unavailable"
			case "deadline":
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
			case "budget":
				_ = domain.TakeHTTPAttempt(ctx, domain.HTTPLLM)
			case "wrong versions":
				catalog.request.CatalogVersion = "other"
				reason = "ai_unavailable"
			case "partial plan":
				catalog.request.Pairs = catalog.request.Pairs[:1]
				reason = "ai_unavailable"
			}
			var boundary Catalog
			if catalog != nil {
				boundary = catalog
			}
			result, err := NewProcessor(nil, p, boundary).Explain(ctx, a, output)
			if err != nil || p.calls != 0 || result.Report.Explanation.Model != nil || *result.Report.Explanation.FallbackReason != reason {
				t.Fatal("skipped call invoked provider or lost safe metadata")
			}
		})
	}
}

func assertShort(t *testing.T, result worker.Output) {
	t.Helper()
	if result.Report.Explanation.Mode != "deterministic_fallback" {
		t.Fatal("missing fallback")
	}
	for i, r := range result.Report.Recommendations {
		if r.VariantID != "short" || r.Explanation != []string{"short1", "short2"}[i] {
			t.Fatal("partially applied model output")
		}
	}
}
