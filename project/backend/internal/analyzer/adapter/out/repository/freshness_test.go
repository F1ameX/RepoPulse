package repository_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/adapter/out/repository"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"github.com/F1ameX/RepoPulse/project/backend/internal/pkg/adapter/grpcfreshness"
	reportrepo "github.com/F1ameX/RepoPulse/project/backend/internal/report/adapter/out/repository"
	reportapp "github.com/F1ameX/RepoPulse/project/backend/internal/report/application/report"
)

func TestPostgresFullFreshnessReuse(t *testing.T) {
	pool := testDatabase(t)
	ctx := t.Context()
	pg := repository.NewPostgres(pool)
	reader := reportapp.NewService(reportrepo.NewPostgres(pool))
	snapshot, report := loadFixtures(t)
	owner := domain.Owner{Kind: "guest", ID: domain.NewID()}
	foreign := domain.NewID()
	for _, id := range []string{owner.ID, foreign} {
		if _, err := pool.Exec(ctx, "INSERT INTO auth.principals(id,kind,created_at) VALUES ($1,'guest',now())", id); err != nil {
			t.Fatal(err)
		}
	}
	fingerprint := domain.DatasetFingerprint("complete source contents")
	snapshot.Refs = []domain.GitRef{{Name: "refs/heads/" + *snapshot.Repository.DefaultBranch, ObjectSHA: *snapshot.Repository.CommitSHA}}
	snapshot.Sources = []domain.SourceState{
		{Source: "git", Scope: "refs", Status: "complete"},
		{Source: "git", Scope: "history", Status: "complete"},
		{Source: "git", Scope: domain.GitTreeScope, Status: "complete"},
		{Source: "github", Scope: domain.ActionsScope, Status: "complete", Fingerprint: fingerprint},
		{Source: "github", Scope: domain.BranchRulesScope, Status: "complete", Fingerprint: fingerprint},
		{Source: "osv", Scope: domain.OSVScope, Status: "complete", Fingerprint: fingerprint},
	}
	at := snapshot.AssessmentAt
	var key domain.FreshnessKey
	publish := func(id string, completed time.Time) domain.Report {
		t.Helper()
		a, err := pg.Create(ctx, domain.Analysis{
			ID: domain.NewID(), RequestID: domain.NewID(), SubmissionID: domain.NewID(), Owner: owner,
			Repository: snapshot.Repository, AssessmentAt: at, Window: snapshot.Window, CreatedAt: at,
			Versions: snapshot.Versions, Status: "queued",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := pg.Start(ctx, a.ID, at, at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		a, err = pg.Get(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		result, err := domain.NewResult(a, domain.NewID(), id, completed, snapshot.SnapshotData, report.ReportData)
		if err != nil {
			t.Fatal(err)
		}
		body, _, ok := result.SavedFreshnessIdentity()
		if !ok {
			t.Fatal("complete snapshot was not eligible for matching")
		}
		if err := json.Unmarshal(body, &key); err != nil {
			t.Fatal(err)
		}
		if err := pg.Complete(ctx, result); err != nil {
			t.Fatal(err)
		}
		return result.Report
	}
	publish("00000000-0000-0000-0000-000000000001", at.Add(time.Second))
	publish("00000000-0000-0000-0000-000000000003", at.Add(2*time.Second))
	wanted := publish("00000000-0000-0000-0000-000000000002", at.Add(2*time.Second))
	expires := time.Now().Add(time.Hour)
	verified := domain.VerifiedContext{GuestSessionID: &owner.ID, GuestExpiresAt: &expires}
	if _, err := reader.FindReusableReport(ctx, verified, key); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("historical observation alone could reuse a report: %v", err)
	}
	key.FullContextConfirmed = true // supplied by the trusted proof source in the positive case
	wire, err := grpcfreshness.Encode(key)
	if err != nil {
		t.Fatal(err)
	}
	key, err = grpcfreshness.Decode(wire)
	if err != nil {
		t.Fatal(err)
	}
	other := domain.VerifiedContext{GuestSessionID: &foreign, GuestExpiresAt: &expires}
	if _, err := reader.FindReusableReport(ctx, other, key); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign owner could look up the report: %v", err)
	}
	account := verified
	account.UserID, account.AccountExpiresAt = &foreign, &expires
	if _, err := reader.FindReusableReport(ctx, account, key); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("account inherited guest reuse: %v", err)
	}
	selected, err := reader.FindReusableReport(ctx, verified, key)
	if err != nil || selected.ID != wanted.ID || !selected.CompletedAt.Equal(wanted.CompletedAt) {
		t.Fatalf("selection: %s (%v); want %s", selected.ID, err, wanted.ID)
	}
	submission, fresh, err := pg.ReserveSubmission(ctx, domain.Submission{
		ID: domain.NewID(), RequestID: domain.NewID(), Owner: owner, CanonicalURL: snapshot.Repository.CanonicalURL, AssessmentAt: at, State: "pending",
	})
	if err != nil || !fresh {
		t.Fatalf("reserve: fresh=%v err=%v", fresh, err)
	}
	reused, err := pg.ReuseSubmission(ctx, submission, key, selected)
	if err != nil || !reused.Reused || reused.ID != wanted.AnalysisID || reused.ReportID == nil || *reused.ReportID != wanted.ID {
		t.Fatalf("reuse: %+v (%v)", reused, err)
	}
	saved, fresh, err := pg.ReserveSubmission(ctx, submission)
	if err != nil || fresh || saved.State != "reused" || saved.AnalysisID == nil || *saved.AnalysisID != wanted.AnalysisID {
		t.Fatalf("replayed reservation: %+v fresh=%v err=%v", saved, fresh, err)
	}
	for query, want := range map[string]int{
		"SELECT count(*) FROM analyzer.analyses":         3,
		"SELECT count(*) FROM report.reports":            3,
		"SELECT count(*) FROM report.history_view_items": 0,
	} {
		var count int
		if err := pool.QueryRow(ctx, query).Scan(&count); err != nil || count != want {
			t.Fatalf("%s: count %d want %d (%v)", query, count, want, err)
		}
	}
}
