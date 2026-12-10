package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/F1ameX/RepoPulse/project/backend/internal/analyzer/domain"
)

type historyWalk struct {
	ids     map[string]struct{}
	commits []domain.ActivityCommit
	code    string
}

func (s *Session) walkHistory(ctx context.Context, limit int, revisionArgs ...string) historyWalk {
	args := append([]string{"rev-list", "--timestamp", "--max-count=" + strconv.Itoa(limit+1)}, revisionArgs...)
	// Each record has a timestamp, a space, a SHA-1 and a newline.
	output, err := s.command(ctx, "", max(2<<20, int64(limit+1)*64), args...)
	// Output is bounded above. Keep complete records already emitted when Git
	// is interrupted; only the completeness claim depends on the deadline.
	walk := parseHistory(output, limit)
	if err != nil {
		walk.code = "GIT_HISTORY_INTERRUPTED"
		if ReasonCode(err) == "GIT_OUTPUT_LIMIT" {
			walk.code = "GIT_OUTPUT_LIMIT"
		}
	}
	if ctx.Err() != nil {
		walk.code = "GIT_TIME_LIMIT"
	}
	return walk
}

func parseHistory(output []byte, limit int) historyWalk {
	walk := historyWalk{ids: map[string]struct{}{}}
	seen := map[string]int64{}
	rejected := map[string]bool{}
	// rev-list emits committer seconds and SHA only. Date filtering is done
	// after traversal so a skewed parent timestamp cannot hide its ancestors.
	for rest := string(output); rest != ""; {
		line, next, terminated := strings.Cut(rest, "\n")
		if !terminated {
			walk.code = "GIT_HISTORY_INVALID"
			break
		}
		rest = next
		fields := strings.Fields(line)
		if len(fields) != 2 || !hash(fields[1]) {
			walk.code = "GIT_HISTORY_INVALID"
			continue
		}
		sha := fields[1]
		seconds, parseErr := strconv.ParseInt(fields[0], 10, 64)
		// Git timestamps are unsigned; the upper bound is 9999-12-31 UTC.
		valid := parseErr == nil && seconds >= 0 && seconds <= 253402300799
		previous, exists := seen[sha]
		if !exists && len(seen) == limit {
			walk.code = "GIT_COMMIT_LIMIT"
			break
		}
		seen[sha] = seconds
		if !valid || exists && previous != seconds {
			walk.code = "GIT_HISTORY_INVALID"
			delete(walk.ids, sha)
			rejected[sha] = true
			continue
		}
		if !exists {
			walk.ids[sha] = struct{}{}
			walk.commits = append(walk.commits, domain.ActivityCommit{SHA: sha, CommittedAt: time.Unix(seconds, 0).UTC()})
		}
	}
	if len(rejected) > 0 {
		kept := walk.commits[:0]
		for _, commit := range walk.commits {
			if !rejected[commit.SHA] {
				kept = append(kept, commit)
			}
		}
		walk.commits = kept
	}
	return walk
}

func historySource(scope string, count int, code string) domain.SourceState {
	state := "unavailable"
	if count > 0 {
		state = "partial"
	}
	return source(scope, count, code, state)
}

func (s *Session) initBare(ctx context.Context, name string) (*Session, error) {
	repo := &Session{reader: s.reader, root: s.root, dir: filepath.Join(s.root, name), data: domain.GitData{Repository: s.data.Repository}}
	_, err := repo.command(ctx, "", 1<<20, "init", "--bare", "--template="+filepath.Join(s.root, "hooks"), repo.dir)
	return repo, err
}

func pinnedRefspec(sha string) string { return "+" + sha + ":refs/repopulse/pinned" }

func (s *Session) fetch(ctx context.Context, remote string, t *transport, refs string, options ...string) string {
	if ctx.Err() != nil {
		return "GIT_TIME_LIMIT"
	}
	t.clearReason()
	args := []string{"fetch", "--stdin", "--no-tags", "--no-recurse-submodules", "--no-auto-maintenance", "--no-write-fetch-head"}
	args = append(args, options...)
	_, err := s.command(ctx, refs, 1<<20, append(args, remote)...)
	if ctx.Err() != nil {
		return "GIT_TIME_LIMIT"
	}
	if _, code := t.state(); code != "" {
		return code
	}
	if err != nil {
		return "GIT_FETCH_FAILED"
	}
	return ""
}

func (s *Session) walkPinnedHistory(ctx context.Context, sha string, limit int) historyWalk {
	walk := s.walkHistory(ctx, limit, sha)
	if _, found := walk.ids[sha]; !found && walk.code == "" {
		walk.code = "GIT_REVISION_UNAVAILABLE"
	}
	return walk
}

