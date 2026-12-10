// Package analysis implements submission replay and persisted status reads.
package analysis

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

// Store reserves owner/request_id before any mutable external source is read.
type Store interface {
	ReserveSubmission(context.Context, domain.Submission) (domain.Submission, bool, error)
	AcceptSubmission(context.Context, domain.Analysis) (domain.Analysis, error)
	RejectSubmission(context.Context, string, domain.SubmissionFailure) error
	Get(context.Context, string) (domain.Analysis, error)
}

type Source interface {
	LookupForAnalysis(context.Context, domain.RepositoryURL) (domain.RepositoryMetadata, error)
}

// FreshnessSource can supply a current proof for the complete context. An
// ordinary metadata/HEAD lookup does not implement this capability.
type FreshnessSource interface {
	ConfirmFreshness(context.Context, domain.Analysis) (domain.FreshnessKey, bool)
}

type ReusableReports interface {
	FindReusableReport(context.Context, domain.VerifiedContext, domain.FreshnessKey) (domain.Report, error)
}

type ReuseStore interface {
	Store
	ReuseSubmission(context.Context, domain.Submission, domain.FreshnessKey, domain.Report) (domain.Analysis, error)
}

type CreateAnalysisRequest struct {
	RequestID        string
	RepositoryURL    string
	ExpectedGitHubID string
}

type CreateAnalysisCommand struct {
	Context domain.VerifiedContext
	Request CreateAnalysisRequest
}

type GetAnalysisQuery struct {
	Context    domain.VerifiedContext
	AnalysisID string
}

type Service struct {
	store    Store
	source   Source
	versions domain.Versions
	budget   time.Duration
	now      func() time.Time
	reuse    ReuseStore
	reports  ReusableReports
}

func NewServiceWithReuse(store ReuseStore, source Source, reports ReusableReports, versions domain.Versions, budget time.Duration) *Service {
	s := NewService(store, source, versions, budget)
	s.reuse, s.reports = store, reports
	return s
}

func NewService(store Store, source Source, versions domain.Versions, budget time.Duration) *Service {
	return &Service{store: store, source: source, versions: versions, budget: budget, now: time.Now}
}

var ErrRequestID = &domain.Error{Code: "VALIDATION_FAILED", Message: "request_id должен быть UUID отправки"}

func (s *Service) CreateAnalysis(ctx context.Context, command CreateAnalysisCommand) (domain.Analysis, error) {
	at := domain.UTC(s.now())
	owner, err := creationOwner(command.Context, at)
	if err != nil {
		return domain.Analysis{}, err
	}
	address, err := domain.ParseRepositoryURL(command.Request.RepositoryURL)
	if err != nil {
		return domain.Analysis{}, err
	}
	if !domain.ValidID(command.Request.RequestID) {
		return domain.Analysis{}, ErrRequestID
	}
	if command.Request.ExpectedGitHubID != "" && !domain.ValidGitHubRepositoryID(command.Request.ExpectedGitHubID) {
		return domain.Analysis{}, domain.ErrInvalidData
	}
	if err := s.versions.Validate(); err != nil || s.budget <= 0 {
		return domain.Analysis{}, domain.ErrInvalidData
	}
	// A disconnected browser must not interrupt an already reserved submission.
	// The independent bounded context still keeps logging and diagnostic values.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.budget)
	defer cancel()
	work = domain.WithHTTPInputBudget(work)
	submission, fresh, err := s.store.ReserveSubmission(work, domain.Submission{
		ID: domain.NewID(), RequestID: strings.ToLower(command.Request.RequestID), Owner: owner,
		CanonicalURL: address.CanonicalURL(), ExpectedGitHubID: command.Request.ExpectedGitHubID, AssessmentAt: at, State: "pending",
	})
	if err != nil {
		return domain.Analysis{}, err
	}
	if submission.CanonicalURL != address.CanonicalURL() || submission.ExpectedGitHubID != command.Request.ExpectedGitHubID {
		return domain.Analysis{}, domain.ErrSubmissionChanged
	}
	if !fresh {
		if submission.AnalysisID != nil {
			a, err := s.store.Get(work, *submission.AnalysisID)
			if err != nil {
				return domain.Analysis{}, err
			}
			if a.Owner != owner {
				return domain.Analysis{}, domain.ErrNotFound
			}
			a.Reused = submission.State == "reused"
			if a.Reused && (a.Status != "completed" || a.ReportID == nil) {
				return domain.Analysis{}, domain.ErrInvalidData
			}
			return a, nil
		}
		if submission.Failure != nil {
			return domain.Analysis{}, submissionError(submission.Failure.Code)
		}
		return domain.Analysis{}, domain.ErrSubmissionPending
	}
	repository, err := s.source.LookupForAnalysis(work, address)
	if err == nil {
		if repository.Validate() != nil {
			err = domain.ErrRepositoryCheck
		} else if submission.ExpectedGitHubID != "" && repository.GitHubID != submission.ExpectedGitHubID {
			err = domain.ErrRepositoryChanged
		}
	}
	if err != nil {
		failure := submissionError(errorCode(err))
		// Finalize the reserved outcome even when the source exhausted its budget.
		finish, stop := context.WithTimeout(context.WithoutCancel(work), 3*time.Second)
		defer stop()
		if saveErr := s.store.RejectSubmission(finish, submission.ID, domain.SubmissionFailure{Code: errorCode(failure)}); saveErr != nil {
			return domain.Analysis{}, saveErr
		}
		return domain.Analysis{}, failure
	}
	a := domain.Analysis{
		ID: domain.NewID(), SubmissionID: submission.ID, RequestID: submission.RequestID,
		Owner: submission.Owner, Repository: repository, AssessmentAt: submission.AssessmentAt,
		Window:   s.versions.ActivityWindow(submission.AssessmentAt),
		Versions: s.versions, Status: "queued", CreatedAt: domain.UTC(s.now()),
	}
	if err := a.Validate(); err != nil {
		return domain.Analysis{}, err
	}
	key, report, reuse := s.reusable(work, command.Context, a)
	finish, stop := context.WithTimeout(context.WithoutCancel(work), 3*time.Second)
	defer stop()
	if reuse {
		saved, err := s.reuse.ReuseSubmission(finish, submission, key, report)
		if !errors.Is(err, domain.ErrNotFound) {
			return saved, err
		}
	}
	return s.store.AcceptSubmission(finish, a)
}

