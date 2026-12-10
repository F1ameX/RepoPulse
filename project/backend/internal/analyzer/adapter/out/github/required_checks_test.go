package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

func TestCollectCIConfirmsRequiredCheckFromOpenPullRequest(t *testing.T) {
	const branch = "release/main"
	const pullNumber = 17
	sha := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, token, node, base, repoID, errors string
		wantProof                               bool
	}{
		{name: "confirmed check", token: "test-token", base: branch, repoID: "42", node: `{"id":"check-17","isRequired":true}`, wantProof: true},
		{name: "optional check", token: "test-token", base: branch, repoID: "42", node: `{"id":"check-17","isRequired":false}`},
		{name: "wrong base branch", token: "test-token", base: "dev", repoID: "42", node: `{"id":"check-17","isRequired":true}`},
		{name: "repository identity changed", token: "test-token", base: branch, repoID: "43", node: `{"id":"check-17","isRequired":true}`},
		{name: "GraphQL error", token: "test-token", base: branch, repoID: "42", node: `{"id":"check-17","isRequired":true}`, errors: `,"errors":[{"message":"Unavailable"}]`},
		{name: "without token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, window := ciTestInputs()
			prCalls := 0
			client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.EscapedPath() {
				case ciRepoPath + "/branches/release%2Fmain":
					return response(200, `{"name":"release/main","protected":true}`, nil), nil
				case ciRepoPath + "/branches/release%2Fmain/protection/required_status_checks":
					return response(404, `{"message":"Not Found"}`, nil), nil
				case ciRepoPath + "/rules/branches/release%2Fmain":
					return response(200, `[]`, nil), nil
				case ciRepoPath + "/pulls":
					prCalls++
					if r.URL.Query().Get("base") != branch || r.URL.Query().Get("state") != "open" || r.URL.Query().Get("per_page") != "3" {
						t.Fatalf("unbounded or incorrectly scoped pull request listing: %s", r.URL)
					}
					return response(200, `[{"number":16,"draft":true,"base":{"ref":"release/main"},"created_at":"2026-11-16T10:00:00Z"},{"number":17,"base":{"ref":"release/main"},"created_at":"2026-11-15T10:00:00Z"}]`, nil), nil
				case "/graphql":
					prCalls++
					var body struct {
						Query     string         `json:"query"`
						Variables map[string]any `json:"variables"`
					}
					if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer test-token" ||
						r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&body) != nil ||
						!strings.Contains(body.Query, "isRequired(pullRequestNumber: $number)") ||
						body.Variables["number"] != float64(pullNumber) || body.Variables["owner"] != "owner" || body.Variables["repo"] != "repo" {
						t.Fatal("wrong request for required checks")
					}
					fixture := fmt.Sprintf(`{"data":{"repository":{"fullDatabaseId":%q,"visibility":"PUBLIC","pullRequest":{"number":%d,"state":"OPEN","baseRefName":%q,"headRefOid":%q,"commits":{"nodes":[{"commit":{"oid":%q,"statusCheckRollup":{"contexts":{"nodes":[%s]}}}}]}}}}%s}`,
						tc.repoID, pullNumber, tc.base, sha, sha, tc.node, tc.errors)
					return response(200, fixture, nil), nil
				case ciRepoPath + "/actions/runs":
					return response(200, runsFixture(0), nil), nil
				default:
					t.Fatalf("unexpected request %s", r.URL)
					return nil, nil
				}
			})}, tc.token)
			ctx := domain.WithHTTPInputBudget(t.Context())
			facts, sources := client.CollectCI(ctx, repo, window)
			if proof := facts.RequiredCheckPR; (proof != nil) != tc.wantProof ||
				proof != nil && (proof.Number != pullNumber || proof.HeadSHA != sha || proof.ObtainedAt.IsZero()) {
				t.Fatalf("wrong proof: %+v", proof)
			}
			wantCalls := 0
			if tc.token != "" {
				wantCalls = 2
			}
			if prCalls != wantCalls || domain.HTTPAttemptsRemaining(ctx, domain.HTTPGitHub) != domain.GitHubHTTPLimit-4-wantCalls {
				t.Fatalf("incorrect attempt budget: PR=%d, remaining=%d", prCalls, domain.HTTPAttemptsRemaining(ctx, domain.HTTPGitHub))
			}
			if sources[1].Status != "partial" || sources[1].Fingerprint != nil {
				t.Fatalf("branch rules sample claimed a full read: %+v", sources[1])
			}
		})
	}
}
