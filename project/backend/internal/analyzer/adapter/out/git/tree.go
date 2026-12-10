package git

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

// treeOutput keeps complete NUL-terminated records as Git emits them, even
// when traversal is later interrupted. It stops Git once either budget is hit.
type treeOutput struct {
	remaining int
	pathLimit int
	withSizes bool
	paths     int
	pending   []byte
	files     []domain.GitFile
	invalid   bool
	limitCode string
}

func (out *treeOutput) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		if out.paths == out.pathLimit {
			out.limitCode = "GIT_PATH_LIMIT"
			return n, &readError{out.limitCode}
		}
		if out.remaining == 0 {
			out.limitCode = "GIT_OUTPUT_LIMIT"
			return n, &readError{out.limitCode}
		}
		chunk := p[:min(len(p), out.remaining)]
		end := bytes.IndexByte(chunk, 0)
		take := len(chunk)
		if end >= 0 {
			take = end + 1
			chunk = chunk[:end]
		}
		out.pending = append(out.pending, chunk...)
		out.remaining -= take
		n += take
		p = p[take:]
		if end >= 0 {
			out.paths++
			if file, ok := parseTreeEntry(out.pending, out.withSizes); ok {
				out.files = append(out.files, file)
			} else {
				out.invalid = true
			}
			out.pending = out.pending[:0]
		}
	}
	return n, nil
}

func parseTreeEntry(record []byte, withSizes bool) (domain.GitFile, bool) {
	header, path, ok := bytes.Cut(record, []byte{'\t'})
	fields := strings.Fields(string(header))
	wantFields := 3
	if withSizes {
		wantFields = 4
	}
	if !ok || len(path) == 0 || !utf8.Valid(path) || len(fields) != wantFields || !hash(fields[2]) {
		return domain.GitFile{}, false
	}
	size := int64(-1)
	switch fields[0] {
	case "100644", "100755", "120000":
		if fields[1] != "blob" {
			return domain.GitFile{}, false
		}
		if withSizes && fields[3] != "BAD" {
			var err error
			size, err = strconv.ParseInt(fields[3], 10, 64)
			if err != nil || size < 0 {
				return domain.GitFile{}, false
			}
		}
	case "160000":
		if fields[1] != "commit" || withSizes && fields[3] != "-" {
			return domain.GitFile{}, false
		}
	default:
		return domain.GitFile{}, false
	}
	return domain.GitFile{Path: string(path), Mode: fields[0], ObjectSHA: fields[2], Size: size}, true
}

// The pinned tree can establish file paths and modes without history or blobs.
// Use a separate bare repository so the shallow boundary cannot affect history.
func (s *Session) collectPinnedTree(ctx context.Context, remote string, t *transport, refCode string, empty bool) {
	if s.data.Repository.CommitSHA == nil {
		s.readTree(ctx, refCode, empty)
		return
	}
	tree, err := s.initBare(ctx, "pinned-tree.git")
	if err != nil {
		s.data.Sources = append(s.data.Sources, source(domain.GitTreeScope, 0, ReasonCode(err), "unavailable"))
		return
	}
	pinned := pinnedRefspec(*s.data.Repository.CommitSHA)
	code := tree.fetch(ctx, remote, t, pinned+"\n", "--depth=1", "--filter=blob:none")
	if code != "" {
		s.data.Sources = append(s.data.Sources, source(domain.GitTreeScope, 0, code, "unavailable"))
		return
	}
	tree.readTree(ctx, "", false)
	s.data.Files = tree.data.Files
	s.data.Sources = append(s.data.Sources, tree.data.Sources...)
	output, err := tree.command(ctx, "", 128, "rev-list", "--timestamp", "--max-count=1", *s.data.Repository.CommitSHA)
	if err == nil {
		walk := parseHistory(output, 1)
		if walk.code == "" && len(walk.commits) == 1 && walk.commits[0].SHA == *s.data.Repository.CommitSHA {
			s.data.PinnedCommit = &walk.commits[0]
		}
	}
}

func (s *Session) readTree(ctx context.Context, fetchCode string, empty bool) {
	code := ""
	sha := s.data.Repository.CommitSHA
	if sha == nil {
		code = fetchCode
		if code == "" && !empty {
			code = "GIT_REVISION_UNAVAILABLE"
		}
	} else {
		kind, err := s.command(ctx, "", 64, "cat-file", "-t", *sha)
		if err != nil || strings.TrimSpace(string(kind)) != "commit" {
			code = fetchCode
			if code == "" {
				code = "GIT_REVISION_UNAVAILABLE"
			}
		} else {
			// Read every leaf path at the pinned commit, including nested files.
			// Neither a checkout nor a language/extension filter is needed.
			out := &treeOutput{remaining: 100 << 20, pathLimit: s.reader.limits.Paths}
			err := s.runCommand(ctx, "", out, "ls-tree", "-r", "-z", "--full-tree", *sha)
			s.data.Files = append(s.data.Files, out.files...)
			switch {
			case out.limitCode != "":
				code = out.limitCode
			case err != nil:
				code = "GIT_TREE_INTERRUPTED"
			case out.invalid || len(out.pending) > 0:
				code = "GIT_TREE_INVALID"
			}
		}
	}
	if ctx.Err() != nil {
		code = "GIT_TIME_LIMIT"
	}
	state := "unavailable"
	if len(s.data.Files) > 0 {
		state = "partial"
	}
	s.data.Sources = append(s.data.Sources, source(domain.GitTreeScope, len(s.data.Files), code, state))
}

func (s *Session) fetchPinnedBlobs(ctx context.Context, remote string, files []domain.GitFile) {
	var wanted strings.Builder
	seen := map[string]bool{}
	for _, file := range files {
		if (file.Mode != "100644" && file.Mode != "100755") || !hash(file.ObjectSHA) || seen[file.ObjectSHA] {
			continue
		}
		switch file.Path {
		case "package.json", "package-lock.json", "pom.xml", "go.mod":
		default:
			if !sastConfigurationPath(file.Path) {
				continue
			}
		}
		seen[file.ObjectSHA] = true
		wanted.WriteString(file.ObjectSHA + "\n")
	}
	if wanted.Len() == 0 || ctx.Err() != nil {
		return
	}

	// Check the objects together to keep local inspection inside the acquisition budget.
	objects, err := s.command(ctx, wanted.String(), int64(len(seen))*64, "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err == nil {
		wanted.Reset()
		for line := range strings.SplitSeq(string(objects), "\n") {
			if sha, missing := strings.CutSuffix(line, " missing"); missing && seen[sha] {
				wanted.WriteString(sha + "\n")
			}
		}
	}
	if wanted.Len() > 0 && ctx.Err() == nil {
		_, _ = s.command(ctx, wanted.String(), 1<<20, "fetch", "--stdin", "--no-tags",
			"--no-recurse-submodules", "--no-auto-maintenance", "--no-write-fetch-head", remote)
	}
}

// sastConfigurationPath includes composite-action manifests even outside .github.
// Only blobs from the already pinned tree are fetched, never external actions.
func sastConfigurationPath(name string) bool {
	base, workflow := strings.CutPrefix(name, ".github/workflows/")
	if workflow && !strings.Contains(base, "/") && (strings.HasSuffix(base, ".yml") || strings.HasSuffix(base, ".yaml")) {
		return true
	}
	return name == "action.yml" || name == "action.yaml" || strings.HasSuffix(name, "/action.yml") || strings.HasSuffix(name, "/action.yaml")
}
