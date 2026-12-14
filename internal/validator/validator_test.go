package validator

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/graph"
)

func TestPathChecker(t *testing.T) {
	root := newGitRepo(t)
	writeFile(t, root, "src/feature.go", "package feature\n")
	checker, err := NewPathChecker(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.ValidateFeatureFiles([]string{"src/./feature.go", `src\feature.go`, filepath.Join(root, "src", "feature.go")}); err != nil {
		t.Fatalf("valid feature files rejected: %v", err)
	}
	for _, path := range []string{"src/missing.go", "../outside.go", "src/../../outside.go", t.TempDir(), "src"} {
		if err := checker.ValidateFeatureFiles([]string{path}); err == nil {
			t.Errorf("invalid feature file %q was accepted", path)
		}
	}
	outside := t.TempDir()
	writeFile(t, outside, "escaped.go", "outside")
	if err := os.Symlink(outside, filepath.Join(root, "redirect")); err == nil {
		if err := checker.ValidateFeatureFiles([]string{"redirect/escaped.go"}); err == nil {
			t.Fatal("file reached through an escaping symlink was accepted")
		}
	}
}

func TestGitValidatorChangedPaths(t *testing.T) {
	root := newGitRepo(t)
	for _, name := range []string{"staged.go", "unstaged.go", "old name.go", "deleted.go", ".featguard/graph.json", ".featguard/use-case.puml", ".featguard/class.puml", ".featguard/01-use-case.puml", ".featguard/activities/query-rag.puml"} {
		writeFile(t, root, name, "initial\n")
	}
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-qm", "baseline")
	writeFile(t, root, "staged.go", "staged change\n")
	runGit(t, root, "add", "staged.go")
	writeFile(t, root, "unstaged.go", "unstaged change\n")
	runGit(t, root, "mv", "old name.go", "new name.go")
	if err := os.Remove(filepath.Join(root, "deleted.go")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, "untracked\nfile.go", "new\n")
	writeFile(t, root, ".featguard/graph.json", "metadata changed\n")
	writeFile(t, root, ".featguard/graph.lock", "lock\n")
	writeFile(t, root, ".featguard/use-case.puml", "@startuml\n@enduml\n")
	writeFile(t, root, ".featguard/class.puml", "@startuml\n@enduml\n")
	writeFile(t, root, ".featguard/01-use-case.puml", "@startuml\n@enduml\n")
	writeFile(t, root, ".featguard/02-activity.puml", "@startuml\n@enduml\n")
	writeFile(t, root, ".featguard/03-class.puml", "@startuml\n@enduml\n")
	writeFile(t, root, ".featguard/activities/query-rag.puml", "@startuml\nstart\nstop\n@enduml\n")
	writeFile(t, root, ".featguard/activities/generate-response.puml", "@startuml\nstart\nstop\n@enduml\n")
	validator, err := NewGitValidator(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := validator.ChangedPaths(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"deleted.go", "new name.go", "old name.go", "staged.go", "unstaged.go", "untracked\nfile.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ChangedPaths = %#v, want %#v", got, want)
	}
}

func TestCheckUpdatedFeaturesModifiedAndUntracked(t *testing.T) {
	root := newGitRepo(t)
	writeFile(t, root, "tracked.go", "original\n")
	writeFile(t, root, "other.go", "original\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-qm", "baseline")
	writeFile(t, root, "tracked.go", "staged\n")
	runGit(t, root, "add", "tracked.go")
	writeFile(t, root, "other.go", "unstaged\n")
	writeFile(t, root, "new.go", "untracked\n")
	baseline := featureGraph(map[string][]string{"A": {"tracked.go"}, "B": {"other.go"}})
	current := featureGraph(map[string][]string{"A": {"tracked.go", "new.go"}, "B": {"other.go"}})
	validator := mustGitValidator(t, root)
	if err := validator.CheckUpdatedFeatures(context.Background(), baseline, current, []string{"A", "B"}); err != nil {
		t.Fatalf("reconciled changes rejected: %v", err)
	}
	if err := validator.CheckUpdatedFeatures(context.Background(), baseline, current, []string{"A"}); err == nil || !strings.Contains(err.Error(), "other.go") {
		t.Fatalf("missing update for other.go returned %v", err)
	}
	current.Features["A"].Files = []string{"tracked.go"}
	if err := validator.CheckUpdatedFeatures(context.Background(), baseline, current, []string{"A", "B"}); err == nil || !strings.Contains(err.Error(), "new.go") || !strings.Contains(err.Error(), "upsert_feature") {
		t.Fatalf("unregistered file returned %v", err)
	}
}

func TestCheckUpdatedFeaturesRenameAndDeletion(t *testing.T) {
	root := newGitRepo(t)
	writeFile(t, root, "old.go", "rename this file\n")
	writeFile(t, root, "deleted.go", "delete this file\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-qm", "baseline")
	runGit(t, root, "mv", "old.go", "new.go")
	if err := os.Remove(filepath.Join(root, "deleted.go")); err != nil {
		t.Fatal(err)
	}
	baseline := featureGraph(map[string][]string{"A": {"old.go"}, "B": {"deleted.go"}})
	current := featureGraph(map[string][]string{"A": {"new.go"}, "B": {}})
	validator := mustGitValidator(t, root)
	if err := validator.CheckUpdatedFeatures(context.Background(), baseline, current, []string{"A", "B"}); err != nil {
		t.Fatalf("reconciled rename and deletion rejected: %v", err)
	}
	if err := validator.CheckUpdatedFeatures(context.Background(), baseline, current, []string{"A"}); err == nil || !strings.Contains(err.Error(), "former owner \"B\"") {
		t.Fatalf("unchanged former owner returned %v", err)
	}
	stale := featureGraph(map[string][]string{"A": {"old.go", "new.go"}, "B": {"deleted.go"}})
	if err := validator.CheckUpdatedFeatures(context.Background(), baseline, stale, []string{"A", "B"}); err == nil || !strings.Contains(err.Error(), "stale path") {
		t.Fatalf("stale deleted/renamed paths returned %v", err)
	}
	current.Features["A"].Files = nil
	if err := validator.CheckUpdatedFeatures(context.Background(), baseline, current, []string{"A", "B"}); err == nil || !strings.Contains(err.Error(), "new.go") {
		t.Fatalf("unregistered rename target returned %v", err)
	}
}

func TestCheckUpdatedFeaturesUnstagedRename(t *testing.T) {
	root := newGitRepo(t)
	writeFile(t, root, "before.go", "content\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-qm", "baseline")
	if err := os.Rename(filepath.Join(root, "before.go"), filepath.Join(root, "after.go")); err != nil {
		t.Fatal(err)
	}
	baseline := featureGraph(map[string][]string{"A": {"before.go"}})
	current := featureGraph(map[string][]string{"A": {"after.go"}})
	if err := mustGitValidator(t, root).CheckUpdatedFeatures(context.Background(), baseline, current, []string{"A"}); err != nil {
		t.Fatalf("unstaged rename rejected: %v", err)
	}
}

func newGitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	runGit(t, root, "init", "-q")
	runGit(t, root, "config", "user.name", "Validator Test")
	runGit(t, root, "config", "user.email", "validator@example.test")
	return root
}

func runGit(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func writeFile(t *testing.T, root, path, content string) {
	t.Helper()
	fullPath := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func featureGraph(files map[string][]string) *graph.FeatureGraph {
	g := &graph.FeatureGraph{Version: 1, Features: make(map[string]*graph.FeatureNode, len(files))}
	for id, paths := range files {
		g.Features[id] = &graph.FeatureNode{ID: id, Files: paths}
	}
	return g
}

func mustGitValidator(t *testing.T, root string) *GitValidator {
	t.Helper()
	validator, err := NewGitValidator(root)
	if err != nil {
		t.Fatal(err)
	}
	return validator
}
