package github

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

const ciRepoPath = "/repos/owner/repo"

func ciTestInputs() (domain.RepositoryMetadata, domain.Window) {
	branch := "release/main"
	return domain.RepositoryMetadata{Platform: "github", GitHubID: "42", Owner: "owner", Name: "repo",
			CanonicalURL: "https://github.com/owner/repo", DefaultBranch: &branch}, domain.Window{
			From:  time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
			Until: time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC),
		}
}

func runFixture(id string, attempt, day int, conclusion string) string {
	return fmt.Sprintf(`{"id":%s,"run_attempt":%d,"head_branch":"release/main","head_sha":"%s","created_at":"2026-11-01T10:00:00Z","run_started_at":"2026-11-%02dT11:00:00Z","updated_at":"2026-11-%02dT11:30:00Z","status":"completed","conclusion":"%s"}`,
		id, attempt, strings.Repeat("a", 40), day, day, conclusion)
}

func runsFixture(total int, items ...string) string {
	return fmt.Sprintf(`{"total_count":%d,"workflow_runs":[%s]}`, total, strings.Join(items, ","))
}

func nextPageFixture(path string, page int) http.Header {
	return http.Header{"Link": {fmt.Sprintf("<%s%s?page=%d>; rel=\"next\"", apiOrigin, path, page)}}
}

func TestCollectCIPaginatesAndKeepsAttemptsSeparate(t *testing.T) {
	const largeID = "9007199254740993"
	repo, window := ciTestInputs()
	run1 := runFixture(largeID, 1, 1, "failure")
	run2 := runFixture(largeID, 2, 2, "success")
	const rulesPath = ciRepoPath + "/rules/branches/release%2Fmain"
	const runsPath = ciRepoPath + "/actions/runs"
	client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.EscapedPath() {
		case ciRepoPath + "/branches/release%2Fmain":
			return response(200, `{"name":"release/main","protected":false}`, nil), nil
		case rulesPath:
			if r.URL.Query().Get("page") == "1" {
				return response(200, `[{"ruleset_id":3,"type":"pull_request"}]`, nextPageFixture(rulesPath, 2)), nil
			}
			return response(200, `[{"ruleset_id":8,"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"build"}]}}]`, nil), nil
		case runsPath:
			if r.URL.Query().Get("created") != "2026-07-01T00:00:00Z..2026-11-18T00:00:00Z" || r.URL.Query().Get("branch") != "release/main" {
				t.Fatalf("unexpected window query: %s", r.URL)
			}
			if r.URL.Query().Get("page") == "1" {
				return response(200, runsFixture(3, run2, runFixture("12", 1, 1, "success")), nextPageFixture("/repositories/42/actions/runs", 2)), nil
			}
			return response(200, runsFixture(3, run2, runFixture("13", 1, 1, "neutral")), nil), nil
		case runsPath + "/" + largeID + "/attempts/1":
			return response(200, run1, nil), nil
		default:
			t.Fatalf("unexpected request %s", r.URL)
			return nil, nil
		}
	})}, "")
	ci, sources := client.CollectCI(t.Context(), repo, window)
	if len(ci.Attempts) != 4 || len(ci.Rules) != 2 || sources[0].Status != "complete" || sources[1].Status != "complete" {
		t.Fatalf("CI=%+v sources=%+v", ci, sources)
	}
	latest, found := ci.LatestCompleted(window)
	checks := ci.RequiredChecks(sources[1])
	if !found || latest.RunID != largeID || latest.Attempt != 2 || latest.Conclusion != "success" || len(ci.CompletedAttempts(window)) != 3 ||
		latest.ObtainedAt.IsZero() || checks == nil || !*checks {
		t.Fatalf("latest=%+v checks=%v", latest, checks)
	}
}

