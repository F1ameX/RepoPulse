package domain

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFreshnessIdentityRequiresEveryPartAndCurrentProof(t *testing.T) {
	at := time.Date(2026, 12, 2, 1, 2, 3, 123000, time.UTC)
	sha := strings.Repeat("a", 40)
	external := *DatasetFingerprint("external data")
	key := FreshnessKey{
		Owner: Owner{Kind: "guest", ID: NewID()},
		Repository: RepositoryMetadata{Platform: "github", GitHubID: "42", CanonicalURL: "https://github.com/owner/repo",
			Owner: "Owner", Name: "Repo", DefaultBranch: new("main"), CommitSHA: &sha},
		AssessmentAt: at, Window: Window{From: at.Add(-140 * 24 * time.Hour), Until: at},
		Refs: []GitRef{{Name: "refs/tags/v1", ObjectSHA: sha}, {Name: "refs/heads/main", ObjectSHA: sha}},
		Sources: []SourceState{
			{Source: "git", Scope: "refs", Status: "complete"},
			{Source: "git", Scope: "history", Status: "complete"},
			{Source: "git", Scope: GitTreeScope, Status: "complete"},
			{Source: "github", Scope: ActionsScope, Status: "complete", Fingerprint: &external},
			{Source: "github", Scope: BranchRulesScope, Status: "complete", Fingerprint: &external},
			{Source: "osv", Scope: OSVScope, Status: "complete", Fingerprint: &external},
		},
		Versions: Versions{Schema: "schema", Methodology: "method", ScoringConfig: "config", CollectorProfile: "profile",
			SecretRules: "rules", RecommendationCatalog: "catalog", ExplanationSchema: "explanation", Prompt: "prompt"},
		ExplanationParametersFingerprint: *DatasetFingerprint("parameters"),
		FullContextConfirmed:             true,
	}
	_, original, ok := key.LookupIdentity()
	if !ok {
		t.Fatal("complete key rejected")
	}
	for _, tt := range []struct {
		name string
		edit func(*FreshnessKey)
	}{
		{"owner", func(k *FreshnessKey) { k.Owner.ID = NewID() }},
		{"canonical repo", func(k *FreshnessKey) {
			k.Repository.Name, k.Repository.CanonicalURL = "new", "https://github.com/owner/new"
		}},
		{"repository id", func(k *FreshnessKey) { k.Repository.GitHubID = "48" }},
		{"sha", func(k *FreshnessKey) {
			k.Repository.CommitSHA = new(strings.Repeat("b", 40))
			k.Refs[1].ObjectSHA = *k.Repository.CommitSHA
		}},
		{"refs", func(k *FreshnessKey) { k.Refs[0].ObjectSHA = strings.Repeat("b", 40) }},
		{"window", func(k *FreshnessKey) {
			k.AssessmentAt = k.AssessmentAt.Add(time.Microsecond)
			k.Window.From = k.Window.From.Add(time.Microsecond)
			k.Window.Until = k.AssessmentAt
		}},
		{"actions", func(k *FreshnessKey) { k.Sources[3].Fingerprint = DatasetFingerprint("changed") }},
		{"branch rules", func(k *FreshnessKey) { k.Sources[4].Fingerprint = DatasetFingerprint("changed") }},
		{"osv", func(k *FreshnessKey) { k.Sources[5].Fingerprint = DatasetFingerprint("changed") }},
		{"versions", func(k *FreshnessKey) { k.Versions.Methodology = "next" }},
		{"explanation parameters", func(k *FreshnessKey) { k.ExplanationParametersFingerprint = *DatasetFingerprint("next") }},
		{"missing dataset", func(k *FreshnessKey) { k.Sources = k.Sources[:5] }},
		{"missing fingerprint", func(k *FreshnessKey) { k.Sources[5].Fingerprint = nil }},
		{"partial dataset", func(k *FreshnessKey) { k.Sources[5].Status = "partial" }},
		{"unknown freshness", func(k *FreshnessKey) { k.FullContextConfirmed = false }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			changed := key
			changed.Refs = slices.Clone(key.Refs)
			changed.Sources = slices.Clone(key.Sources)
			tt.edit(&changed)
			if _, hash, valid := changed.LookupIdentity(); valid && hash == original {
				t.Fatal("changed key still matches")
			}
		})
	}
	slices.Reverse(key.Refs)
	slices.Reverse(key.Sources)
	key.Sources[0].ObtainedAt = new(at.Add(time.Hour))
	if _, hash, valid := key.LookupIdentity(); !valid || hash != original {
		t.Fatal("order or observation time changed the key")
	}
}
