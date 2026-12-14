package validator

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/graph"
)

// PathChecker verifies that declared feature files exist inside a repository.
type PathChecker struct {
	repoRoot string
}

// NewPathChecker creates a checker for an existing repository directory.
func NewPathChecker(repoRoot string) (*PathChecker, error) {
	root, err := repositoryRoot(repoRoot)
	if err != nil {
		return nil, err
	}
	return &PathChecker{repoRoot: root}, nil
}

// ValidateFeatureFiles checks every declared file, reporting its original path.
func (p *PathChecker) ValidateFeatureFiles(files []string) error {
	if p == nil {
		return fmt.Errorf("path checker is nil")
	}
	for _, file := range files {
		resolved, err := p.resolveWithinRepository(file)
		if err != nil {
			return fmt.Errorf("feature file %q: %w", file, err)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return fmt.Errorf("feature file %q: %w", file, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("feature file %q is not a regular file", file)
		}
	}
	return nil
}

func (p *PathChecker) resolveWithinRepository(path string) (string, error) {
	rel, err := graph.NormalizeRepoPath(p.repoRoot, path)
	if err != nil {
		return "", err
	}
	return filepath.Join(p.repoRoot, filepath.FromSlash(rel)), nil
}

func repositoryRoot(repoRoot string) (string, error) {
	if repoRoot == "" {
		return "", fmt.Errorf("repository root is empty")
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return "", fmt.Errorf("resolve repository root: %w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve repository root symlinks: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", fmt.Errorf("stat repository root: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("repository root %q is not a directory", root)
	}
	return root, nil
}
