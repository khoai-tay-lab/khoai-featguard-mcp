package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/graph"
)

func TestDashboardServesEmbeddedPageAndLiveGraph(t *testing.T) {
	root := t.TempDir()
	server, err := NewServer(root)
	if err != nil {
		t.Fatal(err)
	}
	page := httptest.NewRecorder()
	server.Handler().ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
	if page.Code != http.StatusOK || !strings.Contains(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("dashboard response: status=%d, content-type=%q", page.Code, page.Header().Get("Content-Type"))
	}
	for _, expected := range []string{
		"vis-network.min.js", "Feature Graph", "Use Case Diagram", "Activity Diagram", "Class Diagram",
		"/api/uml", "kroki.io/plantuml/svg/", "www.plantuml.com/plantuml/svg/",
		"CompressionStream", "View source", "Copy source", "activity-select", "activity-prev", "activity-next", "3000", "Strict invariants", "feature.dependsOn",
		".featguard/use-case.puml", ".featguard/class.puml", "gravitationalConstant: -9500", "springLength: 230", "avoidOverlap: 1",
	} {
		if !strings.Contains(page.Body.String(), expected) {
			t.Errorf("embedded page is missing %q", expected)
		}
	}

	initial := fetchGraph(t, server.Handler())
	if initial.Version != 1 || len(initial.Features) != 0 {
		t.Fatalf("initial graph: %#v", initial)
	}
	if _, err := os.Stat(filepath.Join(root, ".featguard", "graph.json")); err != nil {
		t.Fatalf("graph was not initialized: %v", err)
	}
	uml := fetchUML(t, server.Handler())
	if !graph.IsUMLPlaceholder(uml.UseCase) || !graph.IsUMLPlaceholder(uml.Class) || len(uml.Activities) != 0 {
		t.Fatalf("UML endpoint did not return two starters and an empty activity map: %#v", uml)
	}

	store, err := graph.NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	err = store.Update(context.Background(), func(current *graph.FeatureGraph) error {
		current.Features["core"] = &graph.FeatureNode{ID: "core", Name: "Core", Invariants: []string{"Core remains stable"}}
		current.Features["api"] = &graph.FeatureNode{ID: "api", Name: "API", DependsOn: []string{"core"}, Files: []string{"api.go"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := fetchGraph(t, server.Handler())
	if len(updated.Features) != 2 || updated.Features["api"].DependsOn[0] != "core" {
		t.Fatalf("dashboard did not read updated graph: %#v", updated)
	}
	useCase := "@startuml\nactor Developer\n@enduml\n"
	activity := "@startuml\nstart\n:Query RAG;\nstop\n@enduml\n"
	if _, err := store.UpdateUML(context.Background(), graph.UMLUpdate{UseCase: &useCase, Activities: map[string]string{"query-rag": activity}}); err != nil {
		t.Fatal(err)
	}
	uml = fetchUML(t, server.Handler())
	if uml.UseCase != useCase || uml.Activities["query-rag"] != activity || !graph.IsUMLPlaceholder(uml.Class) {
		t.Fatalf("UML endpoint did not read live edits: %#v", uml)
	}
}

func TestDashboardRoutes(t *testing.T) {
	server, err := NewServer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodPost, "/api/graph", http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/uml", http.StatusMethodNotAllowed},
		{http.MethodPost, "/", http.StatusMethodNotAllowed},
		{http.MethodGet, "/missing", http.StatusNotFound},
	} {
		request := httptest.NewRequest(test.method, test.path, nil)
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != test.status {
			t.Errorf("%s %s: got %d, want %d", test.method, test.path, response.Code, test.status)
		}
	}
	if err := server.Run(context.Background(), 65536); err == nil {
		t.Fatal("expected invalid port to be rejected")
	}
}

func fetchUML(t *testing.T, handler http.Handler) graph.UMLDiagrams {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/uml", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("UML response: status=%d, content-type=%q", response.Code, response.Header().Get("Content-Type"))
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("UML response is cacheable: %q", response.Header().Get("Cache-Control"))
	}
	var diagrams graph.UMLDiagrams
	if err := json.NewDecoder(response.Body).Decode(&diagrams); err != nil {
		t.Fatal(err)
	}
	return diagrams
}

func fetchGraph(t *testing.T, handler http.Handler) graph.FeatureGraph {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/graph", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("graph response: status=%d, content-type=%q", response.Code, response.Header().Get("Content-Type"))
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("graph response is cacheable: %q", response.Header().Get("Cache-Control"))
	}
	var current graph.FeatureGraph
	if err := json.NewDecoder(response.Body).Decode(&current); err != nil {
		t.Fatal(err)
	}
	return current
}