func TestCollectCIPreservesPartialActionsAndUnknownProtection(t *testing.T) {
	repo, window := ciTestInputs()
	const runsPath = ciRepoPath + "/actions/runs"
	client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.EscapedPath() {
		case ciRepoPath + "/branches/release%2Fmain":
			return response(200, `{"name":"release/main","protected":true}`, nil), nil
		case ciRepoPath + "/branches/release%2Fmain/protection/required_status_checks":
			return response(404, `{"message":"Not Found","request_id":"private-upstream-detail"}`, nil), nil
		case ciRepoPath + "/rules/branches/release%2Fmain":
			return response(200, `[{"ruleset_id":8,"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"build"}]}}]`, nil), nil
		case runsPath:
			switch r.URL.Query().Get("page") {
			case "1":
				return response(200, runsFixture(4, runFixture("1", 1, 1, "success"), runFixture("2", 1, 1, "success")), nextPageFixture(runsPath, 2)), nil
			case "2":
				return response(200, runsFixture(4, runFixture("2", 1, 1, "failure"), `{"id":3}`), nextPageFixture(runsPath, 3)), nil
			default:
				return response(403, `{"message":"Resource not accessible"}`, nil), nil
			}
		default:
			t.Fatalf("unexpected request %s", r.URL)
			return nil, nil
		}
	})}, "")
	ci, sources := client.CollectCI(t.Context(), repo, window)
	actions, rules := sources[0], sources[1]
	if len(ci.Attempts) != 1 || ci.Attempts[0].RunID != "1" || actions.Status != "partial" ||
		actions.Reason.Code != "GITHUB_CI_ACCESS_UNAVAILABLE" || actions.Sample.Total != nil ||
		actions.Sample.Excluded == nil || *actions.Sample.Excluded != 2 || actions.ObtainedAt == nil {
		t.Fatalf("actions=%+v attempts=%+v", actions, ci.Attempts)
	}
	if len(ci.Rules) != 1 || rules.Status != "partial" || rules.Reason.Code != "GITHUB_CI_ACCESS_UNAVAILABLE" ||
		ci.RequiredChecks(rules) != nil || ci.BranchProtectedAt == nil || ci.BranchProtectedAt.IsZero() {
		t.Fatalf("unknown protection became false: %+v", rules)
	}
	if rules.Reason.Message != "У RepoPulse нет доступа к настройкам обязательных проверок в этом репозитории." {
		t.Fatalf("missing or unsafe explanation of protected branch lookup: %+v", rules.Reason)
	}
	if !strings.Contains(actions.Reason.Message, "отказал в доступе") || !strings.Contains(actions.Reason.Message, "список запусков GitHub Actions") ||
		strings.Contains(actions.Reason.Message, "403") {
		t.Fatalf("wrong explanation of Actions lookup: %+v", actions.Reason)
	}
}

func TestCollectCIDistinguishesEmptyRunsFromDeniedAccess(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			repo, window := ciTestInputs()
			client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.EscapedPath() {
				case ciRepoPath + "/branches/release%2Fmain":
					return response(200, `{"name":"release/main","protected":false}`, nil), nil
				case ciRepoPath + "/rules/branches/release%2Fmain":
					return response(200, `[]`, nil), nil
				default:
					return response(status, runsFixture(0), nil), nil
				}
			})}, "")
			ci, sources := client.CollectCI(t.Context(), repo, window)
			present := ci.RunsPresent(sources[0])
			if status == http.StatusOK && (present == nil || *present || sources[0].Status != "complete") ||
				status != http.StatusOK && (present != nil || sources[0].Status != "unavailable") {
				t.Fatalf("status %d: actions=%+v present=%v", status, sources[0], present)
			}
			if status == http.StatusUnauthorized {
				reason := sources[0].Reason
				if reason == nil || !strings.Contains(reason.Message, "требует действующую авторизацию") || strings.Contains(reason.Message, "401") {
					t.Fatalf("authentication problem should be explained without the status: %+v", reason)
				}
			}
		})
	}
}

