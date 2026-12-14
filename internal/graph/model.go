package graph

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const schemaVersion = 1

// FeatureGraph is the persisted feature dependency graph.
type FeatureGraph struct {
	Version  int                     `json:"version"`
	Features map[string]*FeatureNode `json:"features"`
}

// FeatureNode describes a feature, its source files, dependencies, and invariants.
type FeatureNode struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Files       []string `json:"files"`
	DependsOn   []string `json:"dependsOn"`
	Invariants  []string `json:"invariants"`
}

// FindFeature returns a feature by ID.
func (g *FeatureGraph) FindFeature(id string) (*FeatureNode, error) {
	if g == nil {
		return nil, fmt.Errorf("feature graph is nil")
	}
	node, ok := g.Features[id]
	if !ok || node == nil {
		return nil, fmt.Errorf("feature %q does not exist", id)
	}
	return node, nil
}

// ValidateReferences checks IDs and dependency references. Cycles are valid.
func (g *FeatureGraph) ValidateReferences() error {
	if g == nil {
		return fmt.Errorf("feature graph is nil")
	}
	for id, node := range g.Features {
		if id == "" || node == nil || node.ID != id {
			return fmt.Errorf("invalid feature entry %q: ID must match its map key", id)
		}
		for _, dependencyID := range node.DependsOn {
			if _, err := g.FindFeature(dependencyID); err != nil {
				return fmt.Errorf("feature %q depends on %q: %w", id, dependencyID, err)
			}
		}
	}
	return nil
}

// NormalizeRepoPath converts a path to a clean, repository-relative slash path.
// Existing symlinks must also remain within the repository.
func NormalizeRepoPath(repoRoot, path string) (string, error) {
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
	clean, err := cleanInputPath(path)
	if err != nil {
		return "", err
	}
	candidate := clean
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	candidate = filepath.Clean(candidate)
	rel, err := relativeWithin(root, candidate)
	if err != nil {
		return "", err
	}
	// Check the nearest existing ancestor so a symlinked directory cannot
	// redirect a not-yet-created feature path outside the repository.
	ancestor := candidate
	for {
		_, statErr := os.Lstat(ancestor)
		if statErr == nil {
			resolved, resolveErr := filepath.EvalSymlinks(ancestor)
			if resolveErr != nil {
				return "", fmt.Errorf("resolve path %q: %w", path, resolveErr)
			}
			if resolved != root {
				if _, err := relativeWithin(root, resolved); err != nil {
					return "", err
				}
			}
			break
		}
		if !os.IsNotExist(statErr) {
			return "", fmt.Errorf("inspect path %q: %w", path, statErr)
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", fmt.Errorf("cannot resolve path %q", path)
		}
		ancestor = parent
	}
	return filepath.ToSlash(rel), nil
}

func normalizeRelativePath(path string) (string, error) {
	clean, err := cleanInputPath(path)
	if err != nil {
		return "", err
	}
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == "." {
		return "", fmt.Errorf("path %q escapes the repository root or is not a file", path)
	}
	return filepath.ToSlash(clean), nil
}

func cleanInputPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("feature file path is empty")
	}
	// Treat slash and backslash alike, including on Unix hosts.
	path = strings.ReplaceAll(path, "\\", "/")
	if strings.HasPrefix(path, "//") || hasWindowsVolume(path) {
		return "", fmt.Errorf("path %q is not a repository path", path)
	}
	return filepath.Clean(filepath.FromSlash(path)), nil
}

func hasWindowsVolume(path string) bool {
	return len(path) >= 2 && path[1] == ':' &&
		((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z'))
}

func relativeWithin(root, candidate string) (string, error) {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return "", fmt.Errorf("compare path with repository root: %w", err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes the repository root or is not a file", candidate)
	}
	return rel, nil
}

func (g *FeatureGraph) normalizeFiles(repoRoot string) (bool, error) {
	changed := false
	for id, node := range g.Features {
		if node == nil {
			return false, fmt.Errorf("feature %q is nil", id)
		}
		for i, file := range node.Files {
			normalized, err := NormalizeRepoPath(repoRoot, file)
			if err != nil {
				return false, fmt.Errorf("feature %q file %q: %w", id, file, err)
			}
			changed = changed || normalized != file
			node.Files[i] = normalized
		}
	}
	return changed, nil
}
