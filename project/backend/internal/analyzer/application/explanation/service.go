// Package explanation selects catalogue texts without changing calculated results.
package explanation

import (
	"context"
	"errors"
	"slices"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/worker"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

var (
	ErrNotConfigured   = errors.New("AI is not configured")
	ErrUnavailable     = errors.New("AI is unavailable")
	ErrTimeout         = errors.New("AI timed out")
	ErrInvalidResponse = errors.New("AI response is invalid")
	ErrBudget          = errors.New("AI budget is exhausted")
)

// Request is an explicit outbound projection. Texts are rendered by the catalogue
// from confirmed snapshot facts; raw evidence, sources and repository blobs do not belong here.
type Request struct {
	CatalogVersion string `json:"catalog_version"`
	SchemaVersion  string `json:"schema_version"`
	PromptVersion  string `json:"prompt_version"`
	Pairs          []Pair `json:"pairs"`
}

type Pair struct {
	FindingID        string    `json:"finding_id"`
	RecommendationID string    `json:"recommendation_id"`
	Variants         []Variant `json:"variants"`
}

type Variant struct {
	ID   string `json:"variant_id"`
	Text string `json:"text"`
}

type Selection struct {
	FindingID        string `json:"finding_id"`
	RecommendationID string `json:"recommendation_id"`
	VariantID        string `json:"variant_id"`
}

type Response struct {
	Payload []byte
	Model   *string
}

type Provider interface {
	Configured() bool
	Select(context.Context, Request) (Response, error)
}

// Catalog is the integration boundary for #18536. Prepare supplies both variants
// for every existing pair, with safe substitutions already rendered. Validate
// owns strict decoding and semantic validation of the entire response, including
// unknown/duplicate/missing fields, IDs and trailing JSON. No second catalogue or
// response validator is implemented by this package.
type Catalog interface {
	Prepare(domain.Analysis, domain.SnapshotData, domain.ReportData) (Request, error)
	Validate(Request, []byte) ([]Selection, error)
}

type Processor struct {
	worker.Processor
	provider Provider
	catalog  Catalog
}

func NewProcessor(processor worker.Processor, provider Provider, catalog Catalog) *Processor {
	return &Processor{Processor: processor, provider: provider, catalog: catalog}
}

func (p *Processor) Explain(ctx context.Context, a domain.Analysis, output worker.Output) (worker.Output, error) {
	// Copy the only mutable slice; rejected selections cannot modify the original
	// processor output or partially apply a model response.
	output.Report.Recommendations = slices.Clone(output.Report.Recommendations)
	output.Report.Explanation = domain.Explanation{Mode: "deterministic_fallback",
		CatalogVersion: a.Versions.RecommendationCatalog, SchemaVersion: a.Versions.ExplanationSchema,
		PromptVersion: a.Versions.Prompt}
	if provider, ok := p.provider.(interface{ FreshnessFingerprint(domain.Versions) string }); ok {
		output.Report.Explanation.ParametersFingerprint = provider.FreshnessFingerprint(a.Versions)
	}
	fallback := func(reason string) (worker.Output, error) {
		output.Report.Explanation.FallbackReason = &reason
		return output, nil
	}
	if len(output.Report.Findings) == 0 {
		return fallback("no_findings")
	}
	if p.catalog == nil {
		// A configured provider is not evidence that the required catalogue is ready.
		if p.provider == nil || !p.provider.Configured() {
			return fallback("ai_not_configured")
		}
		return fallback("ai_unavailable")
	}
	request, err := p.catalog.Prepare(a, output.Snapshot, output.Report)
	if err != nil || !validPlan(a, output.Report, request) {
		return fallback("ai_unavailable")
	}
	apply(&output.Report, request, nil) // short for the complete set, before any network call
	if p.provider == nil || !p.provider.Configured() {
		return fallback("ai_not_configured")
	}
	if ctx.Err() != nil || domain.HTTPAttemptAvailable(ctx, domain.HTTPLLM) != nil {
		return fallback("ai_timeout")
	}
	response, err := p.provider.Select(ctx, request)
	output.Report.Explanation.Model = response.Model
	if err != nil {
		switch {
		case errors.Is(err, ErrNotConfigured):
			return fallback("ai_not_configured")
		case errors.Is(err, ErrTimeout), errors.Is(err, ErrBudget), errors.Is(err, context.DeadlineExceeded), ctx.Err() != nil:
			return fallback("ai_timeout")
		case errors.Is(err, ErrInvalidResponse):
			return fallback("ai_invalid_response")
		default:
			return fallback("ai_unavailable")
		}
	}
	if ctx.Err() != nil {
		return fallback("ai_timeout")
	}
	selections, err := p.catalog.Validate(request, response.Payload)
	if ctx.Err() != nil {
		return fallback("ai_timeout")
	}
	if err != nil || response.Model == nil || *response.Model == "" {
		return fallback("ai_invalid_response")
	}
	apply(&output.Report, request, selections)
	output.Report.Explanation.Mode = "ai_catalog_selection"
	return output, nil
}

// Check the catalogue boundary, not the model payload. A stale/partial plan must
// never reach the provider. Catalogue versions are fixed when the job is accepted.
func validPlan(a domain.Analysis, report domain.ReportData, request Request) bool {
	if request.CatalogVersion != a.Versions.RecommendationCatalog || request.SchemaVersion != a.Versions.ExplanationSchema ||
		request.PromptVersion != a.Versions.Prompt || len(request.Pairs) == 0 || len(request.Pairs) > 12 || len(request.Pairs) != len(report.Recommendations) {
		return false
	}
	seen := map[string]bool{}
	for _, pair := range request.Pairs {
		if seen[pair.RecommendationID] || len(pair.Variants) != 2 {
			return false
		}
		seen[pair.RecommendationID] = true
		if !slices.ContainsFunc(report.Findings, func(f domain.Finding) bool { return f.ID == pair.FindingID }) ||
			!slices.ContainsFunc(report.Recommendations, func(r domain.Recommendation) bool {
				return r.ID == pair.RecommendationID && r.FindingID == pair.FindingID
			}) {
			return false
		}
		variants := map[string]bool{}
		for _, v := range pair.Variants {
			if (v.ID != "short" && v.ID != "expanded") || v.Text == "" || variants[v.ID] {
				return false
			}
			variants[v.ID] = true
		}
	}
	return true
}

func apply(report *domain.ReportData, request Request, selections []Selection) {
	for i := range report.Recommendations {
		r := &report.Recommendations[i]
		variant := "short"
		for _, s := range selections {
			if s.RecommendationID == r.ID {
				variant = s.VariantID
			}
		}
		for _, pair := range request.Pairs {
			if pair.RecommendationID == r.ID {
				for _, v := range pair.Variants {
					if v.ID == variant {
						r.VariantID, r.Explanation = variant, v.Text
					}
				}
			}
		}
	}
}
