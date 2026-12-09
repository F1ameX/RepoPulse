package ci

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

func sastGraphFixture(files map[string]string) *sastSession {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	sha := strings.Repeat("a", 40)
	session := &sastSession{data: domain.GitData{Repository: domain.RepositoryMetadata{CommitSHA: &sha}}, blobs: map[string]string{}, reads: map[string]int{}}
	for i, name := range names {
		object := fmt.Sprintf("%040x", i+1)
		session.data.Files = append(session.data.Files, domain.GitFile{Path: name, ObjectSHA: object, Mode: "100644", Size: int64(len(files[name]))})
		session.blobs[object] = files[name]
	}
	return session
}
func collectSAST(t *testing.T, session *sastSession) (domain.SourceState, domain.MetricInput) {
	t.Helper()
	collection := SASTInput(t.Context(), session, domain.SourceState{Source: "git", Scope: domain.GitTreeScope, Status: "complete"})
	return collection.Sources[0], collection.Inputs[0].Value
}
func assertSASTCode(t *testing.T, source domain.SourceState, input domain.MetricInput, code string) {
	t.Helper()
	raw, _ := input.RawValue.MarshalJSON()
	if source.Status != "partial" || source.Reason == nil || source.Reason.Code != code || input.Status != "partial" || string(raw) != "null" || input.EvidenceTotal != nil || source.Sample.Total != nil {
		t.Fatalf("source=%+v input=%+v raw=%s", source, input, raw)
	}
}

func TestSASTLocalGraphAndCachedReads(t *testing.T) {
	const leaf = "tools/security/action.yaml"
	session := sastGraphFixture(map[string]string{
		".github/workflows/entry.yml":         "jobs:\n  security:\n    uses: ./.github/workflows/reusable.yml\n",
		".github/workflows/reusable.yml":      "on: workflow_call\njobs:\n  security:\n    steps:\n      - uses: ./.github/actions/security\n      - uses: ./.github/actions/security\n",
		".github/actions/security/action.yml": "runs:\n  using: composite\n  steps:\n    - uses: ./tools/security\n",
		leaf:                                  "runs:\n  using: composite\n  steps:\n    - uses: actions/checkout@v4\n    - uses: github/codeql-action/init@v3\n    - uses: github/codeql-action/analyze@v3\n",
	})
	source, input := collectSAST(t, session)
	raw, _ := input.RawValue.MarshalJSON()
	if source.Status != "complete" || string(raw) != "true" || len(input.Evidence) != 1 || input.EvidenceTotal == nil || *input.EvidenceTotal != 1 || *source.Sample.Collected != 4 || *source.Sample.Total != 4 {
		t.Fatalf("source=%+v input=%+v", source, input)
	}
	evidence := input.Evidence[0]
	if *evidence.Path != leaf || *evidence.Revision != *session.data.Repository.CommitSHA || !strings.Contains(evidence.Description, ".github/workflows/entry.yml → .github/workflows/reusable.yml → .github/actions/security/action.yml → "+leaf) {
		t.Fatalf("trace lost: %+v", evidence)
	}
	for _, reads := range session.reads {
		if reads != 1 {
			t.Fatal("configuration blob read repeatedly")
		}
	}
}

func TestSASTSharedBlobCachedAcrossPaths(t *testing.T) {
	session := sastGraphFixture(map[string]string{
		".github/workflows/entry.yml": "jobs:\n  scan:\n    steps:\n      - uses: ./one\n      - uses: ./two\n",
		"one/action.yml":              "runs:\n  using: composite\n  steps:\n    - run: semgrep ci\n",
		"two/action.yml":              "runs:\n  using: composite\n  steps:\n    - run: semgrep ci\n",
	})
	session.data.Files[2].ObjectSHA = session.data.Files[1].ObjectSHA
	source, input := collectSAST(t, session)
	if source.Status != "complete" || len(input.Evidence) != 2 || session.reads[session.data.Files[1].ObjectSHA] != 1 {
		t.Fatalf("source=%+v reads=%+v", source, session.reads)
	}
}

func TestSASTUnresolvedLocalAndExternalReferences(t *testing.T) {
	for _, tc := range []struct{ name, job, step, extraPath, extraBody, code string }{
		{"external workflow", "org/repo/.github/workflows/scan.yml@main", "", "", "", "SAST_EXTERNAL_WORKFLOW_UNSUPPORTED"},
		{"missing workflow", "./.github/workflows/missing.yml", "", "", "", "SAST_LOCAL_REFERENCE_MISSING"},
		{"workflow escape", "./.github/workflows/../../secret.yml", "", "", "", "SAST_LOCAL_REFERENCE_INVALID"},
		{"missing action", "", "./missing", "", "", "SAST_LOCAL_REFERENCE_MISSING"},
		{"action escape", "", "./../outside", "", "", "SAST_LOCAL_REFERENCE_INVALID"},
		{"external action", "", "vendor/security@v1", "", "", "SAST_EXTERNAL_ACTION_UNSUPPORTED"},
		{"JavaScript action", "", "./local", "local/action.yml", "runs:\n  using: node20\n  main: index.js\n", "SAST_ACTION_RUNTIME_UNSUPPORTED"},
		{"Docker action", "", "./local", "local/action.yml", "runs:\n  using: docker\n  image: Dockerfile\n", "SAST_ACTION_RUNTIME_UNSUPPORTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "jobs:\n  security:\n"
			if tc.job != "" {
				body += "    uses: " + tc.job + "\n"
			} else {
				body += "    steps:\n      - uses: " + tc.step + "\n"
			}
			files := map[string]string{".github/workflows/entry.yml": body}
			if tc.extraPath != "" {
				files[tc.extraPath] = tc.extraBody
			}
			source, input := collectSAST(t, sastGraphFixture(files))
			assertSASTCode(t, source, input, tc.code)
			if tc.code == "SAST_EXTERNAL_WORKFLOW_UNSUPPORTED" && !strings.Contains(source.Reason.Message, "не поддерживаются в данной версии") {
				t.Fatal("missing user-facing external workflow restriction")
			}
		})
	}
}

