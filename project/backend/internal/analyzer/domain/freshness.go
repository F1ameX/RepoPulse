package domain

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// FreshnessKey comes from trusted backend code. FullContextConfirmed is a
// current proof, independent of the fingerprints saved with an old report.
type FreshnessKey struct {
	Owner                            Owner              `json:"owner"`
	Repository                       RepositoryMetadata `json:"repository"`
	AssessmentAt                     time.Time          `json:"assessment_at"`
	Window                           Window             `json:"window"`
	Refs                             []GitRef           `json:"refs"`
	Sources                          []SourceState      `json:"sources"`
	Versions                         Versions           `json:"versions"`
	ExplanationParametersFingerprint string             `json:"explanation_parameters_fingerprint"`
	FullContextConfirmed             bool               `json:"full_context_confirmed"`
}

func (k FreshnessKey) MatchesAnalysis(a Analysis) bool {
	return k.Owner == a.Owner && k.Repository.Platform == a.Repository.Platform &&
		k.Repository.GitHubID == a.Repository.GitHubID && k.Repository.CanonicalURL == a.Repository.CanonicalURL &&
		equalText(k.Repository.CommitSHA, a.Repository.CommitSHA) && equalText(k.Repository.DefaultBranch, a.Repository.DefaultBranch) &&
		k.AssessmentAt.Equal(a.AssessmentAt) && k.Window.From.Equal(a.Window.From) && k.Window.Until.Equal(a.Window.Until) &&
		k.Versions == a.Versions
}

func equalText(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// LookupIdentity returns both the index hash and its exact comparison value.
// The proof and observation metadata are not part of the comparable identity.
func (k FreshnessKey) LookupIdentity() ([]byte, string, bool) {
	if !k.FullContextConfirmed {
		return nil, "", false
	}
	return k.identity()
}

func (k FreshnessKey) identity() ([]byte, string, bool) {
	if k.Owner.Validate() != nil || k.Repository.Validate() != nil || k.Versions.Validate() != nil ||
		k.Repository.CommitSHA == nil || k.Repository.DefaultBranch == nil ||
		k.AssessmentAt.IsZero() || !k.Window.Equal(k.Versions.ActivityWindow(k.AssessmentAt)) || !validFingerprint(k.ExplanationParametersFingerprint) {
		return nil, "", false
	}
	k.Owner.ID = strings.ToLower(k.Owner.ID)
	k.Repository.Owner, k.Repository.Name = strings.ToLower(k.Repository.Owner), strings.ToLower(k.Repository.Name)
	k.AssessmentAt = k.AssessmentAt.UTC()
	k.Window.From, k.Window.Until = k.Window.From.UTC(), k.Window.Until.UTC()
	k.FullContextConfirmed = false
	k.Refs = slices.Clone(k.Refs)
	slices.SortFunc(k.Refs, func(a, b GitRef) int { return cmp.Compare(a.Name, b.Name) })
	head := false
	for i, ref := range k.Refs {
		if (!strings.HasPrefix(ref.Name, "refs/heads/") && !strings.HasPrefix(ref.Name, "refs/tags/")) ||
			strings.HasSuffix(ref.Name, "/") || !shaPattern.MatchString(ref.ObjectSHA) ||
			(i > 0 && k.Refs[i-1].Name == ref.Name) {
			return nil, "", false
		}
		head = head || (ref.Name == "refs/heads/"+*k.Repository.DefaultBranch && ref.ObjectSHA == *k.Repository.CommitSHA)
	}
	if !head {
		return nil, "", false
	}
	type scope struct{ source, name string }
	required := map[scope]bool{
		{"git", "refs"}: true, {"git", GitTreeScope}: true, {"git", "history"}: true,
		{"github", ActionsScope}: true, {"github", BranchRulesScope}: true, {"osv", OSVScope}: true,
	}
	seen := map[scope]bool{}
	identitySources := make([]SourceState, 0, len(k.Sources))
	for _, s := range k.Sources {
		key := scope{s.Source, s.Scope}
		if seen[key] || s.Scope == "" {
			return nil, "", false
		}
		seen[key] = true
		item := SourceState{Source: s.Source, Scope: s.Scope, Status: s.Status}
		switch {
		case s.Source == "git" && s.Status == "not_applicable" && !required[key]:
			if s.Reason == nil || s.Reason.Code == "" {
				return nil, "", false
			}
			item.Reason = &Reason{Code: s.Reason.Code}
		case s.Source == "osv" && s.Scope == OSVScope && s.Status == "not_applicable":
			if s.Reason == nil || s.Reason.Code != "OSV_NO_DEPENDENCIES" {
				return nil, "", false
			}
			item.Reason = &Reason{Code: s.Reason.Code}
		case s.Status == "complete" && (s.Source == "git" || s.Source == "github" || s.Source == "osv"):
			if s.Reason != nil || s.Sample.Excluded != nil && *s.Sample.Excluded != 0 {
				return nil, "", false
			}
		default:
			return nil, "", false
		}
		if s.Source != "git" {
			if s.Fingerprint == nil || !validFingerprint(*s.Fingerprint) {
				return nil, "", false
			}
			item.Fingerprint = s.Fingerprint
		}
		identitySources = append(identitySources, item)
		delete(required, key)
	}
	if len(required) != 0 {
		return nil, "", false
	}
	slices.SortFunc(identitySources, func(a, b SourceState) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Scope, b.Scope))
	})
	k.Sources = identitySources
	body, err := json.Marshal(k)
	if err != nil {
		return nil, "", false
	}
	return body, digest(body), true
}

func validFingerprint(value string) bool {
	body, err := hex.DecodeString(value)
	return err == nil && len(body) == sha256.Size && strings.ToLower(value) == value
}

func digest(body []byte) string {
	hash := sha256.Sum256(body)
	return hex.EncodeToString(hash[:])
}

// DatasetFingerprint hashes normalized contents, not a proof of current
// freshness. A caller must first establish coverage of the entire dataset.
func DatasetFingerprint(value any) *string {
	body, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	return new(digest(body))
}

func DeterministicExplanationFingerprint(v Versions) string {
	return *DatasetFingerprint([4]string{"deterministic_fallback", v.RecommendationCatalog, v.ExplanationSchema, v.Prompt})
}

// SavedFreshnessIdentity records an eligible historical observation; it never
// turns it into a proof that any mutable source is still unchanged.
func (r Result) SavedFreshnessIdentity() ([]byte, string, bool) {
	s := r.Snapshot
	e := r.Report.Explanation
	fingerprint := e.ParametersFingerprint
	switch {
	case e.Mode == "ai_catalog_selection" && e.Model != nil && validFingerprint(fingerprint):
		// The attempted provider configuration, not just its returned model ID.
	case e.Mode == "deterministic_fallback" && e.Model == nil && e.FallbackReason != nil &&
		(*e.FallbackReason == "no_findings" || *e.FallbackReason == "ai_not_configured"):
		if fingerprint == "" {
			fingerprint = DeterministicExplanationFingerprint(s.Versions)
		}
	default:
		return nil, "", false
	}
	key := FreshnessKey{
		Owner: s.Owner, Repository: s.Repository, AssessmentAt: s.AssessmentAt, Window: s.Window,
		Refs: s.Refs, Sources: s.Sources, Versions: s.Versions,
		ExplanationParametersFingerprint: fingerprint,
	}
	return key.identity()
}
