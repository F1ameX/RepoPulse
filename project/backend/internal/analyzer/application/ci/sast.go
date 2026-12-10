package ci

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/snapshot"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/worker"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

// SASTInput follows only repository-local configuration on the pinned revision.
// Unresolved references retain evidence but never produce a complete score.
func SASTInput(ctx context.Context, session worker.GitSession, tree domain.SourceState) snapshot.Collection {
	git := session.Data()
	scanner := newSASTScanner(ctx, session, git)
	roots := []string{}
	otherCI := false
	for _, file := range git.Files {
		switch file.Path {
		case ".gitlab-ci.yml", "Jenkinsfile", ".circleci/config.yml", "azure-pipelines.yml":
			otherCI = true
		}
		if workflowPath(file.Path) {
			roots = append(roots, file.Path)
		}
	}
	sort.Strings(roots)
	if tree.Status == "complete" || tree.Status == "partial" {
		for _, name := range roots {
			scanner.visit(name, false, nil, 1)
		}
	}
	source := domain.SourceState{Source: "git", Scope: "sast_workflows", Status: tree.Status, Reason: tree.Reason, ObtainedAt: tree.ObtainedAt}
	count := scanner.parsed
	source.Sample.Collected = &count
	if tree.Status == "complete" {
		switch {
		case len(scanner.reasons) > 0:
			source.Status = "partial"
			source.Reason = scanner.reason()
		case len(roots) == 0 && otherCI:
			source.Status = "not_applicable"
			source.Reason = sastReason("SAST_CONFIGURATION_UNSUPPORTED", "Формат конфигурации CI не поддерживается проверкой SAST")
		default:
			total := len(scanner.visited)
			source.Sample.Total = &total
		}
	}
	if tree.Status != "complete" && len(scanner.reasons) > 0 && source.Reason != nil {
		combined := *source.Reason
		combined.Message += ". " + scanner.reason().Message
		source.Reason = &combined
	}
	input := metricInput("SEC_SAST", "bool", source)
	input.Sample = source.Sample
	names := make([]string, 0, len(scanner.matches))
	for name := range scanner.matches {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names[:min(len(names), evidenceLimit)] {
		trace := scanner.matches[name]
		input.Evidence = append(input.Evidence, domain.Evidence{
			ID: "SEC_SAST:" + name, Source: "git", Kind: "file", Path: &name, Revision: git.Repository.CommitSHA,
			Description: "Распознана настройка CodeQL или Semgrep; цепочка: " + strings.Join(trace, " → "),
		})
	}
	input.EvidenceLimited = len(names) > len(input.Evidence)
	if source.Status == "complete" {
		input.RawValue = scalar(strconv.FormatBool(len(names) > 0))
		total := len(names)
		input.EvidenceTotal = &total
	}
	key := snapshot.Source{Name: source.Source, Scope: source.Scope}
	return snapshot.Collection{Sources: []domain.SourceState{source}, Inputs: []snapshot.Input{{Value: input, Sources: []snapshot.Source{key}}}}
}

func sastReason(code, message string) *domain.Reason {
	return &domain.Reason{Code: code, Message: message, CannotConclude: "Нельзя сделать полный вывод о настройке SAST"}
}
