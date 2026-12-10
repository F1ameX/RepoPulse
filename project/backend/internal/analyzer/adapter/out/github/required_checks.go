package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

const requiredCheckPRLimit = 3

const requiredChecksQuery = `
query RequiredChecks($owner: String!, $repo: String!, $number: Int!) {
  repository(owner: $owner, name: $repo) {
    fullDatabaseId
    visibility
    pullRequest(number: $number) {
      number
      state
      isDraft
      baseRefName
      headRefOid
      commits(last: 1) {
        nodes {
          commit {
            oid
            statusCheckRollup {
              contexts(first: 100) {
                nodes {
                  ... on CheckRun { id isRequired(pullRequestNumber: $number) }
                  ... on StatusContext { id isRequired(pullRequestNumber: $number) }
                }
              }
            }
          }
        }
      }
    }
  }
}`

type requiredCheckPR struct {
	Number  int    `json:"number"`
	State   string `json:"state"`
	IsDraft bool   `json:"isDraft"`
	Base    string `json:"baseRefName"`
	HeadSHA string `json:"headRefOid"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				SHA               string `json:"oid"`
				StatusCheckRollup struct {
					Contexts struct {
						Nodes []struct {
							ID         string `json:"id"`
							IsRequired bool   `json:"isRequired"`
						} `json:"nodes"`
					} `json:"contexts"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

// pullRequestRequiredCheck looks only for positive evidence on recent open PRs.
// Missing checks, including checks GitHub is still waiting for, prove nothing.
func (b *ciBudget) pullRequestRequiredCheck(ctx context.Context, root string, repo domain.RepositoryMetadata, at time.Time) *domain.PullRequestCheck {
	if b.client.token == "" || repo.DefaultBranch == nil || b.remaining < 2 {
		return nil
	}
	branch := *repo.DefaultBranch
	query := url.Values{
		"base": {branch}, "state": {"open"}, "sort": {"updated"}, "direction": {"desc"}, "per_page": {strconv.Itoa(requiredCheckPRLimit)},
	}
	response, code := b.get(ctx, root+"/pulls?"+query.Encode())
	if code != "" {
		return nil
	}
	var candidates []struct {
		Number    int       `json:"number"`
		Draft     bool      `json:"draft"`
		CreatedAt time.Time `json:"created_at"`
		Base      struct {
			Branch string `json:"ref"`
		} `json:"base"`
	}
	if json.Unmarshal(response.body, &candidates) != nil {
		return nil
	}
	for _, pr := range candidates[:min(requiredCheckPRLimit, len(candidates))] {
		if pr.Number <= 0 {
			continue
		}
		if !domain.RecordGitHubObject(ctx, root+"/pulls/"+strconv.Itoa(pr.Number)) {
			return nil
		}
		if pr.Draft || pr.Base.Branch != branch || pr.CreatedAt.IsZero() || pr.CreatedAt.After(at) {
			continue
		}
		proof, collected := b.requiredCheckForPR(ctx, repo, branch, pr.Number)
		if proof != nil || !collected {
			return proof
		}
	}
	return nil
}

func (b *ciBudget) requiredCheckForPR(ctx context.Context, repo domain.RepositoryMetadata, branch string, number int) (*domain.PullRequestCheck, bool) {
	payload, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}{requiredChecksQuery, map[string]any{"owner": repo.Owner, "repo": repo.Name, "number": number}})
	if err != nil {
		return nil, false
	}
	response, code := b.request(ctx, http.MethodPost, "/graphql", payload)
	if code != "" {
		return nil, false
	}
	var result struct {
		Errors []json.RawMessage `json:"errors"`
		Data   struct {
			Repository struct {
				ID         json.Number     `json:"fullDatabaseId"`
				Visibility string          `json:"visibility"`
				PR         requiredCheckPR `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if json.Unmarshal(response.body, &result) != nil || len(result.Errors) > 0 {
		return nil, false
	}
	got := result.Data.Repository
	if got.ID.String() != repo.GitHubID || got.Visibility != "PUBLIC" {
		return nil, false
	}
	pr := got.PR
	if pr.Number != number || pr.State != "OPEN" || pr.IsDraft || pr.Base != branch || !commitPattern.MatchString(pr.HeadSHA) ||
		len(pr.Commits.Nodes) != 1 || pr.Commits.Nodes[0].Commit.SHA != pr.HeadSHA {
		return nil, true
	}

	contexts := pr.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts.Nodes
	for _, check := range contexts[:min(100, len(contexts))] {
		if check.ID == "" || len(check.ID) > 160 {
			continue
		}
		if !domain.RecordGitHubObject(ctx, "/graphql/check/"+check.ID) {
			return nil, false
		}
		if check.IsRequired {
			return &domain.PullRequestCheck{Number: pr.Number, HeadSHA: pr.HeadSHA, ObtainedAt: response.obtainedAt}, true
		}
	}
	return nil, true
}
