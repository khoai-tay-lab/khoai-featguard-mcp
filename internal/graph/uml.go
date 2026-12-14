package graph

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const placeholderMarker = "FEATGUARD_PLACEHOLDER"

const (
	useCaseFile        = "use-case.puml"
	classFile          = "class.puml"
	legacyUseCaseFile  = "01-use-case.puml"
	legacyClassFile    = "03-class.puml"
	legacyActivityFile = "02-activity.puml"
	activitiesDirName  = "activities"
)

const useCaseStarter = "@startuml\n' FEATGUARD_PLACEHOLDER: Replace with the repository's real use cases.\ntitle Use Case Diagram (Starter)\nactor Developer\nusecase \"Describe repository behavior\" as DescribeBehavior\nDeveloper --> DescribeBehavior\n@enduml\n"
const classStarter = "@startuml\n' FEATGUARD_PLACEHOLDER: Replace with the repository's real structures.\ntitle Class Diagram (Starter)\nclass \"Describe repository structures\" as RepositoryStructure\n@enduml\n"

// UMLDiagrams contains system-wide diagrams and per-use-case activities.
type UMLDiagrams struct {
	UseCase    string            `json:"use_case"`
	Class      string            `json:"class"`
	Activities map[string]string `json:"activities"`
}

// UMLUpdate specifies the diagrams to replace and activity slugs to delete.
type UMLUpdate struct {
	UseCase          *string
	Class            *string
	Activities       map[string]string
	DeleteActivities []string
}

// NormalizeActivitySlug turns a use-case name into a safe kebab-case slug.
// Path separators, dots, and non-ASCII characters are rejected.
func NormalizeActivitySlug(value string) (string, error) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "", fmt.Errorf("activity slug is empty")
	}
	var slug strings.Builder
	lastDash := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			slug.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == ' ':
			if slug.Len() > 0 && !lastDash {
				slug.WriteByte('-')
				lastDash = true
			}
		default:
			return "", fmt.Errorf("activity slug %q contains an unsafe character; use letters, digits, spaces, underscores, or hyphens", value)
		}
	}
	result := strings.TrimSuffix(slug.String(), "-")
	if result == "" || len(result) > 80 {
		return "", fmt.Errorf("activity slug must contain 1-80 letters, digits, or hyphens")
	}
	return result, nil
}

// LoadUML returns every living diagram, initializing the system-wide files.
func (s *Store) LoadUML(ctx context.Context) (UMLDiagrams, error) {
	var diagrams UMLDiagrams
	err := s.withLock(ctx, func() error {
		var loadErr error
		diagrams, loadErr = s.loadUMLLocked(ctx)
		return loadErr
	})
	return diagrams, err
}

