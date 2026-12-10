package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

func (p *Postgres) ReserveSubmission(ctx context.Context, requested domain.Submission) (domain.Submission, bool, error) {
	if requested.Owner.Validate() != nil || !domain.ValidID(requested.ID) || !domain.ValidID(requested.RequestID) {
		return domain.Submission{}, false, domain.ErrInvalidData
	}
	// The lease exceeds the bounded preflight and its final write. Taking
	// over replaces the reservation ID, fencing out the abandoned handler.
	var at time.Time
	err := p.pool.QueryRow(ctx, `INSERT INTO analyzer.submissions AS s
		(id,owner_id,request_id,canonical_url,assessment_at,state,expected_github_id,lease_until)
		VALUES ($1,$2,$3,$4,$5,'pending',$6,now()+interval '60 seconds')
		ON CONFLICT (owner_id,request_id) DO UPDATE
		SET id=EXCLUDED.id,lease_until=EXCLUDED.lease_until
		WHERE s.state='pending' AND s.analysis_id IS NULL
			AND (s.lease_until IS NULL OR s.lease_until <= now())
			AND s.canonical_url=EXCLUDED.canonical_url AND s.expected_github_id=EXCLUDED.expected_github_id
		RETURNING assessment_at`,
		requested.ID, requested.Owner.ID, requested.RequestID, requested.CanonicalURL, requested.AssessmentAt, requested.ExpectedGitHubID).Scan(&at)
	if err == nil {
		requested.AssessmentAt = domain.UTC(at)
		return requested, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Submission{}, false, fmt.Errorf("reserve submission: %w", err)
	}

	var stored domain.Submission
	var failure []byte
	stored.Owner = requested.Owner
	err = p.pool.QueryRow(ctx, `SELECT id::text,request_id::text,canonical_url,assessment_at,state,analysis_id::text,error,expected_github_id
		FROM analyzer.submissions WHERE owner_id=$1 AND request_id=$2`, requested.Owner.ID, requested.RequestID).
		Scan(&stored.ID, &stored.RequestID, &stored.CanonicalURL, &stored.AssessmentAt, &stored.State, &stored.AnalysisID, &failure, &stored.ExpectedGitHubID)
	if err != nil {
		return domain.Submission{}, false, fmt.Errorf("read reserved submission: %w", err)
	}
	if len(failure) > 0 && json.Unmarshal(failure, &stored.Failure) != nil {
		return domain.Submission{}, false, domain.ErrInvalidData
	}
	stored.AssessmentAt = domain.UTC(stored.AssessmentAt)
	return stored, false, nil
}

