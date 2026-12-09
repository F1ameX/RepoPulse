package activity

import (
	"context"
	"testing"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/scoring"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

type workflowSession struct {
	controlSession
	workflow        string
	blobs           map[string]string
	externalStarted *bool
}

func (s workflowSession) ReadBlob(_ context.Context, object string) ([]byte, error) {
	if *s.externalStarted {
		return nil, domain.ErrInvalidData
	}
	if body, ok := s.blobs[object]; ok {
		return []byte(body), nil
	}
	if object == "workflow" && s.workflow != "" {
		return []byte(s.workflow), nil
	}
	return nil, domain.ErrInvalidData
}

func TestRuntimeSASTReport(t *testing.T) {
	a := runningAnalysis(t)
	engine, err := scoring.Default()
	if err != nil {
		t.Fatal(err)
	}
	const workflowPath = ".github/workflows/ci.yml"
	const workflow = "jobs:\n  verify:\n    steps:\n      - "
	for _, tc := range []struct {
		name, path, body, raw, status, reasonCode string
		score                                     float64
		extra                                     domain.GitFile
		extraFiles                                []domain.GitFile
		blobs                                     map[string]string
		evidencePath                              string
	}{
		{name: "CodeQL", path: workflowPath, body: workflow + "uses: github/codeql-action/analyze@v3", raw: "true", status: "complete", score: 100},
		{name: "Semgrep", path: workflowPath, body: workflow + "run: semgrep ci", raw: "true", status: "complete", score: 100},
		{name: "echo", path: workflowPath, body: workflow + "run: echo semgrep ci", raw: "false", status: "complete"},
		{name: "invalid YAML", path: workflowPath, body: "jobs: [", raw: "null", status: "partial"},
		{name: "unreadable", path: workflowPath, raw: "null", status: "partial"},
		{name: "unsupported CI", path: ".gitlab-ci.yml", raw: "null", status: "not_applicable"},
		{name: "reusable workflow", path: workflowPath, body: "jobs:\n  verify:\n    uses: org/repo/.github/workflows/other.yml@main", raw: "null", status: "partial", reasonCode: "SAST_EXTERNAL_WORKFLOW_UNSUPPORTED"},
		{name: "CodeQL with reusable workflow", path: workflowPath,
			body: workflow + "uses: github/codeql-action/analyze@v3\n  shared:\n    uses: org/repo/.github/workflows/security.yml@main",
			raw:  "null", status: "partial", reasonCode: "SAST_EXTERNAL_WORKFLOW_UNSUPPORTED"},

		{name: "local workflow and composite action", path: workflowPath,
			body: "jobs:\n  verify:\n    uses: ./.github/workflows/reusable.yml\n", raw: "true", status: "complete", score: 100,
			extraFiles: []domain.GitFile{
				{Path: ".github/workflows/reusable.yml", ObjectSHA: "reusable", Mode: "100644"},
				{Path: "tools/security/action.yaml", ObjectSHA: "action", Mode: "100644"},
			},
			blobs: map[string]string{
				"reusable": "jobs:\n  security:\n    steps:\n      - uses: ./tools/security\n",
				"action":   "runs:\n  using: composite\n  steps:\n    - run: semgrep scan\n",
			},
			evidencePath: "tools/security/action.yaml",
		},
		{name: "incomplete with evidence", path: workflowPath, body: workflow + "run: semgrep scan", raw: "null", status: "partial",
			extra: domain.GitFile{Path: ".github/workflows/missing.yml", Mode: "100644"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			git := domain.GitData{Repository: a.Repository,
				Files:   []domain.GitFile{{Path: tc.path, ObjectSHA: "workflow", Mode: "100644"}},
				Sources: []domain.SourceState{{Source: "git", Scope: domain.GitTreeScope, Status: "complete"}},
			}
			if tc.extra.Path != "" {
				git.Files = append(git.Files, tc.extra)
			}
			git.Files = append(git.Files, tc.extraFiles...)
			externalStarted := false
			osv := fixedOSV(func(_ context.Context, _ []domain.OSVQuery) []domain.OSVResult {
				t.Fatal("workflow-only fixture should not query OSV")
				return nil
			})
			session := workflowSession{controlSession: controlSession{git}, workflow: tc.body, blobs: tc.blobs, externalStarted: &externalStarted}
			out, err := NewProcessorWithSources(engine, nil, osv).Process(t.Context(), a, session, func(stage string) error {
				if stage == "collecting_external" {
					externalStarted = true
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := domain.NewResult(a, domain.NewID(), domain.NewID(), a.AssessmentAt, out.Snapshot, out.Report); err != nil {
				t.Fatal(err)
			}
			security := out.Report.Categories[3]
			metric := security.Metrics[2]
			raw, _ := metric.Input.RawValue.MarshalJSON()
			if metric.Input.ID != "SEC_SAST" || string(raw) != tc.raw || metric.Input.Status != tc.status {
				t.Fatalf("unexpected SAST result: %s %+v", raw, metric)
			}
			if tc.status == "complete" {
				if metric.NormalizedScore == nil || *metric.NormalizedScore != tc.score || security.Coverage.Calculated != 1 {
					t.Fatalf("unexpected score or coverage: %+v", security)
				}
			} else if metric.Input.Reason == nil || metric.NormalizedScore != nil {
				t.Fatal("N/A must have a reason and no score")
			}
			if tc.reasonCode != "" && (metric.Input.Reason == nil || metric.Input.Reason.Code != tc.reasonCode) {
				t.Fatalf("unexpected SAST reason: %+v", metric.Input.Reason)
			}
			if tc.status != "complete" && metric.Input.EvidenceTotal != nil {
				t.Fatal("incomplete SAST scan claims a complete evidence total")
			}
			if tc.raw == "true" || tc.extra.Path != "" || tc.name == "CodeQL with reusable workflow" {
				expectedPath := tc.evidencePath
				if expectedPath == "" {
					expectedPath = workflowPath
				}
				if len(metric.Input.Evidence) != 1 || *metric.Input.Evidence[0].Path != expectedPath ||
					*metric.Input.Evidence[0].Revision != *a.Repository.CommitSHA {
					t.Fatalf("missing pinned workflow evidence: %+v", metric.Input.Evidence)
				}
			}
		})
	}
}
