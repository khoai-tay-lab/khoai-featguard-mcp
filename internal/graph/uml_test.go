package graph

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestUMLInitializesOnGraphLoadAndPreservesEdits(t *testing.T) {
	root := t.TempDir()
	store := mustStore(t, root)
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	diagrams, err := store.LoadUML(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		name string
		text string
	}{
		{"01-use-case.puml", diagrams.UseCase},
		{"02-activity.puml", diagrams.Activity},
		{"03-class.puml", diagrams.Class},
	} {
		if err := ValidateUML(item.text); err != nil || !IsUMLPlaceholder(item.text) {
			t.Errorf("starter %s is invalid or not marked: %v", item.name, err)
		}
		data, err := os.ReadFile(filepath.Join(root, ".featguard", item.name))
		if err != nil || string(data) != item.text {
			t.Errorf("starter %s differs from disk: %v", item.name, err)
		}
	}

	custom := "@startuml\nactor Developer\nDeveloper --> (Ship feature)\n@enduml\n"
	if err := os.WriteFile(filepath.Join(root, ".featguard", "01-use-case.puml"), []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	diagrams, err = store.LoadUML(context.Background())
	if err != nil || diagrams.UseCase != custom {
		t.Fatalf("existing diagram was overwritten: %q, %v", diagrams.UseCase, err)
	}
}

func TestUMLUpdateValidationAndAtomicFiles(t *testing.T) {
	root := t.TempDir()
	store := mustStore(t, root)
	before, err := store.LoadUML(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	valid := "@startuml\nstart\n:Complete request;\nstop\n@enduml\n"
	invalid := "@startuml\nmissing end\n"
	if _, err := store.UpdateUML(context.Background(), UMLUpdate{UseCase: &valid, Class: &invalid}); err == nil {
		t.Fatal("invalid diagram was accepted")
	}
	after, err := store.LoadUML(context.Background())
	if err != nil || after != before {
		t.Fatalf("failed update changed diagrams: %#v, %v", after, err)
	}
	if _, err := store.UpdateUML(context.Background(), UMLUpdate{}); err == nil {
		t.Fatal("empty update was accepted")
	}
	after, err = store.UpdateUML(context.Background(), UMLUpdate{Activity: &valid})
	if err != nil {
		t.Fatal(err)
	}
	if after.Activity != valid || after.UseCase != before.UseCase || after.Class != before.Class {
		t.Fatalf("partial update did not preserve other diagrams: %#v", after)
	}
	data, err := os.ReadFile(filepath.Join(root, ".featguard", "02-activity.puml"))
	if err != nil || string(data) != valid {
		t.Fatalf("activity file does not match update: %q, %v", data, err)
	}
	leftovers, err := filepath.Glob(filepath.Join(root, ".featguard", ".uml-*.tmp"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("temporary UML files remain: %v, %v", leftovers, err)
	}
}

func TestUMLConcurrentStoresShareLock(t *testing.T) {
	root := t.TempDir()
	first, second := mustStore(t, root), mustStore(t, root)
	useCase := "@startuml\nactor Developer\n@enduml\n"
	activity := "@startuml\nstart\nstop\n@enduml\n"
	var wg sync.WaitGroup
	var firstErr, secondErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, firstErr = first.UpdateUML(context.Background(), UMLUpdate{UseCase: &useCase})
	}()
	go func() {
		defer wg.Done()
		_, secondErr = second.UpdateUML(context.Background(), UMLUpdate{Activity: &activity})
	}()
	wg.Wait()
	if firstErr != nil || secondErr != nil {
		t.Fatalf("concurrent updates failed: %v, %v", firstErr, secondErr)
	}
	final, err := first.LoadUML(context.Background())
	if err != nil || final.UseCase != useCase || final.Activity != activity {
		t.Fatalf("concurrent updates were lost: %#v, %v", final, err)
	}
}

func TestValidateUMLBoundaries(t *testing.T) {
	for _, source := range []string{
		"", "class A", "@startuml\nclass A", "class A\n@enduml",
		"@startuml\n@enduml\nclass A", "@startuml\n@startuml\n@enduml", "@startuml\n@enduml\n@enduml",
	} {
		if err := ValidateUML(source); err == nil {
			t.Errorf("invalid PlantUML accepted: %q", source)
		}
	}
	for _, source := range []string{
		"@startuml\nclass A\n@enduml\n",
		"\n  @startuml Example  \r\nclass A\r\n  @enduml  \r\n",
	} {
		if err := ValidateUML(source); err != nil {
			t.Errorf("valid PlantUML rejected: %q: %v", source, err)
		}
	}
	if !strings.Contains(umlFiles[0].starter, placeholderMarker) {
		t.Fatal("starter marker is missing")
	}
}