// UpdateUML validates all requested changes, then applies them under the
// store's process mutex and advisory lock. Each replacement is atomic.
func (s *Store) UpdateUML(ctx context.Context, update UMLUpdate) (UMLDiagrams, error) {
	if update.UseCase == nil && update.Class == nil && len(update.Activities) == 0 && len(update.DeleteActivities) == 0 {
		return UMLDiagrams{}, fmt.Errorf("provide a Use Case or Class diagram, activities, or delete_activities")
	}
	for _, item := range []struct {
		name string
		text *string
	}{{"use_case_puml", update.UseCase}, {"class_puml", update.Class}} {
		if item.text != nil {
			if err := ValidateUML(*item.text); err != nil {
				return UMLDiagrams{}, fmt.Errorf("%s: %w", item.name, err)
			}
		}
	}
	activities := make(map[string]string, len(update.Activities))
	for name, source := range update.Activities {
		slug, err := NormalizeActivitySlug(name)
		if err != nil {
			return UMLDiagrams{}, err
		}
		if _, exists := activities[slug]; exists {
			return UMLDiagrams{}, fmt.Errorf("multiple activity names normalize to %q", slug)
		}
		if err := ValidateUML(source); err != nil {
			return UMLDiagrams{}, fmt.Errorf("activity %q: %w", slug, err)
		}
		activities[slug] = source
	}
	deletions := make(map[string]struct{}, len(update.DeleteActivities))
	for _, name := range update.DeleteActivities {
		slug, err := NormalizeActivitySlug(name)
		if err != nil {
			return UMLDiagrams{}, err
		}
		if _, exists := activities[slug]; exists {
			return UMLDiagrams{}, fmt.Errorf("activity %q cannot be updated and deleted in one call", slug)
		}
		deletions[slug] = struct{}{}
	}
	var diagrams UMLDiagrams
	err := s.withLock(ctx, func() error {
		var loadErr error
		diagrams, loadErr = s.loadUMLLocked(ctx)
		if loadErr != nil {
			return loadErr
		}
		for slug := range deletions {
			if _, exists := diagrams.Activities[slug]; !exists {
				return fmt.Errorf("activity %q does not exist; remove it from delete_activities", slug)
			}
		}
		base := filepath.Dir(s.path)
		for _, item := range []struct {
			name string
			text *string
			dest *string
		}{{useCaseFile, update.UseCase, &diagrams.UseCase}, {classFile, update.Class, &diagrams.Class}} {
			if item.text == nil {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := writeBytesAtomic(filepath.Join(base, item.name), []byte(*item.text), ".uml-*.tmp"); err != nil {
				return fmt.Errorf("write %s: %w", item.name, err)
			}
			*item.dest = *item.text
		}
		activityDir := filepath.Join(base, activitiesDirName)
		for _, slug := range sortedMapKeys(activities) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := writeBytesAtomic(filepath.Join(activityDir, slug+".puml"), []byte(activities[slug]), ".uml-*.tmp"); err != nil {
				return fmt.Errorf("write activity %q: %w", slug, err)
			}
			diagrams.Activities[slug] = activities[slug]
		}
		for _, slug := range sortedMapKeys(deletions) {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := os.Remove(filepath.Join(activityDir, slug+".puml")); err != nil {
				return fmt.Errorf("delete activity %q: %w", slug, err)
			}
			if err := syncUMLDirectory(activityDir); err != nil {
				return err
			}
			delete(diagrams.Activities, slug)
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
func IsUMLPlaceholder(source string) bool { return strings.Contains(source, placeholderMarker) }

func (s *Store) loadUMLLocked(ctx context.Context) (UMLDiagrams, error) {
	base := filepath.Dir(s.path)
	var diagrams UMLDiagrams
	var err error
	if diagrams.UseCase, err = loadSystemUML(base, useCaseFile, legacyUseCaseFile, useCaseStarter); err != nil {
		return UMLDiagrams{}, err
	}
	if diagrams.Class, err = loadSystemUML(base, classFile, legacyClassFile, classStarter); err != nil {
		return UMLDiagrams{}, err
	}
	activityDir := filepath.Join(base, activitiesDirName)
	if err := ensureActivityDirectory(activityDir); err != nil {
		return UMLDiagrams{}, err
	}
	if err := migrateLegacyActivity(filepath.Join(base, legacyActivityFile), activityDir); err != nil {
		return UMLDiagrams{}, err
	}
	entries, err := os.ReadDir(activityDir)
	if err != nil {
		return UMLDiagrams{}, fmt.Errorf("list activity diagrams: %w", err)
	}
	diagrams.Activities = make(map[string]string)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return UMLDiagrams{}, err
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".puml") {
			continue
		}
		slug := strings.TrimSuffix(name, ".puml")
		normalized, err := NormalizeActivitySlug(slug)
		if err != nil || normalized != slug {
			return UMLDiagrams{}, fmt.Errorf("activity filename %q must use safe kebab-case", name)
		}
		if !entry.Type().IsRegular() {
			return UMLDiagrams{}, fmt.Errorf("activity %q must be a regular file", name)
		}
		data, err := os.ReadFile(filepath.Join(activityDir, name))
		if err != nil {
			return UMLDiagrams{}, fmt.Errorf("read activity %q: %w", slug, err)
		}
		diagrams.Activities[slug] = string(data)
	}
	return diagrams, nil
}

func loadStarterUML(path, starter string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = []byte(starter)
		if err := writeBytesAtomic(path, data, ".uml-*.tmp"); err != nil {
			return "", fmt.Errorf("initialize %s: %w", filepath.Base(path), err)
		}
	} else if err != nil {
		return "", fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	return string(data), nil
}

// loadSystemUML migrates a legacy system diagram before creating a starter.
// It runs under the Store's process mutex and advisory file lock.
func loadSystemUML(base, name, legacyName, starter string) (string, error) {
	currentPath := filepath.Join(base, name)
	if data, err := os.ReadFile(currentPath); err == nil {
		return string(data), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read %s: %w", name, err)
	}

	legacyPath := filepath.Join(base, legacyName)
	info, err := os.Lstat(legacyPath)
	if err == nil {
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("legacy %s must be a regular file", legacyName)
		}
		if err := os.Rename(legacyPath, currentPath); err != nil {
			return "", fmt.Errorf("migrate %s to %s: %w", legacyName, name, err)
		}
		if err := syncUMLDirectory(base); err != nil {
			return "", fmt.Errorf("sync migrated %s: %w", name, err)
		}
		data, err := os.ReadFile(currentPath)
		if err != nil {
			return "", fmt.Errorf("read migrated %s: %w", name, err)
		}
		return string(data), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect legacy %s: %w", legacyName, err)
	}
	return loadStarterUML(currentPath, starter)
}

func ensureActivityDirectory(dir string) error {
	info, err := os.Lstat(dir)
	created := false
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("create activities directory: %w", err)
		}
		created = true
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return fmt.Errorf("inspect activities directory: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("activities path must be a real directory")
	}
	if created {
		return syncUMLDirectory(filepath.Dir(dir))
	}
	return nil
}

func migrateLegacyActivity(legacyPath, activityDir string) error {
	data, err := os.ReadFile(legacyPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read legacy activity: %w", err)
	}
	if !IsUMLPlaceholder(string(data)) {
		for number := 1; ; number++ {
			slug := "legacy-workflow"
			if number > 1 {
				slug = fmt.Sprintf("legacy-workflow-%d", number)
			}
			destination := filepath.Join(activityDir, slug+".puml")
			current, readErr := os.ReadFile(destination)
			if readErr == nil {
				if string(current) == string(data) {
					break
				}
				continue
			}
			if !errors.Is(readErr, os.ErrNotExist) {
				return fmt.Errorf("inspect migrated activity: %w", readErr)
			}
			if err := writeBytesAtomic(destination, data, ".uml-*.tmp"); err != nil {
				return fmt.Errorf("migrate legacy activity: %w", err)
			}
			break
		}
	}
	if err := os.Remove(legacyPath); err != nil {
		return fmt.Errorf("remove legacy activity: %w", err)
	}
	return syncUMLDirectory(filepath.Dir(legacyPath))
}

func syncUMLDirectory(dir string) error {
	parent, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open UML directory: %w", err)
	}
	syncErr := parent.Sync()
	closeErr := parent.Close()
	if syncErr != nil {
		return fmt.Errorf("sync UML directory: %w", syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close UML directory: %w", closeErr)
	}
	return nil
}

func sortedMapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