func TestActionsRetainsFirstPageWhenSecondResponseIsTruncated(t *testing.T) {
	repo, window := ciTestInputs()
	const path = ciRepoPath + "/actions/runs"
	calls := 0
	client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Query().Get("page") {
		case "1":
			return response(200, runsFixture(2, runFixture("1", 1, 1, "success")), nextPageFixture(path, 2)), nil
		case "2":
			reply := response(200, "", nil)
			reply.Body = io.NopCloser(io.MultiReader(strings.NewReader(`{"total_count":2,"workflow_runs":[`), iotest.ErrReader(io.ErrUnexpectedEOF)))
			return reply, nil
		default:
			t.Fatalf("unexpected request %s", r.URL)
			return nil, nil
		}
	})}, "")
	budget := ciBudget{client: client, remaining: ciAttempts}
	var ci domain.GitHubCI
	got := budget.collectActions(t.Context(), ciRepoPath, repo, window, &ci)
	if calls != 3 || len(ci.Attempts) != 1 || ci.Attempts[0].RunID != "1" ||
		got.Status != "partial" || got.Reason == nil || got.Reason.Code != "GITHUB_CI_INTERRUPTED" || got.Sample.Total != nil {
		t.Fatalf("calls=%d attempts=%+v source=%+v", calls, ci.Attempts, got)
	}
}

func TestCIAttemptsCountRetriesWithoutRequestAfterBudget(t *testing.T) {
	calls := 0
	client := NewClient(&http.Client{Transport: transportFunc(func(_ *http.Request) (*http.Response, error) {
		calls++
		return response(429, "", http.Header{"Retry-After": {"0"}}), nil
	})}, "")
	budget := ciBudget{client: client, remaining: 2}
	_, code := budget.get(t.Context(), ciRepoPath+"/actions/runs")
	if code != "GITHUB_CI_RATE_LIMITED" || calls != 2 || budget.remaining != 0 {
		t.Fatalf("code=%s calls=%d remaining=%d", code, calls, budget.remaining)
	}
	budget.get(t.Context(), ciRepoPath+"/actions/runs?page=2")
	if calls != 2 {
		t.Fatal("a request was sent after the budget")
	}
}

func TestActionsStopsAtPageLimitAndExcludesRightBound(t *testing.T) {
	repo, window := ciTestInputs()
	const path = ciRepoPath + "/actions/runs"
	calls := 0
	client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > domain.HTTPPageLimit || r.URL.Path != path {
			t.Fatalf("unexpected request %s", r.URL)
		}
		item := runFixture(strconv.Itoa(calls), 1, calls, "success")
		if calls == 1 {
			item = strings.Replace(item, "2026-11-01T10:00:00Z", window.Until.Format(time.RFC3339), 1)
			item = strings.Replace(item, "2026-11-01T11:00:00Z", window.Until.Format(time.RFC3339), 1)
			item = strings.Replace(item, "2026-11-01T11:30:00Z", window.Until.Format(time.RFC3339), 1)
		}
		return response(200, runsFixture(11, item), nextPageFixture(path, calls+1)), nil
	})}, "")
	budget := ciBudget{client: client, remaining: ciAttempts}
	var ci domain.GitHubCI
	got := budget.collectActions(t.Context(), ciRepoPath, repo, window, &ci)
	if calls != domain.HTTPPageLimit || len(ci.Attempts) != 9 || got.Status != "partial" ||
		got.Reason == nil || got.Reason.Code != "GITHUB_CI_PAGE_LIMIT" || got.Sample.Total != nil {
		t.Fatalf("calls=%d attempts=%d source=%+v", calls, len(ci.Attempts), got)
	}
}

func TestActionsCountsUniqueAttemptsAgainstRemainingGitHubObjects(t *testing.T) {
	repo, window := ciTestInputs()
	item := runFixture("1", 1, 1, "success")
	const path = ciRepoPath + "/actions/runs"
	calls := 0
	client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls != 1 || r.URL.Path != path {
			t.Fatalf("unexpected request %s", r.URL)
		}
		return response(200, runsFixture(4, item, item, runFixture("2", 1, 1, "success"), runFixture("3", 1, 1, "success")), nextPageFixture(path, 2)), nil
	})}, "")
	ctx := domain.WithHTTPInputBudget(t.Context())
	for i := 0; i < domain.GitHubObjectLimit-2; i++ {
		domain.RecordGitHubObject(ctx, strconv.Itoa(i))
	}
	budget := ciBudget{client: client, remaining: ciAttempts}
	var ci domain.GitHubCI
	got := budget.collectActions(ctx, ciRepoPath, repo, window, &ci)
	if calls != 1 || len(ci.Attempts) != 2 || got.Status != "partial" ||
		got.Reason == nil || got.Reason.Code != "GITHUB_CI_OBJECT_LIMIT" {
		t.Fatalf("calls=%d attempts=%d source=%+v", calls, len(ci.Attempts), got)
	}
}

