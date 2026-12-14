package graph

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const placeholderMarker = "FEATGUARD_PLACEHOLDER"

// UMLDiagrams contains the three living diagrams stored beside graph.json.
type UMLDiagrams struct {
	UseCase  string `json:"use_case"`
	Activity string `json:"activity"`
	Class    string `json:"class"`
}

// UMLUpdate specifies only the diagrams that should be replaced.
type UMLUpdate struct {
	UseCase  *string
	Activity *string
	Class    *string
}

type umlFile struct {
	name    string
	starter string
}

var umlFiles = []umlFile{
	{
		name:    "01-use-case.puml",
		starter: "@startuml\n' FEATGUARD_PLACEHOLDER: Replace with the repository's real use cases.\ntitle Use Case Diagram (Starter)\nactor Developer\nusecase \"Describe repository behavior\" as DescribeBehavior\nDeveloper --> DescribeBehavior\n@enduml\n",
	},
	{
		name:    "02-activity.puml",
		starter: "@startuml\n' FEATGUARD_PLACEHOLDER: Replace with the repository's real workflow.\ntitle Activity Diagram (Starter)\nstart\n:Describe the repository workflow;\nstop\n@enduml\n",
	},
	{
		name:    "03-class.puml",
		starter: "@startuml\n' FEATGUARD_PLACEHOLDER: Replace with the repository's real structures.\ntitle Class Diagram (Starter)\nclass \"Describe repository structures\" as RepositoryStructure\n@enduml\n",
	},
}

// LoadUML returns the current diagram text, creating starter files when absent.
func (s *Store) LoadUML(ctx context.Context) (UMLDiagrams, error) {
	var diagrams UMLDiagrams
	err := s.withLock(ctx, func() error {
		var loadErr error
		diagrams, loadErr = s.loadUMLLocked(ctx)
		return loadErr
	})
	return diagrams, err
}

// UpdateUML validates and atomically replaces each supplied diagram under the
// graph store's process mutex and advisory file lock.
func (s *Store) UpdateUML(ctx context.Context, update UMLUpdate) (UMLDiagrams, error) {
	if update.UseCase == nil && update.Activity == nil && update.Class == nil {
		return UMLDiagrams{}, fmt.Errorf("provide at least one UML diagram to update")
	}
	for _, item := range []struct {
		name string
		text *string
	}{
		{"use_case_puml", update.UseCase},
		{"activity_puml", update.Activity},
		{"class_puml", update.Class},
	} {
		if item.text != nil {
			if err := ValidateUML(*item.text); err != nil {
				return UMLDiagrams{}, fmt.Errorf("%s: %w", item.name, err)
			}
		}
	}
	var diagrams UMLDiagrams
	err := s.withLock(ctx, func() error {
		var loadErr error
		diagrams, loadErr = s.loadUMLLocked(ctx)
		if loadErr != nil {
			return loadErr
		}
		for _, item := range []struct {
			name string
			text *string
			dest *string
		}{
			{umlFiles[0].name, update.UseCase, &diagrams.UseCase},
			{umlFiles[1].name, update.Activity, &diagrams.Activity},
			{umlFiles[2].name, update.Class, &diagrams.Class},
		} {
			if item.text == nil {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			path := filepath.Join(filepath.Dir(s.path), item.name)
			if err := writeBytesAtomic(path, []byte(*item.text), ".uml-*.tmp"); err != nil {
				return fmt.Errorf("write %s: %w", item.name, err)
			}
			*item.dest = *item.text
		}
		return nil
	})
	return diagrams, err
}

// ValidateUML requires one complete PlantUML document with no extra wrapper.
func ValidateUML(source string) error {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	first, last := 0, len(lines)-1
	for first <= last && strings.TrimSpace(lines[first]) == "" {
		first++
	}
	for last >= first && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	if first > last {
		return fmt.Errorf("diagram is empty; use @startuml and @enduml")
	}
	start := strings.TrimSpace(lines[first])
	if start != "@startuml" && !strings.HasPrefix(start, "@startuml ") {
		return fmt.Errorf("first nonempty line must be @startuml")
	}
	if strings.TrimSpace(lines[last]) != "@enduml" {
		return fmt.Errorf("last nonempty line must be @enduml")
	}
	for _, line := range lines[first+1 : last] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "@startuml" || strings.HasPrefix(trimmed, "@startuml ") || trimmed == "@enduml" {
			return fmt.Errorf("diagram must contain exactly one @startuml and one @enduml boundary")
		}
	}
	return nil
}

// IsUMLPlaceholder reports whether starter content still needs replacement.
func IsUMLPlaceholder(source string) bool {
	return strings.Contains(source, placeholderMarker)
}

func (s *Store) loadUMLLocked(ctx context.Context) (UMLDiagrams, error) {
	var diagrams UMLDiagrams
	destinations := []*string{&diagrams.UseCase, &diagrams.Activity, &diagrams.Class}
	for i, item := range umlFiles {
		if err := ctx.Err(); err != nil {
			return UMLDiagrams{}, err
		}
		path := filepath.Join(filepath.Dir(s.path), item.name)
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			data = []byte(item.starter)
			if err := writeBytesAtomic(path, data, ".uml-*.tmp"); err != nil {
				return UMLDiagrams{}, fmt.Errorf("initialize %s: %w", item.name, err)
			}
		} else if err != nil {
			return UMLDiagrams{}, fmt.Errorf("read %s: %w", item.name, err)
		}
		*destinations[i] = string(data)
	}
	return diagrams, nil
}
