package explanation_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/gigachat"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/catalog"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/explanation"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/worker"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

type availableSlot struct{}

func (availableSlot) TryAcquireAI(context.Context, string) (func(), bool) { return func() {}, true }

func TestRealCatalogAndGigaChatProtocol(t *testing.T) {
	for _, invalid := range []bool{false, true} {
		name := "valid selection"
		if invalid {
			name = "invalid selection falls back"
		}
		t.Run(name, func(t *testing.T) {
			versions := domain.Versions{RecommendationCatalog: catalog.Version, ExplanationSchema: catalog.SelectionVersion, Prompt: catalog.SelectionVersion}
			report := domain.ReportData{OverallScore: new(42.0), Coverage: domain.Coverage{Calculated: 1, Total: 12},
				Categories: []domain.Category{{ID: "documentation", Metrics: []domain.Metric{{
					Input: domain.MetricInput{ID: "DOC_README", Status: "complete"}, NormalizedScore: new(0.0),
				}}}}}
			if err := catalog.Build(&report, versions, nil); err != nil {
				t.Fatal(err)
			}
			original := worker.Output{Report: report, Snapshot: domain.SnapshotData{Inputs: []domain.MetricInput{{ID: "DOC_README", Evidence: []domain.Evidence{{Description: "private-source-marker"}}}}}}
			var authCalls, generationCalls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/oauth" {
					authCalls.Add(1)
					if r.Header.Get("Authorization") != "Basic synthetic-key" {
						t.Error("wrong OAuth credentials")
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "synthetic-token", "expires_at": time.Now().Add(time.Hour).UnixMilli()})
					return
				}
				generationCalls.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				for _, private := range []string{"private-source-marker", "synthetic-key", "synthetic-token"} {
					if strings.Contains(string(body), private) {
						t.Error("private input leaked into model payload")
					}
				}
				if r.Header.Get("Authorization") != "Bearer synthetic-token" {
					t.Error("missing access token")
				}
				var payload struct {
					Messages []struct{ Role, Content string }
				}
				if json.Unmarshal(body, &payload) != nil || len(payload.Messages) != 2 {
					t.Error("invalid chat request")
					return
				}
				var request explanation.Request
				if json.Unmarshal([]byte(payload.Messages[1].Content), &request) != nil || len(request.Pairs) != 1 || len(request.Pairs[0].Variants) != 2 {
					t.Error("catalog projection absent")
					return
				}
				pair := request.Pairs[0]
				selected := map[string]any{"explanation_selections": []map[string]string{{"finding_id": pair.FindingID, "recommendation_id": pair.RecommendationID, "variant_id": "expanded"}}}
				if invalid {
					selected["score"] = 100
				}
				content, _ := json.Marshal(selected)
				_ = json.NewEncoder(w).Encode(map[string]any{"model": "GigaChat-2", "choices": []map[string]any{{
					"message": map[string]string{"role": "assistant", "content": string(content)}, "finish_reason": "stop",
				}}})
			}))
			defer server.Close()
			provider, err := gigachat.NewClient(gigachat.Config{Endpoint: server.URL + "/generate", OAuthEndpoint: server.URL + "/oauth", Credentials: "synthetic-key"}, server.Client(), availableSlot{}, "test-account")
			if err != nil {
				t.Fatal(err)
			}
			if err := provider.RefreshToken(t.Context()); err != nil {
				t.Fatal(err)
			}
			processor := explanation.NewProcessor(nil, provider, explanation.RecommendationCatalog{})
			result, err := processor.Explain(domain.WithHTTPInputBudget(t.Context()), domain.Analysis{Versions: versions}, original)
			if err != nil {
				t.Fatal(err)
			}
			if authCalls.Load() != 1 || generationCalls.Load() != 1 {
				t.Fatal("unexpected OAuth or generation retry")
			}
			expectedVariant, expectedMode := "expanded", "ai_catalog_selection"
			if invalid {
				expectedVariant, expectedMode = "short", "deterministic_fallback"
			}
			if result.Report.Explanation.Mode != expectedMode || result.Report.Recommendations[0].VariantID != expectedVariant {
				t.Fatalf("explanation=%+v", result.Report.Explanation)
			}
			if invalid && (result.Report.Explanation.FallbackReason == nil || *result.Report.Explanation.FallbackReason != "ai_invalid_response") {
				t.Fatal("strict catalog validation bypassed")
			}
			option := catalog.Options(report)[0]
			expectedText := option.Expanded
			if invalid {
				expectedText = option.Short
			}
			if result.Report.Recommendations[0].Explanation != expectedText {
				t.Fatal("wrong catalogue text")
			}
			result.Report.Explanation = original.Report.Explanation
			for i := range result.Report.Recommendations {
				result.Report.Recommendations[i].VariantID = original.Report.Recommendations[i].VariantID
				result.Report.Recommendations[i].Explanation = original.Report.Recommendations[i].Explanation
			}
			if !reflect.DeepEqual(result, original) {
				t.Fatal("model selection changed scores, actions, coverage or snapshot")
			}
		})
	}
}

func TestRecommendationCatalogRejectsInvalidPlan(t *testing.T) {
	a := domain.Analysis{Versions: domain.Versions{RecommendationCatalog: catalog.Version, ExplanationSchema: catalog.SelectionVersion, Prompt: catalog.SelectionVersion}}
	report := domain.ReportData{Findings: []domain.Finding{{ID: "unknown", RuleID: "unknown"}}, Recommendations: []domain.Recommendation{{ID: "r", FindingID: "unknown"}}}
	if _, err := (explanation.RecommendationCatalog{}).Prepare(a, domain.SnapshotData{}, report); err == nil {
		t.Fatal("unrecognized finding reached provider plan")
	}
}