func (p *Postgres) AcceptSubmission(ctx context.Context, a domain.Analysis) (domain.Analysis, error) {
	if err := a.Validate(); err != nil {
		return domain.Analysis{}, err
	}
	if a.Status != "queued" || a.Stage != nil || a.Error != nil || a.ReportID != nil ||
		a.StartedAt != nil || a.CompletedAt != nil || a.DeadlineAt != nil {
		return domain.Analysis{}, domain.ErrInvalidTransition
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return domain.Analysis{}, fmt.Errorf("begin submission acceptance: %w", err)
	}
	defer rollback(ctx, tx)
	var state, ownerID, requestID string
	var analysisID *string
	err = tx.QueryRow(ctx, `SELECT state,owner_id::text,request_id::text,analysis_id::text
		FROM analyzer.submissions WHERE id=$1 FOR UPDATE`, a.SubmissionID).
		Scan(&state, &ownerID, &requestID, &analysisID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Analysis{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Analysis{}, fmt.Errorf("lock submission: %w", err)
	}
	if ownerID != a.Owner.ID || requestID != a.RequestID {
		return domain.Analysis{}, domain.ErrUnverifiedOwner
	}
	if analysisID != nil {
		return scanAnalysis(tx.QueryRow(ctx, analysisSelect+" WHERE a.id=$1", *analysisID))
	}
	if state != "pending" {
		return domain.Analysis{}, domain.ErrInvalidTransition
	}
	repository, _ := json.Marshal(a.Repository)
	versions, _ := json.Marshal(a.Versions)
	_, err = tx.Exec(ctx, `INSERT INTO analyzer.analyses
		(id,submission_id,owner_id,canonical_url,repository,assessment_at,window_from,window_until,versions,status,created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'queued',$10)`,
		a.ID, a.SubmissionID, a.Owner.ID, a.Repository.CanonicalURL, repository, a.AssessmentAt,
		a.Window.From, a.Window.Until, versions, a.CreatedAt)
	if err != nil {
		return domain.Analysis{}, fmt.Errorf("insert accepted analysis: %w", err)
	}
	_, err = tx.Exec(ctx, `UPDATE analyzer.submissions SET state='accepted',analysis_id=$2 WHERE id=$1`, a.SubmissionID, a.ID)
	if err != nil {
		return domain.Analysis{}, fmt.Errorf("accept submission: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Analysis{}, fmt.Errorf("commit accepted submission: %w", err)
	}
	return a, nil
}

func (p *Postgres) RejectSubmission(ctx context.Context, id string, failure domain.SubmissionFailure) error {
	data, _ := json.Marshal(failure)
	tag, err := p.pool.Exec(ctx, `UPDATE analyzer.submissions SET state='rejected',error=$2
		WHERE id=$1 AND state='pending' AND analysis_id IS NULL`, id, data)
	if err != nil {
		return fmt.Errorf("reject submission: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrInvalidTransition
	}
	return nil
}

// This only avoids unnecessary I/O. It cannot select a report for reuse.
func (p *Postgres) HasFreshnessCandidate(ctx context.Context, a domain.Analysis) (bool, error) {
	var found bool
	err := p.pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM analyzer.analyses a JOIN report.reports r ON r.id=a.report_id AND r.owner_id=a.owner_id
		WHERE a.owner_id=$1 AND a.canonical_url=$2 AND a.assessment_at=$3
			AND a.window_from=$4 AND a.window_until=$5 AND a.status='completed'
			AND a.repository->>'commit_sha'=$6 AND a.repository->>'github_id'=$7 AND r.freshness_confirmed)`,
		a.Owner.ID, a.Repository.CanonicalURL, a.AssessmentAt, a.Window.From, a.Window.Until,
		a.Repository.CommitSHA, a.Repository.GitHubID).Scan(&found)
	return found, err
}

// ReuseSubmission links only this pending reservation to the original result.
// The report and its dates, analysis and history entries are never rewritten.
func (p *Postgres) ReuseSubmission(ctx context.Context, submission domain.Submission, key domain.FreshnessKey, report domain.Report) (domain.Analysis, error) {
	body, hash, valid := key.LookupIdentity()
	if !valid || key.Owner != submission.Owner || !key.AssessmentAt.Equal(submission.AssessmentAt) ||
		!domain.ValidID(report.ID) || !domain.ValidID(report.AnalysisID) {
		return domain.Analysis{}, domain.ErrInvalidData
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return domain.Analysis{}, fmt.Errorf("begin report reuse: %w", err)
	}
	defer rollback(ctx, tx)
	tag, err := tx.Exec(ctx, `UPDATE analyzer.submissions s
		SET state='reused',analysis_id=a.id,report_id=r.id
		FROM report.reports r
		JOIN analyzer.analyses a ON a.id=r.analysis_id AND a.owner_id=r.owner_id AND a.report_id=r.id
		JOIN auth.principals p ON p.id=a.owner_id
		WHERE s.id=$1 AND s.owner_id=$2 AND s.request_id=$3 AND s.state='pending' AND s.analysis_id IS NULL
			AND r.id=$4 AND a.id=$5 AND a.status='completed' AND r.owner_id=s.owner_id AND p.kind=$6
			AND r.freshness_confirmed AND r.freshness_hash=$7 AND r.freshness_key=$8::jsonb`,
		submission.ID, submission.Owner.ID, submission.RequestID, report.ID, report.AnalysisID, submission.Owner.Kind, hash, body)
	if err != nil {
		return domain.Analysis{}, fmt.Errorf("link reused report: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.Analysis{}, domain.ErrNotFound
	}
	saved, err := scanAnalysis(tx.QueryRow(ctx, analysisSelect+" WHERE a.id=$1 AND a.owner_id=$2", report.AnalysisID, submission.Owner.ID))
	if err != nil {
		return domain.Analysis{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Analysis{}, fmt.Errorf("commit report reuse: %w", err)
	}
	saved.Reused = true
	return saved, nil
}