func TestSASTCyclesAndSymlinks(t *testing.T) {
	for _, workflow := range []bool{false, true} {
		files := map[string]string{}
		if workflow {
			files[".github/workflows/a.yml"] = "jobs:\n  shared:\n    uses: ./.github/workflows/b.yml\n"
			files[".github/workflows/b.yml"] = "jobs:\n  shared:\n    uses: ./.github/workflows/a.yml\n"
		} else {
			files[".github/workflows/entry.yml"] = "jobs:\n  security:\n    steps:\n      - uses: ./local\n"
			files["local/action.yml"] = "runs:\n  using: composite\n  steps:\n    - uses: ./local\n    - run: semgrep scan\n"
		}
		session := sastGraphFixture(files)
		source, input := collectSAST(t, session)
		assertSASTCode(t, source, input, "SAST_REFERENCE_CYCLE")
		if !workflow && len(input.Evidence) != 1 {
			t.Fatal("cycle discarded independent evidence")
		}
		for _, reads := range session.reads {
			if reads != 1 {
				t.Fatal("cyclic read repeated")
			}
		}
	}
	session := sastGraphFixture(map[string]string{
		".github/workflows/entry.yml": "jobs:\n  security:\n    steps:\n      - uses: ./local\n",
		"local/action.yml":            "../../outside",
	})
	session.data.Files[1].Mode = "120000"
	source, input := collectSAST(t, session)
	assertSASTCode(t, source, input, "SAST_LOCAL_REFERENCE_INVALID")
	if session.reads[session.data.Files[1].ObjectSHA] != 0 {
		t.Fatal("followed a symlink")
	}
}

func TestSASTLimits(t *testing.T) {
	for _, n := range []int{sastMaxDepth - 1, sastMaxDepth} {
		files := map[string]string{".github/workflows/entry.yml": "jobs:\n  security:\n    steps:\n      - uses: ./action0\n"}
		for i := 0; i < n; i++ {
			step := "run: semgrep ci"
			if i+1 < n {
				step = fmt.Sprintf("uses: ./action%d", i+1)
			}
			files[fmt.Sprintf("action%d/action.yml", i)] = "runs:\n  using: composite\n  steps:\n    - " + step + "\n"
		}
		source, input := collectSAST(t, sastGraphFixture(files))
		if n == sastMaxDepth-1 {
			if source.Status != "complete" {
				t.Fatalf("exact depth limit rejected: %+v", source)
			}
		} else {
			assertSASTCode(t, source, input, "SAST_DEPTH_LIMIT")
		}
	}
	for _, n := range []int{sastMaxFiles - 1, sastMaxFiles} {
		var steps strings.Builder
		files := map[string]string{}
		for i := 0; i < n; i++ {
			fmt.Fprintf(&steps, "      - uses: ./action%d\n", i)
			files[fmt.Sprintf("action%d/action.yml", i)] = "runs:\n  using: composite\n  steps:\n    - run: echo no scan\n"
		}
		files[".github/workflows/entry.yml"] = "jobs:\n  security:\n    steps:\n" + steps.String()
		source, input := collectSAST(t, sastGraphFixture(files))
		if n == sastMaxFiles-1 {
			if source.Status != "complete" {
				t.Fatalf("exact file limit rejected: %+v", source)
			}
		} else {
			assertSASTCode(t, source, input, "SAST_FILE_LIMIT")
		}
	}
	for _, n := range []int{sastMaxFileBytes, sastMaxFileBytes + 1} {
		body := "jobs:\n  security:\n    steps:\n      - run: echo no scan\n#"
		body += strings.Repeat("x", n-len(body))
		session := sastGraphFixture(map[string]string{".github/workflows/entry.yml": body})
		source, input := collectSAST(t, session)
		if n == sastMaxFileBytes {
			if source.Status != "complete" {
				t.Fatalf("exact byte limit rejected: %+v", source)
			}
		} else {
			assertSASTCode(t, source, input, "SAST_BYTE_LIMIT")
			if len(session.reads) != 0 {
				t.Fatal("read an oversized blob despite its known size")
			}
		}
	}
}

