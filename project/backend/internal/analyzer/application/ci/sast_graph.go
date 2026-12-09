package ci

import (
	"bytes"
	"context"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/application/worker"
	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
	"gopkg.in/yaml.v3"
)

const (
	sastMaxDepth     = 8
	sastMaxFiles     = 64
	sastMaxFileBytes = 1 << 20
	sastMaxBytes     = 4 << 20
)

var semgrepCommand = regexp.MustCompile(`^(?:semgrep|semgrep.exe)[ \t]+(?:ci|scan)(?:[ \t]+[a-zA-Z0-9_./=:-]+)*[ \t]*$`)

type sastStep struct{ Uses, Run string }
type sastJob struct {
	Uses  string
	Steps []sastStep
}
type sastDocument struct {
	Jobs map[string]sastJob
	Runs struct {
		Using string
		Steps []sastStep
	}
}
type sastCachedDocument struct {
	value sastDocument
	valid bool
}

type sastScanner struct {
	ctx           context.Context
	session       worker.GitSession
	files         map[string]domain.GitFile
	documents     map[string]sastCachedDocument // ObjectSHA; failed reads are cached too.
	visited       map[string]bool
	active        map[string]bool
	matches       map[string][]string
	reasons       map[string]string
	parsed, bytes int
}

func newSASTScanner(ctx context.Context, session worker.GitSession, git domain.GitData) *sastScanner {
	scanner := &sastScanner{ctx: ctx, session: session, files: map[string]domain.GitFile{}, documents: map[string]sastCachedDocument{},
		visited: map[string]bool{}, active: map[string]bool{}, matches: map[string][]string{}, reasons: map[string]string{}}
	for _, file := range git.Files {
		scanner.files[file.Path] = file
	}
	return scanner
}