func (s *Session) isShallow() (bool, error) {
	file, err := os.Stat(filepath.Join(s.dir, "shallow"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return file.Size() > 0, nil
}

const (
	activityCommitLimit = 50000
	activityTimeLimit   = 120 * time.Second
	activityHTTPTime    = 60 * time.Second
)

func (s *Session) collectExtendedActivity(ctx context.Context, t *transport) historyWalk {
	ctx, cancel := context.WithTimeout(ctx, activityTimeLimit)
	defer cancel()
	remote, closeProxy, err := t.serve(ctx, activityHTTPTime)
	if err != nil {
		return historyWalk{code: "GIT_FETCH_FAILED"}
	}
	defer closeProxy()
	return s.collectMainHistory(ctx, remote, t, false, activityCommitLimit, true)
}

func (s *Session) collectMainHistory(ctx context.Context, remote string, t *transport, empty bool, limit int, retryTimeout bool) historyWalk {
	if ctx.Err() != nil {
		return historyWalk{code: "GIT_TIME_LIMIT"}
	}
	sha := s.data.Repository.CommitSHA
	if sha == nil {
		if empty {
			return historyWalk{}
		}
		return historyWalk{code: "GIT_REVISION_UNAVAILABLE"}
	}
	repo, err := s.initBare(ctx, "activity.git")
	if err != nil {
		return historyWalk{code: ReasonCode(err)}
	}

	depths := []int{min(limit+1, 512), limit + 1}
	options := []string{"--filter=tree:0", ""}
	if s.reader.limits.MainHistoryOnly {
		depths = []int{0}
		options = options[:1]
	}
	var walk historyWalk
	for _, depth := range depths {
		if depth > 0 {
			options[1] = "--depth=" + strconv.Itoa(depth)
		}
		ref := pinnedRefspec(*sha) + "\n"
		code := repo.fetch(ctx, remote, t, ref, options...)
		if code == "GIT_HTTP_TIMEOUT" && retryTimeout && ctx.Err() == nil {
			code = repo.fetch(ctx, remote, t, ref, options...)
		}
		if code != "" {
			walk.code = code
			return walk
		}
		next := repo.walkPinnedHistory(ctx, *sha, limit)
		if len(next.commits) < len(walk.commits) && next.code != "" {
			// A failed local walk after deepening must not erase the first sample.
			walk.code = next.code
			return walk
		}
		walk = next
		if walk.code != "" {
			return walk
		}
		shallow, err := repo.isShallow()
		if err != nil {
			walk.code = "GIT_HISTORY_INTERRUPTED"
			return walk
		}
		if !shallow {
			return walk
		}
		if depth == limit+1 || depth == 0 {
			walk.code = "GIT_COMMIT_LIMIT"
			return walk
		}
	}
	return walk
}

func (s *Session) collectAllHistory(ctx context.Context, remote string, t *transport, main historyWalk, refCode string, empty bool) historyWalk {
	if empty {
		return historyWalk{}
	}
	all := main
	if !s.reader.limits.MainHistoryOnly && len(main.commits) > s.reader.limits.Commits {
		// The union includes the pinned ancestry. No historical contents are
		// needed when even this subset exceeds the scanning profile.
		all.commits = main.commits[:s.reader.limits.Commits]
		all.code = "GIT_COMMIT_LIMIT"
		return all
	}
	switch {
	case main.code == "GIT_COMMIT_LIMIT":
		return all
	case s.reader.limits.MainHistoryOnly && all.code == "":
		all.code = "GIT_HISTORY_MAIN_ONLY"
		return all
	case s.reader.limits.MainHistoryOnly:
		return all
	case ctx.Err() != nil:
		all.code = "GIT_TIME_LIMIT"
		return all
	case refCode != "":
		all.code = refCode
		return all
	}

	var refs strings.Builder
	for _, ref := range s.data.Refs {
		fmt.Fprintf(&refs, "+%s:%s\n", ref.ObjectSHA, ref.Name)
	}
	if sha := s.data.Repository.CommitSHA; sha != nil {
		fmt.Fprintln(&refs, pinnedRefspec(*sha))
	}
	if refs.Len() == 0 {
		all.code = "GIT_REVISION_UNAVAILABLE"
		return all
	}
	// Check the union of reachable commits before requesting historical
	// contents. Depth bounds the fetch but is not a unique-commit count.
	depth := "--depth=" + strconv.Itoa(s.reader.limits.Commits+1)
	if code := s.fetch(ctx, remote, t, refs.String(), depth, "--filter=tree:0"); code != "" {
		all.code = code
		return all
	}
	all = s.walkHistory(ctx, s.reader.limits.Commits, "--all")
	if all.code != "" {
		return all
	}
	shallow, err := s.isShallow()
	if err != nil {
		all.code = "GIT_HISTORY_INTERRUPTED"
		return all
	}
	if shallow {
		all.code = "GIT_COMMIT_LIMIT"
		return all
	}
	// Request trees and eligible blobs only after proving the commit bound.
	// Refetch bypasses negotiation: we already have the commits but deliberately
	// omitted their trees and blobs. Transfer shares the original Git budget.
	all.code = s.fetch(ctx, remote, t, refs.String(), "--refetch", "--filter=blob:limit=1048577")
	return all
}

func (s *Session) recordMainHistory(main historyWalk) {
	s.data.MainCommits = main.commits
	s.data.MainWalkComplete = s.data.Repository.CommitSHA != nil && main.code == ""
	s.data.Sources = append(s.data.Sources, historySource(domain.ActivityHistoryScope, len(main.commits), main.code))
}

func (s *Session) recordAllHistory(main, all historyWalk) {
	for _, commit := range all.commits {
		item := domain.GitCommit{SHA: commit.SHA, CommittedAt: commit.CommittedAt}
		_, inMain := main.ids[commit.SHA]
		if inMain || main.code == "" {
			item.Main = &inMain
		}
		s.data.Commits = append(s.data.Commits, item)
	}
	s.data.Sources = append(s.data.Sources, historySource("history", len(all.commits), all.code))
}
