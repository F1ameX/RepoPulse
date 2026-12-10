package analysis

import (
	"context"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/worker"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

type FreshnessCandidates interface {
	HasFreshnessCandidate(context.Context, domain.Analysis) (bool, error)
}

// CollectedFreshness only queries mutable sources when a report for the exact
// owner, revision and window can exist. It requires a fresh, complete traversal
// of those datasets; an old fingerprint, cached page or HEAD cannot prove it.
type CollectedFreshness struct {
	Source
	Candidates FreshnessCandidates
	Git        worker.GitSource
	Processor  worker.Processor
	Parameters func(domain.Versions) string
}

func (s CollectedFreshness) ConfirmFreshness(ctx context.Context, a domain.Analysis) (domain.FreshnessKey, bool) {
	if s.Git == nil || s.Processor == nil || s.Candidates == nil || s.Parameters == nil || a.Repository.CommitSHA == nil {
		return domain.FreshnessKey{}, false
	}
	found, err := s.Candidates.HasFreshnessCandidate(ctx, a)
	if err != nil || !found {
		return domain.FreshnessKey{}, false
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return domain.FreshnessKey{}, false
	}
	collect, cancel := context.WithDeadline(ctx, deadline.Add(-time.Second))
	defer cancel()
	session, err := s.Git.OpenForAnalysis(collect, a)
	if err != nil {
		return domain.FreshnessKey{}, false
	}
	output, err := s.Processor.Process(collect, a, session, func(string) error { return nil })
	closeErr := session.Close()
	if err != nil || closeErr != nil || collect.Err() != nil {
		return domain.FreshnessKey{}, false
	}
	key := domain.FreshnessKey{
		Owner: a.Owner, Repository: a.Repository, Window: a.Window, AssessmentAt: a.AssessmentAt, Versions: a.Versions,
		Refs: output.Snapshot.Refs, Sources: output.Snapshot.Sources, FullContextConfirmed: true,
		ExplanationParametersFingerprint: s.Parameters(a.Versions),
	}
	_, _, ok = key.LookupIdentity()
	return key, ok
}
