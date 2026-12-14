package graph

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestUMLInitializesAndMigratesLegacyActivity(t *testing.T) {
	root := t.TempDir()
	store := mustStore(t, root)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	diagrams, err := store.LoadUML(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ name, text string }{
		{useCaseFile, diagrams.UseCase}, {classFile, diagrams.Class},
	} {
		if err := ValidateUML(item.text); err != nil || !IsUMLPlaceholder(item.text) {
			t.Errorf("starter %s invalid or unmarked: %v", item.name, err)
		}
		data, err := os.ReadFile(filepath.Join(root, ".featguard", item.name))
		if err != nil || string(data) != item.text {
			t.Errorf("starter %s differs from disk: %v", item.name, err)
		}
	}
	if len(diagrams.Activities) != 0 {
		t.Fatalf("new repository should have no per-use-case activities: %v", diagrams.Activities)
	}
	if info, err := os.Stat(filepath.Join(root, ".featguard", "activities")); err != nil || !info.IsDir() {
		t.Fatalf("activities directory missing: %v", err)
	}

	legacy := "@startuml\nstart\n:Existing workflow;\nstop\n@enduml\n"
	legacyPath := filepath.Join(root, ".featguard", legacyActivityFile)
	if err := os.WriteFile(legacyPath, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	diagrams, err = store.LoadUML(context.Background())
	if err != nil || diagrams.Activities["legacy-workflow"] != legacy {
		t.Fatalf("legacy activity was not migrated: %#v, %v", diagrams, err)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy path was not removed: %v", err)
	}
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte("@startuml\n' FEATGUARD_PLACEHOLDER\n@enduml\n"), 0600); err != nil {
		t.Fatal(err)
	}
	diagrams, err = store.LoadUML(context.Background())
	if err != nil || len(diagrams.Activities) != 1 {
		t.Fatalf("legacy placeholder created an activity: %#v, %v", diagrams.Activities, err)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy placeholder path was not removed: %v", err)
	}
}

