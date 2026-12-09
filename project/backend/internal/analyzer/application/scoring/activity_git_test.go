package scoring

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

func TestActivityFromGitCommitAtAssessmentHasZeroFrequencyAndAge(t *testing.T) {
	a := domain.Analysis{AssessmentAt: assessment, Window: window(), Versions: versions()}
	data := domain.GitData{
		Sources:     []domain.SourceState{{Source: "git", Scope: domain.ActivityHistoryScope, Status: "complete"}},
		MainCommits: []domain.ActivityCommit{{SHA: "at-t", CommittedAt: assessment}},
	}
	category, err := engine(t).ActivityFromGit(a, data)
	if err != nil {
		t.Fatal(err)
	}
	frequency, last := category.Metrics[0].Input, category.Metrics[1].Input
	if frequency.Status != "complete" || last.Status != "complete" || last.ObservedAt == nil || !last.ObservedAt.Equal(assessment) {
		t.Fatalf("commit at t must be known without entering the window: %#v", category.Metrics)
	}
	closeNumber(t, rawNumber(t, frequency), 0)
	closeNumber(t, rawNumber(t, last), 0)
}

func TestActivityFromGitUsesOnlyFullWeeksForTrend(t *testing.T) {
	a := domain.Analysis{AssessmentAt: assessment, Window: window(), Versions: versions()}
	const day = 24 * time.Hour
	data := domain.GitData{
		Sources: []domain.SourceState{{Source: "git", Scope: domain.ActivityHistoryScope, Status: "complete"}},
		MainCommits: []domain.ActivityCommit{
			{SHA: "before-first-full-week", CommittedAt: assessment.Add(-22 * day)},
			{SHA: "first-week", CommittedAt: assessment.Add(-21 * day)},
			{SHA: "second-week", CommittedAt: assessment.Add(-14 * day)},
			{SHA: "third-week", CommittedAt: assessment.Add(-7 * day)},
		},
	}
	category, err := engine(t).ActivityFromGit(a, data)
	if err != nil {
		t.Fatal(err)
	}
	closeNumber(t, rawNumber(t, category.Metrics[0].Input), 4.0/20)
	if trend := category.Metrics[2].Input; trend.Status != "complete" || !slices.Equal(trend.Series, []int{1, 1, 1}) {
		t.Fatalf("expected three complete weeks: %#v", trend)
	}
}

func TestActivityFromGitPartialHistoryNeedsIndependentLastCommitProof(t *testing.T) {
	a := domain.Analysis{AssessmentAt: assessment, Window: window(), Versions: versions()}
	data := domain.GitData{
		Sources: []domain.SourceState{{Source: "git", Scope: domain.ActivityHistoryScope, Status: "partial",
			Reason: reason("GIT_HISTORY_INTERRUPTED", "Обход истории прерван")}},
		MainCommits: []domain.ActivityCommit{{SHA: "known-001", CommittedAt: assessment.Add(-9 * 24 * time.Hour)}},
	}
	e := engine(t)
	category, err := e.ActivityFromGit(a, data)
	if err != nil {
		t.Fatal(err)
	}
	if last := category.Metrics[1].Input; last.Status == "complete" || last.ObservedAt != nil || rawNumber(t, last) != nil {
		t.Fatalf("one observed commit did not prove the latest date: %#v", last)
	}

	// A complete pinned walk can prove the latest commit separately when
	// collection of the advertised refs was interrupted.
	data.MainWalkComplete = true
	category, err = e.ActivityFromGit(a, data)
	if err != nil {
		t.Fatal(err)
	}
	frequency, last, trend := category.Metrics[0].Input, category.Metrics[1].Input, category.Metrics[2].Input
	if frequency.Status != "partial" || frequency.Sample.Total != nil || rawNumber(t, frequency) != nil ||
		last.Status != "complete" || trend.Status != "unavailable" || len(trend.Series) != 0 {
		t.Fatalf("wrong independent completeness: %#v", category.Metrics)
	}
	closeNumber(t, rawNumber(t, last), 9)
}

func TestActivityFromGitShowsObservedValuesForRecentWindow(t *testing.T) {
	v := versions()
	v.Methodology, v.ScoringConfig = domain.Activity90Methodology, domain.Activity90Methodology
	a := domain.Analysis{AssessmentAt: assessment, Window: v.ActivityWindow(assessment), Versions: v}
	data := domain.GitData{
		Sources: []domain.SourceState{{Source: "git", Scope: domain.ActivityHistoryScope, Status: "partial",
			Reason: reason("GIT_TIME_LIMIT", "Обход истории прерван")}},
	}
	for i, days := range []int{91, 22, 21, 14, 14, 7, 7, 7} {
		data.MainCommits = append(data.MainCommits, domain.ActivityCommit{
			SHA: fmt.Sprint(i), CommittedAt: assessment.Add(-time.Duration(days) * 24 * time.Hour),
		})
	}
	category, err := engine(t).ActivityFromGit(a, data)
	if err != nil {
		t.Fatal(err)
	}
	if category.Status != "partial" || category.Score != nil || category.Coverage.Calculated != 0 {
		t.Fatalf("observations must not produce an activity score: %+v", category)
	}
	for _, metric := range category.Metrics {
		if metric.Input.Status != "partial" || metric.Input.Sample.Total != nil || metric.NormalizedScore != nil ||
			metric.Input.Reason == nil || metric.Input.Reason.Code != "GIT_TIME_LIMIT" {
			t.Fatalf("partial coverage lost: %+v", metric)
		}
	}
	frequency, recency, trend := category.Metrics[0].Input, category.Metrics[1].Input, category.Metrics[2].Input
	closeNumber(t, rawNumber(t, frequency), 7.0*7/90)
	closeNumber(t, rawNumber(t, recency), 7)
	closeNumber(t, rawNumber(t, trend), 70.0/41)
	if !slices.Equal(trend.Series, []int{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 2, 3}) {
		t.Fatalf("unexpected weekly observations: %v", trend.Series)
	}
}

