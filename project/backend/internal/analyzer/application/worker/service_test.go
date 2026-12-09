package worker

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

type memoryQueue struct {
	mu       sync.Mutex
	analysis domain.Analysis
	claims   int
	stages   []string
}

func (q *memoryQueue) Expire(context.Context, time.Time) error { return nil }
func (q *memoryQueue) Claim(_ context.Context, at time.Time, budget time.Duration) (domain.Analysis, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.analysis.Status != "queued" {
		return domain.Analysis{}, domain.ErrQueueEmpty
	}
	q.claims++
	q.analysis.Status = "running"
	q.analysis.StartedAt = &at
	deadline := at.Add(budget)
	q.analysis.DeadlineAt = &deadline
	return q.analysis, nil
}
func (q *memoryQueue) Pin(_ context.Context, _ string, metadata domain.RepositoryMetadata) error {
	q.analysis.Repository = metadata
	return nil
}
func (q *memoryQueue) Advance(_ context.Context, _, stage string, now time.Time) error {
	if !domain.CanAdvance(q.analysis, stage, now) {
		return domain.ErrInvalidTransition
	}
	q.stages = append(q.stages, stage)
	q.analysis.Stage = &stage
	return nil
}
func (q *memoryQueue) Fail(_ context.Context, _ string, at time.Time, f domain.AnalysisFailure) error {
	if q.analysis.Status == "completed" || q.analysis.Status == "failed" {
		return domain.ErrInvalidTransition
	}
	q.analysis.Status = "failed"
	q.analysis.Error = &f
	q.analysis.CompletedAt = &at
	return nil
}

type fakeSession struct {
	data     domain.GitData
	closed   bool
	closeErr error
}

func (s *fakeSession) Data() domain.GitData                             { return s.data }
func (s *fakeSession) ReadBlob(context.Context, string) ([]byte, error) { return nil, nil }
func (s *fakeSession) Close() error                                     { s.closed = true; return s.closeErr }

type source struct {
	s     *fakeSession
	opens int
	err   error
}

func (s *source) OpenForAnalysis(context.Context, domain.Analysis) (GitSession, error) {
	s.opens++
	if s.err != nil {
		return nil, s.err
	}
	return s.s, nil
}

type processorFunc func(context.Context, domain.Analysis, GitSession, func(string) error) (Output, error)

func (p processorFunc) Process(ctx context.Context, a domain.Analysis, g GitSession, advance func(string) error) (Output, error) {
	return p(ctx, a, g, advance)
}

type publisher struct {
	queue   *memoryQueue
	session *fakeSession
	err     error
	calls   int
	output  domain.SnapshotData
	report  domain.ReportData
}

