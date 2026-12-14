package validator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/graph"
)

// GitValidator compares worktree changes with feature graph updates.
type GitValidator struct {
	repoRoot string
}

type gitChange struct {
	path         string
	previousPath string // The source of a rename, when present.
}

// NewGitValidator creates a Git validator for an existing repository directory.
func NewGitValidator(repoRoot string) (*GitValidator, error) {
	root, err := repositoryRoot(repoRoot)
	if err != nil {
		return nil, err
	}
	return &GitValidator{repoRoot: root}, nil
}

// ChangedPaths returns every staged, unstaged, renamed, or untracked path.
// Both sides of a rename are included. Feature Guard metadata is excluded.
func (v *GitValidator) ChangedPaths(ctx context.Context) ([]string, error) {
	changes, err := v.collectChanges(ctx)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]struct{})
	for _, change := range changes {
		for _, path := range []string{change.path, change.previousPath} {
			if path == "" || isGraphMetadata(path) {
				continue
			}
			normalized, err := graph.NormalizeRepoPath(v.repoRoot, path)
			if err != nil {
				return nil, fmt.Errorf("Git path %q: %w", path, err)
			}
			if !isGraphMetadata(normalized) {
				paths[normalized] = struct{}{}
			}
		}
	}
	result := make([]string, 0, len(paths))
	for path := range paths {
		result = append(result, path)
	}
	sort.Strings(result)
	return result, nil
}

// CheckUpdatedFeatures reports changed paths not reconciled by session updates.
// Existing paths must belong to a current updated node. Deleted or renamed-away
// paths must have every former owner updated and be absent from the current graph.
func (v *GitValidator) CheckUpdatedFeatures(ctx context.Context, baseline, current *graph.FeatureGraph, updatedIDs []string) error {
	if v == nil {
		return fmt.Errorf("Git validator is nil")
	}
	if baseline == nil || current == nil {
		return fmt.Errorf("baseline and current feature graphs are required")
	}
	if err := baseline.ValidateReferences(); err != nil {
		return fmt.Errorf("invalid baseline graph: %w", err)
	}
	if err := current.ValidateReferences(); err != nil {
		return fmt.Errorf("invalid current graph: %w", err)
	}
	before, err := v.ownersByPath(baseline)
	if err != nil {
		return fmt.Errorf("invalid baseline graph: %w", err)
	}
	after, err := v.ownersByPath(current)
	if err != nil {
		return fmt.Errorf("invalid current graph: %w", err)
	}
	changedPaths, err := v.ChangedPaths(ctx)
	if err != nil {
		return err
	}
	updated := make(map[string]struct{}, len(updatedIDs))
	for _, id := range updatedIDs {
		updated[id] = struct{}{}
	}
	var issues []string
	for _, path := range changedPaths {
		_, statErr := os.Lstat(filepath.Join(v.repoRoot, filepath.FromSlash(path)))
		switch {
		case statErr == nil:
			if !containsUpdatedOwner(after[path], updated) {
				issues = append(issues, fmt.Sprintf("%q exists but is not assigned to a feature updated in this session; add it to a feature and call upsert_feature", path))
			}
		case errors.Is(statErr, os.ErrNotExist):
			formerOwners := before[path]
			if len(formerOwners) == 0 {
				issues = append(issues, fmt.Sprintf("%q is deleted or renamed away but has no former feature owner; reconcile the Git change", path))
				continue
			}
			for _, id := range formerOwners {
				if _, ok := updated[id]; !ok {
					issues = append(issues, fmt.Sprintf("%q is deleted or renamed away; call upsert_feature for former owner %q", path, id))
				}
			}
			for _, id := range after[path] {
				issues = append(issues, fmt.Sprintf("%q is deleted or renamed away but remains in current feature %q; remove the stale path and call upsert_feature", path, id))
			}
		default:
			return fmt.Errorf("inspect changed path %q: %w", path, statErr)
		}
	}
	if len(issues) > 0 {
		return fmt.Errorf("feature graph drift:\n- %s", strings.Join(issues, "\n- "))
	}
	return nil
}

func containsUpdatedOwner(owners []string, updated map[string]struct{}) bool {
	for _, id := range owners {
		if _, ok := updated[id]; ok {
			return true
		}
	}
	return false
}