func TestActivityScoresOnlyProvenBounds(t *testing.T) {
	e := engine(t)
	for _, tc := range []struct {
		name       string
		version    string
		commits    int
		age        time.Duration
		wantScored int
	}{
		{"both bounds", CertainActivityScoringVersion, 129, 24*time.Hour - time.Second, 2},
		{"one commit below saturation", CertainActivityScoringVersion, 128, time.Hour, 1},
		{"one full day", CertainActivityScoringVersion, 129, 24 * time.Hour, 1},
		{"neither bound", CertainActivityScoringVersion, 128, 24 * time.Hour, 0},
		{"previous scoring config", domain.Activity90Methodology, 129, time.Hour, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := versions()
			v.Methodology, v.ScoringConfig = domain.Activity90Methodology, tc.version
			at := assessment
			w := v.ActivityWindow(at)
			data := ActivityData{
				History: domain.SourceState{Source: "git", Scope: "history", Status: "partial",
					Reason: reason("GIT_TIME_LIMIT", "Обход истории прерван")},
				WindowCommits: tc.commits, LastCommitAt: pointer(at.Add(-tc.age)), Periods: []int{20, 0},
			}
			category, err := e.Activity(at, w, v, data)
			if err != nil {
				t.Fatal(err)
			}
			if category.Status != "partial" || category.Coverage.Calculated != tc.wantScored || category.Coverage.Partial != 3 {
				t.Fatalf("unexpected coverage: %+v", category)
			}
			frequency, recency, trend := category.Metrics[0], category.Metrics[1], category.Metrics[2]
			for _, metric := range category.Metrics {
				if metric.Input.Status != "partial" || metric.Input.Reason == nil || metric.Input.Sample.Total != nil {
					t.Fatalf("incorrect source coverage: %+v", metric)
				}
			}
			if tc.version == CertainActivityScoringVersion && tc.commits >= 129 {
				closeNumber(t, frequency.NormalizedScore, 100)
			} else if frequency.NormalizedScore != nil {
				t.Fatal("frequency below the ceiling or from the previous config received a score")
			}
			if tc.version == CertainActivityScoringVersion && tc.age < 24*time.Hour {
				closeNumber(t, recency.NormalizedScore, 100)
			} else if recency.NormalizedScore != nil {
				t.Fatal("recency without a proven age of zero received a score")
			}
			closeNumber(t, rawNumber(t, trend.Input), 0)
			if trend.NormalizedScore != nil {
				t.Fatal("a zero trend in the sample received a score")
			}
			if tc.wantScored == 0 {
				if category.Score != nil {
					t.Fatal("category received a score without proven metrics")
				}
			} else {
				closeNumber(t, category.Score, 100)
			}
		})
	}
}

func TestPartialTrendPublishesScoreForSampleOnly(t *testing.T) {
	e := engine(t)
	v := versions()
	v.Methodology, v.ScoringConfig = domain.Activity90Methodology, TrendSampleScoringVersion
	data := ActivityData{
		History: domain.SourceState{Source: "git", Scope: "history", Status: "partial",
			Reason: reason("GIT_TIME_LIMIT", "Обход истории прерван")},
		WindowCommits: 512, LastCommitAt: pointer(assessment.Add(-3 * time.Hour)), Periods: []int{78, 192},
	}
	w := v.ActivityWindow(assessment)
	partial, err := e.Activity(assessment, w, v, data)
	if err != nil {
		t.Fatal(err)
	}
	trend := partial.Metrics[2]
	if trend.NormalizedScore != nil || trend.SampleScore == nil || trend.Input.Status != "partial" ||
		partial.Coverage.Calculated != 2 || partial.Score == nil || *partial.Score != 100 {
		t.Fatalf("sample score affected the confirmed result: %+v", partial)
	}
	data.History.Status, data.History.Reason = "complete", nil
	complete, err := e.Activity(assessment, w, v, data)
	if err != nil {
		t.Fatal(err)
	}
	if complete.Metrics[2].NormalizedScore == nil || *complete.Metrics[2].NormalizedScore != *trend.SampleScore ||
		complete.Metrics[2].SampleScore != nil || complete.Coverage.Calculated != 3 {
		t.Fatal("the complete and sample formulas differ or their scores are not separate")
	}

	data.History.Status, data.History.Reason = "partial", reason("GIT_TIME_LIMIT", "Обход истории прерван")
	data.Periods = []int{0, 192}
	undefined, err := e.Activity(assessment, w, v, data)
	if err != nil {
		t.Fatal(err)
	}
	if undefined.Metrics[2].SampleScore != nil {
		t.Fatal("an undefined trend received a sample score")
	}
}
