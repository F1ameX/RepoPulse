package explanation

import (
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/catalog"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

// RecommendationCatalog bridges the deterministic catalogue and its existing
// strict response decoder to the provider-facing projection.
type RecommendationCatalog struct{}

var _ Catalog = RecommendationCatalog{}

func (RecommendationCatalog) Prepare(a domain.Analysis, _ domain.SnapshotData, report domain.ReportData) (Request, error) {
	request := Request{CatalogVersion: a.Versions.RecommendationCatalog, SchemaVersion: a.Versions.ExplanationSchema, PromptVersion: a.Versions.Prompt, Pairs: []Pair{}}
	if request.CatalogVersion != catalog.Version || request.SchemaVersion != catalog.SelectionVersion || request.PromptVersion != catalog.SelectionVersion {
		return Request{}, catalog.ErrSelection
	}
	for _, option := range catalog.Options(report) {
		request.Pairs = append(request.Pairs, Pair{FindingID: option.FindingID, RecommendationID: option.RecommendationID,
			Variants: []Variant{{ID: "short", Text: option.Short}, {ID: "expanded", Text: option.Expanded}}})
	}
	if !validPlan(a, report, request) || len(request.Pairs) != len(report.Findings) {
		return Request{}, catalog.ErrSelection
	}
	return request, nil
}

func (RecommendationCatalog) Validate(request Request, payload []byte) ([]Selection, error) {
	if request.CatalogVersion != catalog.Version || request.SchemaVersion != catalog.SelectionVersion || request.PromptVersion != catalog.SelectionVersion {
		return nil, catalog.ErrSelection
	}
	options := make([]catalog.Variants, 0, len(request.Pairs))
	for _, pair := range request.Pairs {
		option := catalog.Variants{FindingID: pair.FindingID, RecommendationID: pair.RecommendationID}
		if len(pair.Variants) != 2 {
			return nil, catalog.ErrSelection
		}
		for _, variant := range pair.Variants {
			switch variant.ID {
			case "short":
				if option.Short != "" {
					return nil, catalog.ErrSelection
				}
				option.Short = variant.Text
			case "expanded":
				if option.Expanded != "" {
					return nil, catalog.ErrSelection
				}
				option.Expanded = variant.Text
			default:
				return nil, catalog.ErrSelection
			}
		}
		if option.Short == "" || option.Expanded == "" {
			return nil, catalog.ErrSelection
		}
		options = append(options, option)
	}
	validated, err := catalog.ValidateSelections(options, payload)
	if err != nil {
		return nil, err
	}
	selections := make([]Selection, 0, len(validated))
	for _, item := range validated {
		selections = append(selections, Selection{FindingID: item.FindingID, RecommendationID: item.RecommendationID, VariantID: item.VariantID})
	}
	return selections, nil
}
