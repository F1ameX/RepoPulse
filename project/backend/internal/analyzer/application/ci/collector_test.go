package ci

import (
	"context"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

type recordedCI struct {
	facts       domain.GitHubCI
	sources     []domain.SourceState
	checkWindow func(domain.Window)
}

func (record recordedCI) CollectCI(_ context.Context, _ domain.RepositoryMetadata, window domain.Window) (domain.GitHubCI, []domain.SourceState) {
	record.checkWindow(window)
	return record.facts, record.sources
}

func TestCollectorPreservesAttemptsAndRuleCoverage(t *testing.T) {
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	versions := domain.Versions{Methodology: domain.Activity90Methodology}
	analysis := domain.Analysis{AssessmentAt: at, Versions: versions, Window: versions.ActivityWindow(at)}
	start := analysis.Window.From
	tree := domain.SourceState{Source: "git", Scope: domain.GitTreeScope, Status: "complete"}
	git := domain.GitData{Files: []domain.GitFile{{Path: ".github/workflows/ci.yml", Mode: "100644"}}, Sources: []domain.SourceState{tree}}
	const runID = "9007199254740993"
	reader := recordedCI{
		checkWindow: func(window domain.Window) {
			if !window.Until.Equal(at) || !window.From.Equal(at.Add(-90*24*time.Hour)) {
				t.Fatalf("CI requested the wrong window: %+v", window)
			}
		},
		facts: domain.GitHubCI{Attempts: []domain.ActionsAttempt{
			{RunID: runID, Attempt: 1, Status: "completed", Conclusion: "success", CreatedAt: start, UpdatedAt: start.Add(time.Minute)},
			{RunID: runID, Attempt: 2, Status: "in_progress", CreatedAt: start, UpdatedAt: start.Add(2 * time.Minute)},
		}},
		sources: []domain.SourceState{
			{Source: "github", Scope: domain.BranchRulesScope, Status: "unavailable", Reason: &domain.Reason{Code: "GITHUB_CI_ACCESS_UNAVAILABLE"}},
			{Source: "github", Scope: domain.ActionsScope, Status: "complete"},
		},
	}
	external, err := (Collector{Reader: reader}).CollectCI(t.Context(), analysis)
	if err != nil {
		t.Fatal(err)
	}
	result := Inputs(analysis, git, tree, external)
	rate, rules := result.Inputs[1].Value, result.Inputs[2].Value
	if rate.Status != "complete" || len(rate.Evidence) != 1 || *rate.Evidence[0].RunID != runID || *rate.Evidence[0].Attempt != 1 {
		t.Fatalf("latest completed attempt lost: %+v", rate)
	}
	raw, _ := rules.RawValue.MarshalJSON()
	if rules.Status != "unavailable" || string(raw) != "null" || rules.Reason.Code != "GITHUB_CI_ACCESS_UNAVAILABLE" {
		t.Fatalf("missing branch permissions reported incorrectly: %+v", rules)
	}
	if result.GitHubCI == nil || len(result.GitHubCI.Attempts) != 2 || !result.GitHubCI.ConfigTreeComplete || len(result.GitHubCI.ConfigPaths) != 1 {
		t.Fatal("normalized GitHub observations or pinned configuration missing from snapshot")
	}
}

type sastSession struct {
	data  domain.GitData
	blobs map[string]string
	reads map[string]int
}

func (s *sastSession) Data() domain.GitData { return s.data }
func (s *sastSession) Close() error         { return nil }
func (s *sastSession) ReadBlob(_ context.Context, object string) ([]byte, error) {
	s.reads[object]++
	body, ok := s.blobs[object]
	if !ok {
		return nil, domain.ErrInvalidData
	}
	return []byte(body), nil
}

func TestSASTWorkflowCoveragePreservesEvidence(t *testing.T) {
	const codeql = "jobs:\n  security:\n    steps:\n      - uses: github/codeql-action/analyze@v3\n"
	const semgrep = "jobs:\n  security:\n    steps:\n      - run: semgrep ci\n"
	const reusable = "jobs:\n  shared:\n    uses: org/shared/.github/workflows/security.yml@main\n"
	const workflowPath = ".github/workflows/security.yml"
	for _, tc := range []struct {
		name                    string
		files                   []domain.GitFile
		blobs                   map[string]string
		status, raw, reasonCode string
		matches                 int
	}{
		{"CodeQL", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}}, map[string]string{"security": codeql}, "complete", "true", "", 1},
		{"Semgrep", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}}, map[string]string{"security": semgrep}, "complete", "true", "", 1},
		{"no SAST", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}}, map[string]string{"security": "jobs:\n  build:\n    steps:\n      - run: echo hello\n"}, "complete", "false", "", 0},
		{"unresolved external call", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}}, map[string]string{"security": reusable}, "partial", "null", "SAST_EXTERNAL_WORKFLOW_UNSUPPORTED", 0},
		{"unresolved local call", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}}, map[string]string{"security": "jobs:\n  shared:\n    uses: ./.github/workflows/local.yml\n"}, "partial", "null", "SAST_LOCAL_REFERENCE_MISSING", 0},
		{"CodeQL beside reusable job", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}}, map[string]string{"security": codeql + "  shared:\n    uses: org/shared/.github/workflows/security.yml@main\n"}, "partial", "null", "SAST_EXTERNAL_WORKFLOW_UNSUPPORTED", 1},
		{"CodeQL beside reusable file", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}, {Path: ".github/workflows/shared.yml", ObjectSHA: "shared", Mode: "100644"}}, map[string]string{"security": codeql, "shared": reusable}, "partial", "null", "SAST_EXTERNAL_WORKFLOW_UNSUPPORTED", 1},
		{"CodeQL beside read failure", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}, {Path: ".github/workflows/missing.yml", ObjectSHA: "missing", Mode: "100644"}}, map[string]string{"security": codeql}, "partial", "null", "SAST_WORKFLOW_UNREADABLE", 1},
		{"CodeQL beside invalid YAML", []domain.GitFile{{Path: workflowPath, ObjectSHA: "security", Mode: "100644"}, {Path: ".github/workflows/broken.yml", ObjectSHA: "broken", Mode: "100644"}}, map[string]string{"security": codeql, "broken": "jobs: ["}, "partial", "null", "SAST_WORKFLOW_UNREADABLE", 1},
		{"external CI only", []domain.GitFile{{Path: ".gitlab-ci.yml", Mode: "100644"}}, nil, "not_applicable", "null", "SAST_CONFIGURATION_UNSUPPORTED", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sha := "0123456789012345678901234567890123456789"
			tree := domain.SourceState{Source: "git", Scope: domain.GitTreeScope, Status: "complete"}
			session := &sastSession{data: domain.GitData{Repository: domain.RepositoryMetadata{CommitSHA: &sha}, Files: tc.files}, blobs: tc.blobs, reads: map[string]int{}}
			collected := SASTInput(t.Context(), session, tree)
			source, input := collected.Sources[0], collected.Inputs[0]
			raw, err := input.Value.RawValue.MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			if source.Status != tc.status || input.Value.Status != tc.status || string(raw) != tc.raw || source.Scope != "sast_workflows" {
				t.Fatalf("source=%+v input=%+v raw=%s", source, input, raw)
			}
			if tc.reasonCode != "" && (source.Reason == nil || source.Reason.Code != tc.reasonCode || input.Value.Reason == nil || input.Value.Reason.Code != tc.reasonCode) {
				t.Fatalf("source=%+v input=%+v", source, input)
			}
			if tc.status == "complete" && (source.Reason != nil || input.Value.Reason != nil) {
				t.Fatal("complete scan has a reason")
			}
			if len(input.Value.Evidence) != tc.matches {
				t.Fatalf("evidence=%+v", input.Value.Evidence)
			}
			for _, evidence := range input.Value.Evidence {
				if evidence.Path == nil || *evidence.Path != workflowPath || evidence.Revision == nil || *evidence.Revision != sha {
					t.Fatalf("unpinned evidence: %+v", evidence)
				}
			}
			if tc.status != "complete" && input.Value.EvidenceTotal != nil {
				t.Fatal("partial scan claims a complete evidence total")
			}
			if tc.status == "complete" && (input.Value.EvidenceTotal == nil || *input.Value.EvidenceTotal != tc.matches) {
				t.Fatal("complete scan lost its evidence total")
			}
			for _, reads := range session.reads {
				if reads != 1 {
					t.Fatal("workflow read more than once")
				}
			}
		})
	}
}
