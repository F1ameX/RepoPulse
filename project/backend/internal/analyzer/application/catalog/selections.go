package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

var ErrSelection = errors.New("invalid catalog selection")

type Selection struct {
	FindingID        string `json:"finding_id"`
	RecommendationID string `json:"recommendation_id"`
	VariantID        string `json:"variant_id"`
}

// ApplySelections validates the entire response before applying any selection.
// On error every pair reverts to short. Model identifies an actual attempted call.
// The provider adapter owns timeout/unavailable handling and passes no raw errors.
func ApplySelections(r *domain.ReportData, body []byte, model string) error {
	options := Options(*r)
	fallback(r, options, model)
	if len(r.Findings) == 0 && len(r.Recommendations) == 0 {
		r.Explanation.Model = nil
		r.Explanation.FallbackReason = new("no_findings")
		return nil
	}
	if r.Explanation.CatalogVersion != Version || r.Explanation.SchemaVersion != SelectionVersion || r.Explanation.PromptVersion != SelectionVersion {
		return ErrSelection
	}
	if len(body) > 65536 || strings.TrimSpace(model) == "" || len(options) != len(r.Recommendations) || len(options) != len(r.Findings) || len(options) > 12 {
		return ErrSelection
	}
	selections, err := ValidateSelections(options, body)
	if err != nil {
		return err
	}
	choices := make([]string, len(options))
	for i, option := range options {
		for _, selected := range selections {
			if selected.FindingID == option.FindingID && selected.RecommendationID == option.RecommendationID {
				choices[i] = selected.VariantID
			}
		}
	}
	for i, variant := range choices {
		r.Recommendations[i].VariantID = variant
		r.Recommendations[i].Explanation = options[i].Short
		if variant == "expanded" {
			r.Recommendations[i].Explanation = options[i].Expanded
		}
	}
	r.Explanation.Mode = "ai_catalog_selection"
	r.Explanation.FallbackReason = nil
	r.Explanation.Model = new(model)
	return nil
}

func fallback(r *domain.ReportData, options []Variants, model string) {
	// Own the slice so a provider's failed selection cannot mutate a saved report.
	r.Recommendations = append([]domain.Recommendation{}, r.Recommendations...)
	for i := range r.Recommendations {
		r.Recommendations[i].VariantID = "short"
		for _, option := range options {
			if option.RecommendationID == r.Recommendations[i].ID {
				r.Recommendations[i].Explanation = option.Short
			}
		}
	}
	r.Explanation.Mode = "deterministic_fallback"
	r.Explanation.FallbackReason = new("ai_invalid_response")
	r.Explanation.Model = nil
	if strings.TrimSpace(model) != "" {
		r.Explanation.Model = new(model)
	}
}

// encoding/json accepts duplicate keys by default. Reject them at every level,
// including nested selections, before decoding the strict DTO.
func uniqueObjectKeys(d *json.Decoder, depth int) error {
	if depth > 8 {
		return ErrSelection
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		keys := map[string]bool{}
		for d.More() {
			token, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := token.(string)
			allowed := depth == 0 && key == "explanation_selections" || depth == 2 && (key == "finding_id" || key == "recommendation_id" || key == "variant_id")
			if !ok || !allowed || keys[key] {
				return ErrSelection
			}
			keys[key] = true
			if err := uniqueObjectKeys(d, depth+1); err != nil {
				return err
			}
		}
	case '[':
		for d.More() {
			if err := uniqueObjectKeys(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return ErrSelection
	}
	_, err = d.Token()
	return err
}

// ValidateSelections validates the complete provider response against precisely
// the prepared pairs. It does not change the report or trust model-written text.
func ValidateSelections(options []Variants, body []byte) ([]Selection, error) {
	if len(body) > 65536 || len(options) == 0 || len(options) > 12 {
		return nil, ErrSelection
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if err := uniqueObjectKeys(d, 0); err != nil {
		return nil, ErrSelection
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, ErrSelection
	}
	var response struct {
		Selections []Selection `json:"explanation_selections"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&response) != nil || response.Selections == nil || len(response.Selections) != len(options) {
		return nil, ErrSelection
	}
	byPair := map[[2]string]int{}
	for i, item := range options {
		key := [2]string{item.FindingID, item.RecommendationID}
		if _, exists := byPair[key]; exists {
			return nil, ErrSelection
		}
		byPair[key] = i
	}
	choices := make([]string, len(options))
	for _, item := range response.Selections {
		index, exists := byPair[[2]string{item.FindingID, item.RecommendationID}]
		if !exists || choices[index] != "" || (item.VariantID != "short" && item.VariantID != "expanded") {
			return nil, ErrSelection
		}
		choices[index] = item.VariantID
	}
	return response.Selections, nil
}