func (p *publisher) Complete(_ context.Context, _ string, data domain.SnapshotData, report domain.ReportData) (domain.Result, error) {
	p.calls++
	if p.session != nil && !p.session.closed {
		panic("publishing before Git cleanup")
	}
	if p.err != nil {
		return domain.Result{}, p.err
	}
	p.output = data
	p.report = report
	p.queue.analysis.Status = "completed"
	return domain.Result{}, nil
}
func setup(processor Processor, budget time.Duration) (*Service, *memoryQueue, *source, *publisher) {
	q := &memoryQueue{analysis: domain.Analysis{ID: domain.NewID(), Status: "queued"}}
	g := &source{s: &fakeSession{data: domain.GitData{Refs: []domain.GitRef{{Name: "refs/heads/main", ObjectSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}, Sources: []domain.SourceState{{Source: "git", Scope: "history", Status: "partial", Reason: &domain.Reason{Code: "GIT_COMMIT_LIMIT", Message: "limited", CannotConclude: "full history"}}}}}}
	p := &publisher{queue: q, session: g.s}
	return NewService(q, g, processor, p, budget), q, g, p
}
func usefulOutput() Output {
	value := domain.Scalar{}
	_ = value.UnmarshalJSON([]byte("false"))
	return Output{Snapshot: domain.SnapshotData{Inputs: []domain.MetricInput{{ID: "DOC_README", Status: "complete", RawValue: value}}, Sources: []domain.SourceState{{Source: "git", Scope: "history", Status: "complete"}}}}
}
func TestWorkerCompletesPartialWithoutRerunningOnRead(t *testing.T) {
	p := processorFunc(func(ctx context.Context, _ domain.Analysis, _ GitSession, advance func(string) error) (Output, error) {
		if err := advance("collecting_external"); err != nil {
			return Output{}, err
		}
		if err := advance("calculating"); err != nil {
			return Output{}, err
		}
		if err := advance("collecting_git"); !errors.Is(err, domain.ErrInvalidTransition) {
			t.Fatal("stage regressed")
		}
		return usefulOutput(), nil
	})
	worker, q, git, publisher := setup(p, time.Second)
	for range 3 {
		if _, err := worker.RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if q.analysis.Status != "completed" || q.claims != 1 || git.opens != 1 || publisher.calls != 1 || !git.s.closed {
		t.Fatal("job reran or failed")
	}
	if publisher.output.Sources[0].Status != "partial" {
		t.Fatal("processor upgraded partial Git data to complete")
	}
	if len(publisher.output.Refs) != 1 {
		t.Fatal("pinned refs not forwarded")
	}
	if len(q.stages) != 3 || q.stages[2] != "saving" {
		t.Fatal("server stages not recorded")
	}
}
func TestWorkerFailuresAndCleanup(t *testing.T) {
	for _, tc := range []struct {
		name              string
		processor         Processor
		saveErr, closeErr error
		code              string
		budget            time.Duration
	}{
		{name: "no processor", code: "ANALYSIS_FAILED", budget: time.Second},
		{name: "no usable input", processor: processorFunc(func(context.Context, domain.Analysis, GitSession, func(string) error) (Output, error) {
			return Output{}, nil
		}), code: "ANALYSIS_FAILED", budget: time.Second},
		{name: "panic", processor: processorFunc(func(context.Context, domain.Analysis, GitSession, func(string) error) (Output, error) {
			panic("raw source secret must not escape")
		}), code: "ANALYSIS_FAILED", budget: time.Second},
		{name: "save failure", processor: processorFunc(func(context.Context, domain.Analysis, GitSession, func(string) error) (Output, error) {
			return usefulOutput(), nil
		}), saveErr: errors.New("database details"), code: "REPORT_SAVE_FAILED", budget: time.Second},
		{name: "cleanup failure", processor: processorFunc(func(context.Context, domain.Analysis, GitSession, func(string) error) (Output, error) {
			return usefulOutput(), nil
		}), closeErr: errors.New("private path"), code: "ANALYSIS_FAILED", budget: time.Second},
		{name: "deadline", processor: processorFunc(func(ctx context.Context, _ domain.Analysis, _ GitSession, _ func(string) error) (Output, error) {
			<-ctx.Done()
			return Output{}, ctx.Err()
		}), code: "BUDGET_EXCEEDED", budget: 20 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker, q, git, publisher := setup(tc.processor, tc.budget)
			publisher.err = tc.saveErr
			git.s.closeErr = tc.closeErr
			worked, err := worker.RunOnce(t.Context())
			if err != nil || !worked {
				t.Fatalf("worked=%v err=%v", worked, err)
			}
			if q.analysis.Status != "failed" || q.analysis.Error == nil || q.analysis.Error.Code != tc.code || !git.s.closed {
				t.Fatalf("bad failure: %+v", q.analysis)
			}
			original := q.analysis.Error
			if _, err := worker.RunOnce(t.Context()); err != nil {
				t.Fatal(err)
			}
			if git.opens != 1 || q.analysis.Error != original {
				t.Fatal("terminal job changed")
			}
		})
	}
}

func TestWorkerPreservesGitLimitsOnlyWhenNoUsefulResult(t *testing.T) {
	for _, tc := range []struct{ reason, code, message string }{
		{"GIT_TIME_LIMIT", "BUDGET_EXCEEDED", "Превышено время анализа"},
		{"GIT_SIZE_LIMIT", "ANALYSIS_FAILED", "Репозиторий превышает ограничения анализа"},
		{"GIT_PATH_LIMIT", "ANALYSIS_FAILED", "Репозиторий превышает ограничения анализа"},
		{"GIT_COMMIT_LIMIT", "ANALYSIS_FAILED", "Репозиторий превышает ограничения анализа"},
		{"UNKNOWN_PROVIDER_ERROR", "ANALYSIS_FAILED", "Не удалось получить данные для анализа"},
	} {
		for _, usable := range []bool{false, true} {
			name := tc.reason + "/failed"
			if usable {
				name = tc.reason + "/partial"
			}
			t.Run(name, func(t *testing.T) {
				process := processorFunc(func(context.Context, domain.Analysis, GitSession, func(string) error) (Output, error) {
					if usable {
						return usefulOutput(), nil
					}
					return Output{}, nil
				})
				runner, q, git, published := setup(process, time.Second)
				git.s.data.Sources[0].Reason = &domain.Reason{Code: tc.reason, Message: "private provider detail", CannotConclude: "token-must-not-leak"}
				if worked, err := runner.RunOnce(t.Context()); err != nil || !worked {
					t.Fatalf("worked=%v err=%v", worked, err)
				}
				if !git.s.closed {
					t.Fatal("Git session was not cleaned up")
				}
				if usable {
					if q.analysis.Status != "completed" || q.analysis.Error != nil || published.calls != 1 || published.output.Sources[0].Reason.Code != tc.reason {
						t.Fatal("Git limit discarded the useful partial result")
					}
					return
				}
				if q.analysis.Status != "failed" || q.analysis.Error == nil || q.analysis.Error.Code != tc.code || published.calls != 0 {
					t.Fatalf("incorrect terminal result: %+v", q.analysis)
				}
				if q.analysis.Error.Message != tc.message || q.analysis.Error.TraceID != q.analysis.ID || len(q.analysis.Error.FieldErrors) != 0 {
					t.Fatal("unsafe collector details escaped into the terminal failure")
				}
			})
		}
	}
}

type failedSource struct{ code string }

func (e failedSource) Error() string      { return "private provider detail" }
func (e failedSource) ReasonCode() string { return e.code }

func TestWorkerPreservesStructuredOpenLimitWithoutLeakingError(t *testing.T) {
	for _, tc := range []struct{ reason, code, message string }{
		{"GIT_TIME_LIMIT", "BUDGET_EXCEEDED", "Превышено время анализа"},
		{"GIT_SIZE_LIMIT", "ANALYSIS_FAILED", "Репозиторий превышает ограничения анализа"},
		{"UNKNOWN_PROVIDER_ERROR", "ANALYSIS_FAILED", "Не удалось завершить анализ"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			runner, q, git, published := setup(nil, time.Second)
			git.err = fmt.Errorf("private process path: %w", failedSource{tc.reason})
			if worked, err := runner.RunOnce(t.Context()); err != nil || !worked {
				t.Fatalf("worked=%v err=%v", worked, err)
			}
			if q.analysis.Status != "failed" || q.analysis.Error == nil || q.analysis.Error.Code != tc.code || published.calls != 0 ||
				q.analysis.Error.Message != tc.message {
				t.Fatalf("unsafe or incorrect failure: %+v", q.analysis)
			}
		})
	}
}