func (s *Service) reusable(ctx context.Context, verified domain.VerifiedContext, a domain.Analysis) (domain.FreshnessKey, domain.Report, bool) {
	source, ok := s.source.(FreshnessSource)
	if !ok || s.reuse == nil || s.reports == nil || ctx.Err() != nil {
		return domain.FreshnessKey{}, domain.Report{}, false
	}
	key, confirmed := source.ConfirmFreshness(ctx, a)
	if !confirmed || !key.MatchesAnalysis(a) {
		return domain.FreshnessKey{}, domain.Report{}, false
	}
	if _, _, valid := key.LookupIdentity(); !valid {
		return domain.FreshnessKey{}, domain.Report{}, false
	}
	report, err := s.reports.FindReusableReport(ctx, verified, key)
	if err != nil || ctx.Err() != nil || !domain.ValidID(report.ID) || !domain.ValidID(report.AnalysisID) {
		return domain.FreshnessKey{}, domain.Report{}, false
	}
	return key, report, true
}

func (s *Service) GetAnalysis(ctx context.Context, query GetAnalysisQuery) (domain.Analysis, error) {
	now := s.now()
	if err := query.Context.Validate(now); err != nil {
		return domain.Analysis{}, err
	}
	if !domain.ValidID(query.AnalysisID) {
		return domain.Analysis{}, domain.ErrNotFound
	}
	read, cancel := context.WithTimeout(ctx, s.budget)
	defer cancel()
	a, err := s.store.Get(read, query.AnalysisID)
	if err != nil {
		return domain.Analysis{}, err
	}
	c := query.Context
	allowed := a.Owner.Kind == "account" && c.UserID != nil && strings.EqualFold(a.Owner.ID, *c.UserID) &&
		c.AccountExpiresAt != nil && now.Before(*c.AccountExpiresAt)
	allowed = allowed || (a.Owner.Kind == "guest" && c.GuestSessionID != nil && strings.EqualFold(a.Owner.ID, *c.GuestSessionID) &&
		c.GuestExpiresAt != nil && now.Before(*c.GuestExpiresAt))
	if !allowed {
		return domain.Analysis{}, domain.ErrNotFound
	}
	switch a.Status {
	case "queued", "running", "failed":
		if a.ReportID != nil {
			return domain.Analysis{}, domain.ErrInvalidData
		}
	case "completed":
		if a.ReportID == nil || !domain.ValidID(*a.ReportID) || a.CompletedAt == nil {
			return domain.Analysis{}, domain.ErrInvalidData
		}
	default:
		return domain.Analysis{}, domain.ErrInvalidData
	}
	return a, nil
}

func creationOwner(c domain.VerifiedContext, at time.Time) (domain.Owner, error) {
	if err := c.Validate(at); err != nil {
		return domain.Owner{}, err
	}
	owner := domain.Owner{Kind: "guest"}
	if c.UserID != nil {
		owner.Kind, owner.ID = "account", strings.ToLower(*c.UserID)
	} else {
		owner.ID = strings.ToLower(*c.GuestSessionID)
	}
	if owner.Validate() != nil {
		return domain.Owner{}, domain.ErrSessionRequired
	}
	return owner, nil
}

func errorCode(err error) string {
	var public *domain.Error
	if errors.As(err, &public) {
		return public.Code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return domain.ErrUpstreamTimeout.Code
	}
	return domain.ErrRepositoryCheck.Code
}

func submissionError(code string) error {
	switch code {
	case "REPOSITORY_CHANGED":
		return domain.ErrRepositoryChanged
	case "REPOSITORY_NOT_FOUND_OR_PRIVATE":
		return domain.ErrRepositoryUnavailable
	case "UPSTREAM_TIMEOUT":
		return domain.ErrUpstreamTimeout
	case "UPSTREAM_RATE_LIMITED":
		return domain.ErrUpstreamRateLimited
	default:
		return domain.ErrRepositoryCheck
	}
}