func TestSASTCommandsAndUnknownActions(t *testing.T) {
	for _, tc := range []struct{ name, step, raw, code string }{
		{"multiline semgrep", "run: |\n          # literal scan\n          semgrep scan --config=p/security-audit\n          echo done", "true", ""},
		{"semgrep action", "uses: semgrep/semgrep-action@v1", "true", ""},
		{"echo", "run: echo semgrep scan", "false", ""},
		{"script wrapper", "run: ./security.sh", "null", "SAST_SCRIPT_UNSUPPORTED"},
		{"conditional", "run: if false; then semgrep scan; fi", "null", "SAST_SCRIPT_UNSUPPORTED"},
		{"quoted Semgrep flags", "run: semgrep scan --config 'p/default'", "null", "SAST_SCRIPT_UNSUPPORTED"},
		{"opaque command", "run: security-wrapper", "null", "SAST_SCRIPT_UNSUPPORTED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, input := collectSAST(t, sastGraphFixture(map[string]string{".github/workflows/entry.yml": "jobs:\n  security:\n    steps:\n      - " + tc.step + "\n"}))
			if tc.code != "" {
				assertSASTCode(t, source, input, tc.code)
				return
			}
			raw, _ := input.RawValue.MarshalJSON()
			if source.Status != "complete" || string(raw) != tc.raw {
				t.Fatalf("source=%+v raw=%s", source, raw)
			}
		})
	}
}

func TestSASTCancelledBeforeReads(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	session := sastGraphFixture(map[string]string{".github/workflows/entry.yml": "jobs: {}"})
	result := SASTInput(ctx, session, domain.SourceState{Status: "complete"})
	if len(session.reads) != 0 || result.Sources[0].Status != "partial" || result.Sources[0].Reason.Code != "SAST_SCAN_CANCELLED" {
		t.Fatalf("%+v", result)
	}
}

func TestSASTTotalByteLimit(t *testing.T) {
	for _, n := range []int{4, 5} {
		files := map[string]string{}
		for i := 0; i < n; i++ {
			body := "jobs:\n  scan:\n    steps:\n      - run: echo no scan\n#"
			body += strings.Repeat("x", sastMaxFileBytes-len(body))
			files[fmt.Sprintf(".github/workflows/scan%d.yml", i)] = body
		}
		source, input := collectSAST(t, sastGraphFixture(files))
		if n == 4 {
			if source.Status != "complete" {
				t.Fatalf("exact total byte limit rejected: %+v", source)
			}
		} else {
			assertSASTCode(t, source, input, "SAST_BYTE_LIMIT")
		}
	}
}

func TestSASTAmbiguousActionAndMissingReadsAreCached(t *testing.T) {
	session := sastGraphFixture(map[string]string{
		".github/workflows/entry.yml": "jobs:\n  scan:\n    steps:\n      - uses: ./local\n",
		"local/action.yml":            "runs:\n  using: composite\n  steps:\n    - run: semgrep ci\n",
		"local/action.yaml":           "runs:\n  using: composite\n  steps:\n    - run: echo no scan\n",
	})
	source, input := collectSAST(t, session)
	assertSASTCode(t, source, input, "SAST_ACTION_MANIFEST_AMBIGUOUS")
	if len(session.reads) != 1 {
		t.Fatal("read an ambiguous action")
	}
	session = sastGraphFixture(map[string]string{
		".github/workflows/entry.yml": "jobs:\n  scan:\n    steps:\n      - uses: ./local\n      - uses: ./local\n",
		"local/action.yml":            "runs:\n  using: composite\n  steps:\n    - run: semgrep ci\n",
	})
	delete(session.blobs, session.data.Files[1].ObjectSHA)
	source, input = collectSAST(t, session)
	assertSASTCode(t, source, input, "SAST_WORKFLOW_UNREADABLE")
	if session.reads[session.data.Files[1].ObjectSHA] != 1 {
		t.Fatal("retried a failed configuration read")
	}
}

func TestSASTEvidenceLimitAndIncompleteTree(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < evidenceLimit+1; i++ {
		files[fmt.Sprintf(".github/workflows/scan%02d.yml", i)] = "jobs:\n  scan:\n    steps:\n      - run: semgrep ci\n"
	}
	session := sastGraphFixture(files)
	source, input := collectSAST(t, session)
	if source.Status != "complete" || len(input.Evidence) != evidenceLimit || !input.EvidenceLimited || *input.EvidenceTotal != evidenceLimit+1 {
		t.Fatalf("source=%+v input=%+v", source, input)
	}
	partialTree := domain.SourceState{Status: "partial", Reason: &domain.Reason{Code: "GIT_PATH_LIMIT", Message: "Дерево неполное", CannotConclude: "Полнота неизвестна"}}
	session = sastGraphFixture(files)
	collected := SASTInput(t.Context(), session, partialTree)
	source, input = collected.Sources[0], collected.Inputs[0].Value
	assertSASTCode(t, source, input, "GIT_PATH_LIMIT")
	if len(input.Evidence) != evidenceLimit {
		t.Fatal("incomplete tree discarded confirmed SAST evidence")
	}
}