func TestUMLMigratesLegacySystemDiagramsWithoutOverwritingCurrentFiles(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, ".featguard")
	if err := os.Mkdir(base, 0755); err != nil {
		t.Fatal(err)
	}
	legacyUseCase := "@startuml\nactor Developer\nusecase \"Existing behavior\"\n@enduml\n"
	legacyClass := "@startuml\nclass ExistingService\n@enduml\n"
	for _, item := range []struct{ name, source string }{
		{legacyUseCaseFile, legacyUseCase}, {legacyClassFile, legacyClass},
	} {
		if err := os.WriteFile(filepath.Join(base, item.name), []byte(item.source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store := mustStore(t, root)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	diagrams, err := store.LoadUML(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if diagrams.UseCase != legacyUseCase || diagrams.Class != legacyClass {
		t.Fatalf("migration changed diagram content: %#v", diagrams)
	}
	for _, item := range []struct{ current, legacy, source string }{
		{useCaseFile, legacyUseCaseFile, legacyUseCase},
		{classFile, legacyClassFile, legacyClass},
	} {
		data, err := os.ReadFile(filepath.Join(base, item.current))
		if err != nil || string(data) != item.source {
			t.Errorf("migrated %s content = %q, %v", item.current, data, err)
		}
		if _, err := os.Stat(filepath.Join(base, item.legacy)); !os.IsNotExist(err) {
			t.Errorf("legacy %s still exists: %v", item.legacy, err)
		}
	}

	// If both filenames exist, retain both and use the current one.
	if err := os.WriteFile(filepath.Join(base, legacyUseCaseFile), []byte(legacyUseCase), 0600); err != nil {
		t.Fatal(err)
	}
	currentUseCase := "@startuml\nactor Maintainer\n@enduml\n"
	if err := os.WriteFile(filepath.Join(base, useCaseFile), []byte(currentUseCase), 0600); err != nil {
		t.Fatal(err)
	}
	diagrams, err = store.LoadUML(context.Background())
	if err != nil || diagrams.UseCase != currentUseCase {
		t.Fatalf("current diagram was overwritten by legacy content: %#v, %v", diagrams, err)
	}
	legacyData, err := os.ReadFile(filepath.Join(base, legacyUseCaseFile))
	if err != nil || string(legacyData) != legacyUseCase {
		t.Fatalf("legacy diagram was removed or modified: %q, %v", legacyData, err)
	}
}

func TestUMLUpdateValidationAtomicFilesAndDeletion(t *testing.T) {
	root := t.TempDir()
	store := mustStore(t, root)
	before, err := store.LoadUML(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	valid := "@startuml\nstart\n:Complete request;\nstop\n@enduml\n"
	invalid := "@startuml\nmissing end\n"
	if _, err := store.UpdateUML(context.Background(), UMLUpdate{UseCase: &valid, Activities: map[string]string{"Query RAG": invalid}}); err == nil {
		t.Fatal("invalid diagram was accepted")
	}
	after, err := store.LoadUML(context.Background())
	if err != nil || after.UseCase != before.UseCase || len(after.Activities) != 0 {
		t.Fatalf("failed update changed diagrams: %#v, %v", after, err)
	}
	for _, update := range []UMLUpdate{
		{}, {Activities: map[string]string{"../escape": valid}},
		{Activities: map[string]string{"Query RAG": valid, "query-rag": valid}},
		{Activities: map[string]string{"query-rag": valid}, DeleteActivities: []string{"query-rag"}},
		{DeleteActivities: []string{"missing"}},
	} {
		if _, err := store.UpdateUML(context.Background(), update); err == nil {
			t.Errorf("invalid update accepted: %#v", update)
		}
	}
	after, err = store.UpdateUML(context.Background(), UMLUpdate{Activities: map[string]string{"Query RAG": valid}})
	if err != nil {
		t.Fatal(err)
	}
	if after.Activities["query-rag"] != valid || after.UseCase != before.UseCase || after.Class != before.Class {
		t.Fatalf("partial update changed unrelated diagrams: %#v", after)
	}
	activityPath := filepath.Join(root, ".featguard", "activities", "query-rag.puml")
	data, err := os.ReadFile(activityPath)
	if err != nil || string(data) != valid {
		t.Fatalf("activity file does not match update: %q, %v", data, err)
	}
	after, err = store.UpdateUML(context.Background(), UMLUpdate{DeleteActivities: []string{"Query RAG"}})
	if err != nil || len(after.Activities) != 0 {
		t.Fatalf("activity deletion failed: %#v, %v", after, err)
	}
	if _, err := os.Stat(activityPath); !os.IsNotExist(err) {
		t.Fatalf("deleted activity still exists: %v", err)
	}
	leftovers, err := filepath.Glob(filepath.Join(root, ".featguard", "activities", ".uml-*.tmp"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("temporary UML files remain: %v, %v", leftovers, err)
	}
}

func TestUMLConcurrentStoresShareLock(t *testing.T) {
	root := t.TempDir()
	first, second := mustStore(t, root), mustStore(t, root)
	one := "@startuml\nstart\n:Generate response;\nstop\n@enduml\n"
	two := "@startuml\nstart\n:Query RAG;\nstop\n@enduml\n"
	var wg sync.WaitGroup
	var firstErr, secondErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, firstErr = first.UpdateUML(context.Background(), UMLUpdate{Activities: map[string]string{"generate-response": one}})
	}()
	go func() {
		defer wg.Done()
		_, secondErr = second.UpdateUML(context.Background(), UMLUpdate{Activities: map[string]string{"query-rag": two}})
	}()
	wg.Wait()
	if firstErr != nil || secondErr != nil {
		t.Fatalf("concurrent updates failed: %v, %v", firstErr, secondErr)
	}
	final, err := first.LoadUML(context.Background())
	if err != nil || final.Activities["generate-response"] != one || final.Activities["query-rag"] != two {
		t.Fatalf("concurrent updates were lost: %#v, %v", final, err)
	}
}

func TestActivitySlugAndUMLBoundaries(t *testing.T) {
	for _, item := range []struct{ raw, want string }{
		{"Query RAG", "query-rag"}, {"generate_response", "generate-response"},
		{" generate--response ", "generate-response"}, {"Query RAG 2", "query-rag-2"},
	} {
		got, err := NormalizeActivitySlug(item.raw)
		if err != nil || got != item.want {
			t.Errorf("NormalizeActivitySlug(%q) = %q, %v", item.raw, got, err)
		}
	}
	for _, raw := range []string{"", "../escape", "nested/path", `nested\path`, "foo.puml", "résumé"} {
		if _, err := NormalizeActivitySlug(raw); err == nil {
			t.Errorf("unsafe slug %q accepted", raw)
		}
	}
	for _, source := range []string{"", "class A", "@startuml\nclass A", "class A\n@enduml", "@startuml\n@startuml\n@enduml"} {
		if err := ValidateUML(source); err == nil {
			t.Errorf("invalid PlantUML accepted: %q", source)
		}
	}
	for _, source := range []string{"@startuml\nclass A\n@enduml\n", "\n  @startuml Example  \r\nclass A\r\n  @enduml  \r\n"} {
		if err := ValidateUML(source); err != nil {
			t.Errorf("valid PlantUML rejected: %q: %v", source, err)
		}
	}
	if !strings.Contains(useCaseStarter, placeholderMarker) || !strings.Contains(classStarter, placeholderMarker) {
		t.Fatal("starter marker is missing")
	}
}