func (v *GitValidator) ownersByPath(g *graph.FeatureGraph) (map[string][]string, error) {
	owners := make(map[string][]string)
	ids := make([]string, 0, len(g.Features))
	for id := range g.Features {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, file := range g.Features[id].Files {
			path, err := graph.NormalizeRepoPath(v.repoRoot, file)
			if err != nil {
				return nil, fmt.Errorf("feature %q file %q: %w", id, file, err)
			}
			owners[path] = append(owners[path], id)
		}
	}
	return owners, nil
}

func isGraphMetadata(path string) bool {
	if strings.HasPrefix(path, ".featguard/activities/") && strings.HasSuffix(path, ".puml") && !strings.Contains(strings.TrimPrefix(path, ".featguard/activities/"), "/") {
		return true
	}
	switch path {
	case ".featguard/graph.json", ".featguard/graph.lock",
		".featguard/use-case.puml", ".featguard/class.puml",
		".featguard/01-use-case.puml", ".featguard/02-activity.puml", ".featguard/03-class.puml":
		return true
	default:
		return false
	}
}

func (v *GitValidator) collectChanges(ctx context.Context) ([]gitChange, error) {
	if v == nil {
		return nil, fmt.Errorf("Git validator is nil")
	}
	if ctx == nil {
		return nil, fmt.Errorf("context is nil")
	}
	status, err := v.gitStatus(ctx)
	if err != nil {
		return nil, err
	}
	diffs, err := v.gitDiff(ctx)
	if err != nil {
		return nil, err
	}
	return append(status, diffs...), nil
}

func (v *GitValidator) gitStatus(ctx context.Context) ([]gitChange, error) {
	output, err := v.runGit(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	tokens, err := splitNUL(output)
	if err != nil {
		return nil, fmt.Errorf("parse git status: %w", err)
	}
	var changes []gitChange
	for i := 0; i < len(tokens); i++ {
		record := tokens[i]
		if len(record) < 4 || record[2] != ' ' {
			return nil, fmt.Errorf("parse git status: malformed record %q", record)
		}
		change := gitChange{path: record[3:]}
		if record[0] == 'R' || record[1] == 'R' || record[0] == 'C' || record[1] == 'C' {
			i++
			if i >= len(tokens) {
				return nil, fmt.Errorf("parse git status: missing rename source for %q", change.path)
			}
			if record[0] == 'R' || record[1] == 'R' {
				change.previousPath = tokens[i]
			}
		}
		changes = append(changes, change)
	}
	return changes, nil
}

func (v *GitValidator) gitDiff(ctx context.Context) ([]gitChange, error) {
	var changes []gitChange
	for _, args := range [][]string{
		{"diff", "--name-status", "-z", "-M", "--"},
		{"diff", "--cached", "--name-status", "-z", "-M", "--"},
	} {
		output, err := v.runGit(ctx, args...)
		if err != nil {
			return nil, err
		}
		tokens, err := splitNUL(output)
		if err != nil {
			return nil, fmt.Errorf("parse git diff: %w", err)
		}
		for i := 0; i < len(tokens); {
			status := tokens[i]
			i++
			if status == "" || i >= len(tokens) {
				return nil, fmt.Errorf("parse git diff: malformed status %q", status)
			}
			change := gitChange{}
			if status[0] == 'R' || status[0] == 'C' {
				if i+1 >= len(tokens) {
					return nil, fmt.Errorf("parse git diff: missing rename paths after %q", status)
				}
				if status[0] == 'R' {
					change.previousPath = tokens[i]
				}
				change.path = tokens[i+1]
				i += 2
			} else {
				change.path = tokens[i]
				i++
			}
			changes = append(changes, change)
		}
	}
	return changes, nil
}

func (v *GitValidator) runGit(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", v.repoRoot}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	output, err := cmd.Output()
	if err == nil {
		return output, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return nil, fmt.Errorf("git %s: %s: %w", strings.Join(args, " "), strings.TrimSpace(string(exitErr.Stderr)), err)
	}
	return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
}

func splitNUL(output []byte) ([]string, error) {
	if len(output) == 0 {
		return nil, nil
	}
	if output[len(output)-1] != 0 {
		return nil, fmt.Errorf("output is not NUL terminated")
	}
	return strings.Split(string(output[:len(output)-1]), "\x00"), nil
}
