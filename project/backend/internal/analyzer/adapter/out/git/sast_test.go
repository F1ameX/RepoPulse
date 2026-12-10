package git

import (
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/ci"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

func TestFilteredGitFetchPreservesLocalSASTAction(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	command(t, work, "init", "-b", "main")
	for name, body := range map[string]string{
		".github/workflows/entry.yml": "jobs:\n  security:\n    steps:\n      - uses: ./tools/scan\n",
		"tools/scan/action.yml":       "runs:\n  using: composite\n  steps:\n    - run: semgrep scan\n",
	} {
		filename := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	command(t, work, "add", ".")
	command(t, work, "commit", "-m", "SAST configuration")
	sha := command(t, work, "rev-parse", "HEAD")
	if err := os.Mkdir(filepath.Join(root, "owner"), 0700); err != nil {
		t.Fatal(err)
	}
	bare := filepath.Join(root, "owner", "repo.git")
	command(t, root, "clone", "--bare", work, bare)
	command(t, bare, "config", "uploadpack.allowFilter", "true")
	command(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	binary, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(&cgi.Handler{Path: binary, Args: []string{"http-backend"}, Dir: root,
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}})
	defer server.Close()
	branch := "main"
	metadata := domain.RepositoryMetadata{Platform: "github", GitHubID: "42", CanonicalURL: "https://github.com/owner/repo", Owner: "owner", Name: "repo", DefaultBranch: &branch, CommitSHA: &sha}
	limits := DefaultLimits()
	limits.MainHistoryOnly = true
	session, err := readerFor(t, server, limits, false).Open(t.Context(), metadata)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var tree domain.SourceState
	for _, source := range session.Data().Sources {
		if source.Scope == domain.GitTreeScope {
			tree = source
		}
	}
	result := ci.SASTInput(t.Context(), session, tree)
	input := result.Inputs[0].Value
	raw, _ := input.RawValue.MarshalJSON()
	if result.Sources[0].Status != "complete" || string(raw) != "true" || len(input.Evidence) != 1 ||
		*input.Evidence[0].Path != "tools/scan/action.yml" || *input.Evidence[0].Revision != sha ||
		!strings.Contains(input.Evidence[0].Description, "entry.yml → tools/scan/action.yml") {
		t.Fatalf("filtered Git acquisition lost local SAST configuration: source=%+v input=%+v", result.Sources[0], input)
	}
}

func TestSASTConfigurationPaths(t *testing.T) {
	for name, want := range map[string]bool{
		".github/workflows/security.yml":        true,
		".github/workflows/nested/security.yml": false,
		".github/actions/scan/action.yml":       true,
		"tools/scan/action.yaml":                true,
		"action.yml":                            true,
		"tools/scan/security.yml":               false,
		"README.md":                             false,
	} {
		if got := sastConfigurationPath(name); got != want {
			t.Fatalf("%s: got %v want %v", name, got, want)
		}
	}
}