func TestWorkerKeepsIndependentOutputWhenGitCannotOpen(t *testing.T) {
	for _, usable := range []bool{true, false} {
		t.Run(fmt.Sprint(usable), func(t *testing.T) {
			process := processorFunc(func(_ context.Context, _ domain.Analysis, git GitSession, _ func(string) error) (Output, error) {
				data := git.Data()
				if len(data.Refs) != 0 || len(data.Sources) != 4 || data.Sources[1].Status != "unavailable" ||
					data.Sources[1].Reason.Code != "GIT_OPEN_UNAVAILABLE" {
					t.Fatalf("missing safe Git refusal: %+v", data)
				}
				if !usable {
					return Output{}, nil
				}
				output := usefulOutput()
				output.Snapshot.Sources = []domain.SourceState{{Source: "github", Scope: domain.ActionsScope, Status: "partial"}}
				return output, nil
			})
			runner, queue, git, publisher := setup(process, time.Second)
			git.err, publisher.session = errors.New("private path"), nil
			if worked, err := runner.RunOnce(t.Context()); !worked || err != nil {
				t.Fatalf("worked=%v err=%v", worked, err)
			}
			if usable {
				if queue.analysis.Status != "completed" || publisher.calls != 1 || len(publisher.output.Sources) != 5 {
					t.Fatalf("good external data was not published: %+v", queue.analysis)
				}
			} else if queue.analysis.Status != "failed" || publisher.calls != 0 || queue.analysis.Error == nil ||
				queue.analysis.Error.Code != "ANALYSIS_FAILED" || queue.analysis.Error.Message != "Не удалось получить данные для анализа" {
				t.Fatalf("total refusal did not produce FR-05: %+v", queue.analysis)
			}
		})
	}
}

