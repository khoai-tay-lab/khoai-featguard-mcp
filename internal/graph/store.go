package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Store persists a feature graph at .featguard/graph.json.
type Store struct {
	repoRoot string
	path     string
	lockPath string
	mu       sync.Mutex
}

// NewStore binds a store to an existing repository directory.
func NewStore(repoRoot string) (*Store, error) {
	if repoRoot == "" {
		return nil, fmt.Errorf("repository root is empty")
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root symlinks: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("stat repository root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("repository root %q is not a directory", root)
	}
	dir := filepath.Join(root, ".featguard")
	return &Store{
		repoRoot: root,
		path:     filepath.Join(dir, "graph.json"),
		lockPath: filepath.Join(dir, "graph.lock"),
	}, nil
}

// Initialize creates an empty version-one graph unless one already exists.
func (s *Store) Initialize(ctx context.Context) error {
	return s.withLock(ctx, func() error {
		_, err := s.loadLocked(ctx)
		return err
	})
}

// Load reads a validated graph, initializing it when absent.
func (s *Store) Load(ctx context.Context) (*FeatureGraph, error) {
	var graph *FeatureGraph
	err := s.withLock(ctx, func() error {
		var loadErr error
		graph, loadErr = s.loadLocked(ctx)
		return loadErr
	})
	return graph, err
}

// Update runs a read-modify-write transaction under both process and file locks.
// An error from change or validation leaves the previous graph intact.
func (s *Store) Update(ctx context.Context, change func(*FeatureGraph) error) error {
	if change == nil {
		return fmt.Errorf("graph change function is nil")
	}
	return s.withLock(ctx, func() error {
		graph, err := s.loadLocked(ctx)
		if err != nil {
			return err
		}
		if err := change(graph); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.validateGraph(graph); err != nil {
			return err
		}
		return s.writeAtomic(graph)
	})
}

func (s *Store) validateGraph(graph *FeatureGraph) error {
	if graph == nil {
		return fmt.Errorf("feature graph is nil")
	}
	if graph.Version != schemaVersion {
		return fmt.Errorf("unsupported feature graph version %d", graph.Version)
	}
	if graph.Features == nil {
		graph.Features = make(map[string]*FeatureNode)
	}
	if err := graph.ValidateReferences(); err != nil {
		return err
	}
	_, err := graph.normalizeFiles(s.repoRoot)
	return err
}

func (s *Store) loadLocked(ctx context.Context) (*FeatureGraph, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := s.loadUMLLocked(ctx); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		graph := &FeatureGraph{Version: schemaVersion, Features: make(map[string]*FeatureNode)}
		if err := s.writeAtomic(graph); err != nil {
			return nil, err
		}
		return graph, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read feature graph: %w", err)
	}
	var graph FeatureGraph
	if err := json.Unmarshal(data, &graph); err != nil {
		return nil, fmt.Errorf("decode feature graph: %w", err)
	}
	if graph.Version != schemaVersion {
		return nil, fmt.Errorf("unsupported feature graph version %d", graph.Version)
	}
	if graph.Features == nil {
		graph.Features = make(map[string]*FeatureNode)
	}
	if err := graph.ValidateReferences(); err != nil {
		return nil, err
	}
	changed, err := graph.normalizeFiles(s.repoRoot)
	if err != nil {
		return nil, err
	}
	if changed {
		if err := s.writeAtomic(&graph); err != nil {
			return nil, err
		}
	}
	return &graph, nil
}

func (s *Store) withLock(ctx context.Context, run func() error) (err error) {
	if s == nil {
		return fmt.Errorf("graph store is nil")
	}
	if ctx == nil {
		return fmt.Errorf("context is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lockFile, err := s.acquireFileLock(ctx)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, releaseFileLock(lockFile))
	}()
	return run()
}

func (s *Store) acquireFileLock(ctx context.Context) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return nil, fmt.Errorf("create feature graph directory: %w", err)
	}
	file, err := os.OpenFile(s.lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open feature graph lock: %w", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			file.Close()
			return nil, err
		}
		locked, err := tryLockFile(file)
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("acquire feature graph lock: %w", err)
		}
		if locked {
			return file, nil
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			file.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func releaseFileLock(file *os.File) error {
	unlockErr := unlockFile(file)
	closeErr := file.Close()
	if unlockErr != nil {
		unlockErr = fmt.Errorf("release feature graph lock: %w", unlockErr)
	}
	if closeErr != nil {
		closeErr = fmt.Errorf("close feature graph lock: %w", closeErr)
	}
	return errors.Join(unlockErr, closeErr)
}

func (s *Store) writeAtomic(graph *FeatureGraph) error {
	data, err := json.MarshalIndent(graph, "", "  ")
	if err != nil {
		return fmt.Errorf("encode feature graph: %w", err)
	}
	data = append(data, '\n')
	return writeBytesAtomic(s.path, data, ".graph-*.tmp")
}

func writeBytesAtomic(path string, data []byte, tempPattern string) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, tempPattern)
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write temporary file: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("sync temporary file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("replace file: %w", err)
	}
	parent, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open parent directory: %w", err)
	}
	syncErr := parent.Sync()
	closeErr := parent.Close()
	if syncErr != nil {
		return fmt.Errorf("sync parent directory: %w", syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close parent directory: %w", closeErr)
	}
	return nil
}
