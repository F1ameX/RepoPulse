package repository_test

import (
	"errors"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/repository"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

func TestExpiredSubmissionResumesWithTheSameAssessmentTime(t *testing.T) {
	pool := testDatabase(t)
	ctx := t.Context()
	store := repository.NewPostgres(pool)
	owner := domain.Owner{Kind: "guest", ID: domain.NewID()}
	if _, err := pool.Exec(ctx, "INSERT INTO auth.principals(id,kind,created_at) VALUES ($1,'guest',now())", owner.ID); err != nil {
		t.Fatal(err)
	}
	input := domain.Submission{ID: domain.NewID(), Owner: owner, RequestID: domain.NewID(), CanonicalURL: "https://github.com/o/r",
		ExpectedGitHubID: "123", State: "pending", AssessmentAt: domain.UTC(time.Now())}
	first, fresh, err := store.ReserveSubmission(ctx, input)
	if err != nil || !fresh {
		t.Fatalf("reserve: fresh=%v err=%v", fresh, err)
	}
	input.ID, input.AssessmentAt = domain.NewID(), input.AssessmentAt.Add(time.Minute)
	if _, fresh, err := store.ReserveSubmission(ctx, input); err != nil || fresh {
		t.Fatalf("active reservation taken over: fresh=%v err=%v", fresh, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE analyzer.submissions SET lease_until=now() WHERE id=$1", first.ID); err != nil {
		t.Fatal(err)
	}
	taken, fresh, err := store.ReserveSubmission(ctx, input)
	if err != nil || !fresh || taken.ID != input.ID || !taken.AssessmentAt.Equal(first.AssessmentAt) {
		t.Fatalf("takeover: %+v, fresh=%v err=%v", taken, fresh, err)
	}
	if err := store.RejectSubmission(ctx, first.ID, domain.SubmissionFailure{Code: "UPSTREAM_TIMEOUT"}); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("abandoned handler retained write access: %v", err)
	}
}
