package graph

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestNormalizeRepoPath(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "src", "feature.go")
	tests := []struct {
		name string
		path string
		want string
		bad  bool
	}{
		{"clean relative", "src/feature.go", "src/feature.go", false},
		{"dot segments", "src/../src/./feature.go", "src/feature.go", false},
		{"backslashes", `src\nested\..\feature.go`, "src/feature.go", false},
		{"absolute inside", inside, "src/feature.go", false},
		{"parent escape", "../outside.go", "", true},
		{"nested escape", "src/../../outside.go", "", true},
		{"absolute outside", filepath.Join(t.TempDir(), "outside.go"), "", true},
		{"root itself", ".", "", true},
		{"empty", "", "", true},
		{"windows volume", `C:\outside.go`, "", true},
		{"network path", `\\server\share\file.go`, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeRepoPath(root, tt.path)
			if (err != nil) != tt.bad || got != tt.want {
				t.Fatalf("NormalizeRepoPath(%q) = %q, %v; want %q, bad=%v", tt.path, got, err, tt.want, tt.bad)
			}
		})
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "redirect")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := NormalizeRepoPath(root, "redirect/new.go"); err == nil {
		t.Fatal("symlink to outside the repository was accepted")
	}
}

func TestValidateReferencesAllowsCycles(t *testing.T) {
	graph := &FeatureGraph{Version: 1, Features: map[string]*FeatureNode{
		"A": {ID: "A", DependsOn: []string{"B"}},
		"B": {ID: "B", DependsOn: []string{"A"}},
	}}
	if err := graph.ValidateReferences(); err != nil {
		t.Fatalf("mutual dependency rejected: %v", err)
	}
	graph.Features["B"].DependsOn = []string{"missing"}
	if err := graph.ValidateReferences(); err == nil {
		t.Fatal("missing dependency was accepted")
	}
	graph.Features["B"].DependsOn = nil
	graph.Features["B"].ID = "wrong"
	if err := graph.ValidateReferences(); err == nil {
		t.Fatal("mismatched feature ID was accepted")
	}
}