type fallbackProcessor struct{}

func (fallbackProcessor) Process(context.Context, domain.Analysis, GitSession, func(string) error) (Output, error) {
	output := usefulOutput()
	output.Report.Explanation.Mode = "deterministic_fallback"
	return output, nil
}
func (fallbackProcessor) Explain(ctx context.Context, _ domain.Analysis, _ Output) (Output, error) {
	<-ctx.Done()
	return Output{}, ctx.Err()
}

func TestExplanationTimeoutLeavesBudgetToPublishFallback(t *testing.T) {
	runner, queue, _, publisher := setup(fallbackProcessor{}, 200*time.Millisecond)
	if _, err := runner.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if queue.analysis.Status != "completed" || publisher.calls != 1 {
		t.Fatal("explanation consumed the publication budget")
	}
	if len(queue.stages) != 2 || queue.stages[0] != "explaining" || queue.stages[1] != "saving" {
		t.Fatal("explanation stages not confirmed")
	}
	if publisher.report.Explanation.FallbackReason == nil || *publisher.report.Explanation.FallbackReason != "ai_timeout" {
		t.Fatal("AI timeout reason was not published")
	}
}

type returningFallbackProcessor struct{ fallbackProcessor }

func (returningFallbackProcessor) Explain(ctx context.Context, _ domain.Analysis, output Output) (Output, error) {
	if domain.HTTPAttemptsRemaining(ctx, domain.HTTPLLM) != 1 {
		panic("worker spent an HTTP attempt before admission")
	}
	_ = domain.TakeHTTPAttempt(ctx, domain.HTTPLLM)
	<-ctx.Done()
	model, reason := "confirmed-model", "ai_timeout"
	output.Report.Explanation.Model = &model
	output.Report.Explanation.FallbackReason = &reason
	return output, nil
}

func TestWorkerPublishesFallbackMetadataAfterChildDeadline(t *testing.T) {
	runner, queue, _, publisher := setup(returningFallbackProcessor{}, 200*time.Millisecond)
	if _, err := runner.RunOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if queue.analysis.Status != "completed" || publisher.report.Explanation.Model == nil || *publisher.report.Explanation.Model != "confirmed-model" ||
		publisher.report.Explanation.FallbackReason == nil || *publisher.report.Explanation.FallbackReason != "ai_timeout" {
		t.Fatal("child deadline discarded returned fallback metadata")
	}
}