func workflowPath(name string) bool {
	dir, base := path.Split(name)
	return dir == ".github/workflows/" && (strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml"))
}

func (s *sastScanner) issue(code, message string) {
	if _, exists := s.reasons[code]; !exists {
		s.reasons[code] = message
	}
}
func (s *sastScanner) reason() *domain.Reason {
	codes := make([]string, 0, len(s.reasons))
	for code := range s.reasons {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	messages := make([]string, 0, len(codes))
	for _, code := range codes {
		messages = append(messages, s.reasons[code])
	}
	return sastReason(codes[0], strings.Join(messages, "; "))
}

func (s *sastScanner) match(name string, trace []string) {
	if previous, ok := s.matches[name]; !ok || len(trace) > len(previous) {
		s.matches[name] = append([]string{}, trace...)
	}
}

func (s *sastScanner) visit(name string, action bool, parents []string, depth int) {
	if s.ctx.Err() != nil {
		s.issue("SAST_SCAN_CANCELLED", "Проверка конфигурации SAST прервана")
		return
	}
	if depth > sastMaxDepth {
		s.issue("SAST_DEPTH_LIMIT", "Достигнут предел глубины 8 для локальных вызовов SAST")
		return
	}
	if s.active[name] {
		s.issue("SAST_REFERENCE_CYCLE", "В локальных вызовах workflow/actions обнаружен цикл")
		return
	}
	trace := append(append([]string{}, parents...), name)
	if s.visited[name] {
		if _, found := s.matches[name]; found {
			s.match(name, trace)
		}
		return
	}
	if len(s.visited) >= sastMaxFiles {
		s.issue("SAST_FILE_LIMIT", "Достигнут предел 64 файлов конфигурации SAST")
		return
	}
	s.visited[name] = true
	file, ok := s.files[name]
	if !ok {
		s.issue("SAST_LOCAL_REFERENCE_MISSING", "В закреплённом Git-дереве не найден локальный workflow/action: "+name)
		return
	}
	if !domain.ValidEvidencePath(name) || file.Mode != "100644" && file.Mode != "100755" {
		s.issue("SAST_LOCAL_REFERENCE_INVALID", "Локальный workflow/action имеет недопустимый путь или не является обычным файлом")
		return
	}
	cached, ok := s.documents[file.ObjectSHA]
	if !ok {
		cached = s.read(file)
		s.documents[file.ObjectSHA] = cached
	}
	if !cached.valid {
		return
	}
	doc := cached.value
	s.parsed++
	s.active[name] = true
	defer delete(s.active, name)
	if action {
		if doc.Runs.Using != "composite" {
			s.issue("SAST_ACTION_RUNTIME_UNSUPPORTED", "Локальные JavaScript/Docker actions не поддерживаются проверкой SAST в данной версии")
			return
		}
		if len(doc.Runs.Steps) == 0 {
			s.issue("SAST_WORKFLOW_UNREADABLE", "Локальный composite action не содержит корректных шагов")
			return
		}
		s.steps(name, doc.Runs.Steps, trace, depth)
		return
	}
	if len(doc.Jobs) == 0 {
		s.issue("SAST_WORKFLOW_UNREADABLE", "Workflow не содержит корректного набора jobs")
		return
	}
	jobs := make([]string, 0, len(doc.Jobs))
	for id := range doc.Jobs {
		jobs = append(jobs, id)
	}
	sort.Strings(jobs)
	for _, id := range jobs {
		job := doc.Jobs[id]
		if job.Uses != "" {
			if len(job.Steps) != 0 {
				s.issue("SAST_WORKFLOW_UNREADABLE", "Job одновременно содержит uses и steps")
			}
			s.workflow(job.Uses, trace, depth)
		} else if len(job.Steps) == 0 {
			s.issue("SAST_WORKFLOW_UNREADABLE", "Job не содержит шагов или вызова workflow")
		}
		s.steps(name, job.Steps, trace, depth)
	}
}

func (s *sastScanner) read(file domain.GitFile) sastCachedDocument {
	if file.Size > sastMaxFileBytes || s.bytes >= sastMaxBytes {
		s.issue("SAST_BYTE_LIMIT", "Превышен лимит размера конфигурации SAST: 1 МиБ на файл, 4 МиБ суммарно")
		return sastCachedDocument{}
	}
	body, err := s.session.ReadBlob(s.ctx, file.ObjectSHA)
	if err != nil {
		s.issue("SAST_WORKFLOW_UNREADABLE", "Не удалось прочитать или разобрать все workflow/actions")
		return sastCachedDocument{}
	}
	s.bytes += len(body)
	if len(body) > sastMaxFileBytes || s.bytes > sastMaxBytes {
		s.issue("SAST_BYTE_LIMIT", "Превышен лимит размера конфигурации SAST: 1 МиБ на файл, 4 МиБ суммарно")
		return sastCachedDocument{}
	}
	var document sastDocument
	decoder := yaml.NewDecoder(bytes.NewReader(body))
	if decoder.Decode(&document) != nil || decoder.Decode(new(yaml.Node)) != io.EOF {
		s.issue("SAST_WORKFLOW_UNREADABLE", "Не удалось прочитать или разобрать все workflow/actions")
		return sastCachedDocument{}
	}
	return sastCachedDocument{value: document, valid: true}
}

func localSASTPath(reference string) (string, bool) {
	if !strings.HasPrefix(reference, "./") || strings.ContainsAny(reference, "@$") {
		return "", false
	}
	name := strings.TrimPrefix(reference, "./")
	if name == "" {
		return "", true
	}
	return name, domain.ValidEvidencePath(name)
}

func (s *sastScanner) workflow(reference string, trace []string, depth int) {
	if !strings.HasPrefix(reference, "./") {
		if strings.Contains(reference, "${{") {
			s.issue("SAST_DYNAMIC_REFERENCE", "Динамические ссылки workflow/actions не поддерживаются проверкой SAST")
		} else {
			s.issue("SAST_EXTERNAL_WORKFLOW_UNSUPPORTED", "Внешние reusable workflows не поддерживаются в данной версии")
		}
		return
	}
	name, ok := localSASTPath(reference)
	if !ok || !workflowPath(name) {
		s.issue("SAST_LOCAL_REFERENCE_INVALID", "Локальный reusable workflow должен находиться в .github/workflows без выхода из репозитория")
		return
	}
	s.visit(name, false, trace, depth+1)
}

func (s *sastScanner) localAction(reference string, trace []string, depth int) {
	directory, ok := localSASTPath(reference)
	if !ok {
		s.issue("SAST_LOCAL_REFERENCE_INVALID", "Недопустимый путь локального action")
		return
	}
	yml, yaml := path.Join(directory, "action.yml"), path.Join(directory, "action.yaml")
	_, hasYML := s.files[yml]
	_, hasYAML := s.files[yaml]
	if hasYML && hasYAML {
		s.issue("SAST_ACTION_MANIFEST_AMBIGUOUS", "В локальном action одновременно найдены action.yml и action.yaml")
		return
	}
	if !hasYML && hasYAML {
		yml = yaml
	}
	s.visit(yml, true, trace, depth+1)
}

func knownInfrastructureAction(action string) bool {
	switch action {
	case "actions/checkout", "actions/setup-java", "actions/setup-node", "actions/setup-python", "actions/setup-go",
		"actions/upload-artifact", "actions/download-artifact", "actions/cache", "actions/cache/restore", "actions/cache/save",
		"gradle/actions/setup-gradle":
		return true
	default:
		return false
	}
}

func (s *sastScanner) steps(name string, steps []sastStep, trace []string, depth int) {
	for _, step := range steps {
		if s.ctx.Err() != nil {
			s.issue("SAST_SCAN_CANCELLED", "Проверка конфигурации SAST прервана")
			return
		}
		if step.Uses == "" && step.Run == "" {
			s.issue("SAST_WORKFLOW_UNREADABLE", "Шаг не содержит uses или run")
			continue
		}
		if step.Uses != "" && step.Run != "" {
			s.issue("SAST_WORKFLOW_UNREADABLE", "Шаг одновременно содержит uses и run")
			continue
		}
		if strings.HasPrefix(step.Uses, "./") {
			s.localAction(step.Uses, trace, depth)
			continue
		}
		if step.Uses != "" {
			action, ref, ok := strings.Cut(step.Uses, "@")
			action = strings.ToLower(action)
			if !ok || ref == "" || strings.Contains(step.Uses, "${{") {
				s.issue("SAST_DYNAMIC_REFERENCE", "Динамические или неполные ссылки workflow/actions не поддерживаются проверкой SAST")
				continue
			}
			switch action {
			case "github/codeql-action/analyze", "semgrep/semgrep-action":
				s.match(name, trace)
			case "github/codeql-action/init", "github/codeql-action/autobuild":
			default:
				if !knownInfrastructureAction(action) {
					s.issue("SAST_EXTERNAL_ACTION_UNSUPPORTED", "Неизвестные внешние actions не раскрываются в данной версии")
				}
			}
			continue
		}
		s.command(name, step.Run, trace)
	}
}

func (s *sastScanner) command(name, run string, trace []string) {
	for _, line := range strings.Split(run, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if semgrepCommand.MatchString(line) {
			s.match(name, trace)
			continue
		}
		inert := strings.HasPrefix(line, "echo ") || strings.HasPrefix(line, "printf ") || line == "true" || line == "false" || line == ":"
		if inert && !strings.Contains(line, "$(") && !strings.Contains(line, "${{") && !strings.ContainsAny(line, ";&|`") {
			continue
		}
		s.issue("SAST_SCRIPT_UNSUPPORTED", "Shell-скрипты, обёртки и динамические команды не раскрываются проверкой SAST в данной версии")
	}
}