func TestRulesKeepUsefulDataWhenDuplicateChecksConflict(t *testing.T) {
	repo, _ := ciTestInputs()
	const path = ciRepoPath + "/rules/branches/release%2Fmain"
	client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.EscapedPath() {
		case ciRepoPath + "/branches/release%2Fmain":
			return response(200, `{"name":"release/main","protected":false}`, nil), nil
		case path:
			if r.URL.Query().Get("page") == "1" {
				return response(200, `[{"ruleset_id":2,"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"build"}]}}]`, nextPageFixture(path, 2)), nil
			}
			return response(200, `[{"ruleset_id":2,"type":"required_status_checks","parameters":{"required_status_checks":[{"context":"test"}]}},{"ruleset_id":3,"type":"pull_request"}]`, nil), nil
		default:
			t.Fatalf("unexpected request %s", r.URL)
			return nil, nil
		}
	})}, "")
	budget := ciBudget{client: client, remaining: ciAttempts}
	var facts domain.GitHubCI
	state := budget.collectRules(t.Context(), ciRepoPath, repo, &facts)
	if state.Status != "partial" || state.Reason == nil || state.Reason.Code != "GITHUB_CI_CONFLICTING_RECORD" ||
		len(facts.Rules) != 1 || facts.Rules[0].RulesetID != "3" || facts.RequiredChecks(state) != nil {
		t.Fatalf("conflicting rule retained or good data lost: %+v, %+v", state, facts)
	}
}

func TestGitHubDoesNotRetryWhenRetryAfterExceedsDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(domain.WithHTTPInputBudget(t.Context()), time.Second)
	defer cancel()
	calls := 0
	client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		deadline, ok := r.Context().Deadline()
		if parent, _ := ctx.Deadline(); !ok || deadline.After(parent) {
			t.Fatal("HTTP attempt escaped the remaining budget")
		}
		return response(429, "", http.Header{"Retry-After": {"60"}}), nil
	})}, "")
	budget := ciBudget{client: client, remaining: ciAttempts}
	_, code := budget.get(ctx, ciRepoPath+"/actions/runs")
	if calls != 1 || code != "GITHUB_CI_RATE_LIMITED" || ctx.Err() != nil {
		t.Fatalf("retry backoff exceeded the budget: calls=%d code=%s", calls, code)
	}
}

func TestCIUsesRemainingGitHubAttemptAfterGitAcquisition(t *testing.T) {
	ctx := domain.WithHTTPInputBudget(t.Context())
	for i := 1; i < domain.GitHubHTTPLimit; i++ {
		if err := domain.TakeHTTPAttempt(ctx, domain.HTTPGitHub); err != nil {
			t.Fatal(err)
		}
	}
	repo, window := ciTestInputs()
	calls := 0
	client := NewClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != ciRepoPath+"/actions/runs" {
			t.Fatalf("last GitHub attempt was not reserved for Actions: %s", r.URL)
		}
		return response(200, runsFixture(0), nil), nil
	})}, "")
	_, states := client.CollectCI(ctx, repo, window)
	if calls != 1 || states[0].Status != "complete" || states[1].Status != "unavailable" ||
		states[1].Reason.Code != "GITHUB_CI_REQUEST_LIMIT" || domain.HTTPAttemptsRemaining(ctx, domain.HTTPOSV) != 40 {
		t.Fatalf("GitHub budget reset or leaked into OSV: calls=%d states=%+v", calls, states)
	}
}