func TestStoreInitializesAndNormalizes(t *testing.T) {
	root := t.TempDir()
	store := mustStore(t, root)
	graph, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if graph.Version != 1 || graph.Features == nil || len(graph.Features) != 0 {
		t.Fatalf("unexpected initialized graph: %#v", graph)
	}
	dir := filepath.Join(root, ".featguard")
	if _, err := os.Stat(filepath.Join(dir, "graph.lock")); err != nil {
		t.Fatalf("missing lock file: %v", err)
	}
	if err := store.Update(context.Background(), func(g *FeatureGraph) error {
		g.Features["A"] = &FeatureNode{ID: "A", Files: []string{`src\nested\..\a.go`}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	graph, err = store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := graph.Features["A"].Files; !reflect.DeepEqual(got, []string{"src/a.go"}) {
		t.Fatalf("normalized paths = %v", got)
	}
	if err := store.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	graph, err = store.Load(context.Background())
	if err != nil || len(graph.Features) != 1 {
		t.Fatalf("Initialize reset existing graph: %#v, %v", graph, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "graph.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(data) {
		t.Fatalf("persisted graph is invalid JSON: %s", data)
	}
}

func TestStoreLoadCanonicalizesExistingGraph(t *testing.T) {
	root := t.TempDir()
	store := mustStore(t, root)
	if err := store.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".featguard", "graph.json")
	legacy := []byte(`{"version":1,"features":{"A":{"id":"A","files":["src/../src/a.go"]}}}`)
	if err := os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	graph, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := graph.Features["A"].Files[0]; got != "src/a.go" {
		t.Fatalf("loaded path = %q", got)
	}
	persisted, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(persisted, legacy) {
		t.Fatal("Load did not persist canonical paths")
	}
	var decoded FeatureGraph
	if err := json.Unmarshal(persisted, &decoded); err != nil {
		t.Fatal(err)
	}
	if got := decoded.Features["A"].Files[0]; got != "src/a.go" {
		t.Fatalf("persisted path = %q", got)
	}
}

func TestStoreAtomicUpdateAndRollback(t *testing.T) {
	root := t.TempDir()
	store := mustStore(t, root)
	ctx := context.Background()
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	graphPath := filepath.Join(root, ".featguard", "graph.json")
	before, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(ctx, func(g *FeatureGraph) error {
		g.Features["A"] = &FeatureNode{ID: "A"}
		return errors.New("abort")
	}); err == nil {
		t.Fatal("callback failure was ignored")
	}
	assertGraphBytes(t, graphPath, before)
	if err := store.Update(ctx, func(g *FeatureGraph) error {
		g.Features["A"] = &FeatureNode{ID: "A", DependsOn: []string{"missing"}}
		return nil
	}); err == nil {
		t.Fatal("invalid dependency was persisted")
	}
	assertGraphBytes(t, graphPath, before)
	if err := store.Update(ctx, func(g *FeatureGraph) error {
		g.Features["A"] = &FeatureNode{ID: "A", Files: []string{"../outside.go"}}
		return nil
	}); err == nil {
		t.Fatal("escaping path was persisted")
	}
	assertGraphBytes(t, graphPath, before)
	if err := store.Update(ctx, func(g *FeatureGraph) error {
		g.Features["A"] = &FeatureNode{ID: "A", Files: []string{"src/a.go"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(before, after) || !json.Valid(after) {
		t.Fatal("successful update did not atomically replace valid JSON")
	}
	leftovers, err := filepath.Glob(filepath.Join(root, ".featguard", ".graph-*.tmp"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("temporary files remain: %v, %v", leftovers, err)
	}
}

func TestStoreConcurrentUpdatesAndLockCancellation(t *testing.T) {
	root := t.TempDir()
	first := mustStore(t, root)
	second := mustStore(t, root)
	ctx := context.Background()
	if err := first.Update(ctx, func(g *FeatureGraph) error {
		g.Features["count"] = &FeatureNode{ID: "count", Description: "0"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var errs [2]error
	for i, store := range []*Store{first, second} {
		wg.Add(1)
		go func(index int, store *Store) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := store.Update(ctx, func(g *FeatureGraph) error {
					value, err := strconv.Atoi(g.Features["count"].Description)
					if err != nil {
						return err
					}
					g.Features["count"].Description = strconv.Itoa(value + 1)
					return nil
				}); err != nil {
					errs[index] = err
					return
				}
			}
		}(i, store)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	graph, err := first.Load(ctx)
	if err != nil || graph.Features["count"].Description != "40" {
		t.Fatalf("lost concurrent updates: %#v, %v", graph, err)
	}
	lock, err := os.OpenFile(filepath.Join(root, ".featguard", "graph.lock"), os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	timed, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	if _, err := second.Load(timed); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked lock returned %v, want deadline exceeded", err)
	}
}

func TestQueryEngineCycleSafeTraversals(t *testing.T) {
	graph := &FeatureGraph{Version: 1, Features: map[string]*FeatureNode{
		"A": {ID: "A", Files: []string{"src/a.go"}, DependsOn: []string{"C", "B"}},
		"B": {ID: "B", DependsOn: []string{"D", "A"}},
		"C": {ID: "C", Files: []string{"src/c.go"}, DependsOn: []string{"D"}},
		"D": {ID: "D", DependsOn: []string{"E"}},
		"E": {ID: "E", DependsOn: []string{"B"}},
	}}
	if err := graph.ValidateReferences(); err != nil {
		t.Fatal(err)
	}
	query := NewQueryEngine(graph)
	assertIDs(t, query.ImpactedByPaths([]string{"src/./c.go", "src/a.go", "../outside.go"}), []string{"A", "C"})
	one, err := query.Dependencies("A", 1)
	if err != nil {
		t.Fatal(err)
	}
	assertIDs(t, one, []string{"B", "C"})
	two, err := query.Dependencies("A", 2)
	if err != nil {
		t.Fatal(err)
	}
	assertIDs(t, two, []string{"B", "C", "D"})
	closure, err := query.DependencyClosure("A")
	if err != nil {
		t.Fatal(err)
	}
	assertIDs(t, closure, []string{"B", "D", "E", "C"})
	dependents, err := query.Dependents("D", 2)
	if err != nil {
		t.Fatal(err)
	}
	assertIDs(t, dependents, []string{"B", "C", "A", "E"})
	zero, err := query.Dependencies("A", 0)
	if err != nil || len(zero) != 0 {
		t.Fatalf("zero-hop traversal = %v, %v", zero, err)
	}
	if _, err := query.Dependencies("A", -1); err == nil {
		t.Fatal("negative hop count was accepted")
	}
	if _, err := query.DependencyClosure("missing"); err == nil {
		t.Fatal("unknown start feature was accepted")
	}
}

func mustStore(t *testing.T, root string) *Store {
	t.Helper()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func assertGraphBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("failed update changed the persisted graph")
	}
}

func assertIDs(t *testing.T, nodes []*FeatureNode, want []string) {
	t.Helper()
	got := make([]string, len(nodes))
	for i, node := range nodes {
		got[i] = node.ID
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("feature IDs = %v, want %v", got, want)
	}
}
