package mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/graph"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFullSessionWorkflow(t *testing.T) {
	root := testGitRepo(t)
	writeSource(t, root, "core.go", "package app\n")
	writeSource(t, root, "helper.go", "package app\n")
	writeSource(t, root, "foundation.go", "package app\n")
	git(t, root, "add", ".")
	git(t, root, "commit", "-qm", "baseline")
	server := mustServer(t, root)
	if err := server.handlers.store.Update(context.Background(), func(g *graph.FeatureGraph) error {
		g.Features["core"] = &graph.FeatureNode{ID: "core", Name: "Core", Description: "Core behavior", Files: []string{"core.go"}, DependsOn: []string{"helper"}, Invariants: []string{"Preserve core behavior."}}
		g.Features["helper"] = &graph.FeatureNode{ID: "helper", Name: "Helper", Description: "Helper behavior", Files: []string{"helper.go"}, DependsOn: []string{"foundation"}, Invariants: []string{"Keep helper results stable."}}
		g.Features["foundation"] = &graph.FeatureNode{ID: "foundation", Name: "Foundation", Description: "Shared behavior", Files: []string{"foundation.go"}, Invariants: []string{"Keep shared contracts stable."}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, client := connectTestClient(t, server)
	list, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != 4 {
		t.Fatalf("registered tools = %d, want 4", len(list.Tools))
	}
	assertToolSchema(t, list.Tools)

	inspect := callTool(t, ctx, client, "inspect_context", map[string]any{"paths": []string{"core.go"}, "max_hops": 2})
	if inspect.IsError {
		t.Fatalf("inspect_context failed: %s", toolText(inspect))
	}
	var inspected InspectResult
	decodeResult(t, inspect, &inspected)
	if len(inspected.DirectOwners) != 1 || inspected.DirectOwners[0].ID != "core" {
		t.Fatalf("direct owners = %#v", inspected.DirectOwners)
	}
	if len(inspected.Dependencies) != 2 || inspected.Dependencies[0].ID != "foundation" || inspected.Dependencies[1].ID != "helper" {
		t.Fatalf("two-hop dependencies = %#v", inspected.Dependencies)
	}
	if len(inspected.StrictInvariants) != 3 || len(inspected.StrictInvariants["foundation"]) != 1 {
		t.Fatalf("strict invariants = %#v", inspected.StrictInvariants)
	}
	for _, instruction := range []string{"MANDATORY CONFIRMATION", "Additive changes", "MUST STOP before editing any source files", "explicit confirmation", "downstream dependents", "upsert_feature", "upsert_uml"} {
		if !strings.Contains(inspected.ConfirmationPolicy, instruction) {
			t.Errorf("confirmation_policy is missing %q: %q", instruction, inspected.ConfirmationPolicy)
		}
	}
	if !graph.IsUMLPlaceholder(inspected.UseCasePUML) || !graph.IsUMLPlaceholder(inspected.ClassPUML) || len(inspected.ActivitySlugs) != 0 {
		t.Fatal("inspect_context did not return the system-wide starters and empty activity list")
	}
	dependentInspect := callTool(t, ctx, client, "inspect_context", map[string]any{"paths": []string{"foundation.go"}, "max_hops": 2})
	if dependentInspect.IsError {
		t.Fatalf("dependent inspection failed: %s", toolText(dependentInspect))
	}
	var dependentContext InspectResult
	decodeResult(t, dependentInspect, &dependentContext)
	if len(dependentContext.Dependents) != 2 || dependentContext.ConfirmationPolicy == "" {
		t.Fatalf("dependent features are missing the change gate: %#v", dependentContext)
	}

	writeSource(t, root, "core.go", "package app\n// changed core\n")
	writeSource(t, root, "helper.go", "package app\n// changed helper\n")
	upsertCore := callTool(t, ctx, client, "upsert_feature", map[string]any{
		"id": "core", "name": "Core", "description": "Core behavior after editing",
		"files": []string{"core.go"}, "depends_on": []string{"helper"},
		"invariants": []string{"Preserve core behavior."},
	})
	if upsertCore.IsError {
		t.Fatalf("upsert_feature failed: %s", toolText(upsertCore))
	}
	drift := callTool(t, ctx, client, "finalize_check", map[string]any{})
	if !drift.IsError || !strings.Contains(toolText(drift), "helper.go") || !strings.Contains(toolText(drift), "upsert_feature") {
		t.Fatalf("expected actionable drift for helper.go, got error=%v text=%q", drift.IsError, toolText(drift))
	}
	upsertHelper := callTool(t, ctx, client, "upsert_feature", map[string]any{
		"id": "helper", "name": "Helper", "description": "Helper behavior after editing",
		"files": []string{"helper.go"}, "depends_on": []string{"foundation"},
		"invariants": []string{"Keep helper results stable."},
	})
	if upsertHelper.IsError {
		t.Fatalf("fixing graph drift failed: %s", toolText(upsertHelper))
	}
	umlRequired := callTool(t, ctx, client, "finalize_check", map[string]any{})
	if !umlRequired.IsError || !strings.Contains(toolText(umlRequired), "upsert_uml") {
		t.Fatalf("finalize_check accepted unsynchronized UML: %q", toolText(umlRequired))
	}
	activity := "@startuml\nstart\n:Change core and helper;\nstop\n@enduml\n"
	umlUpdate := callTool(t, ctx, client, "upsert_uml", map[string]any{"activities": map[string]string{"Update Core": activity}})
	if umlUpdate.IsError {
		t.Fatalf("upsert_uml failed: %s", toolText(umlUpdate))
	}
	final := callTool(t, ctx, client, "finalize_check", map[string]any{})
	if final.IsError {
		t.Fatalf("finalize_check failed after fix: %s", toolText(final))
	}
	var finalized FinalizeResult
	decodeResult(t, final, &finalized)
	if !finalized.Synced {
		t.Fatalf("final result = %#v", finalized)
	}
}

func TestUMLToolWorkflow(t *testing.T) {
	root := testGitRepo(t)
	server := mustServer(t, root)
	ctx, client := connectTestClient(t, server)
	useCase := "@startuml\nactor Developer\nDeveloper --> (Ship feature)\n@enduml\n"
	beforeInspect := callTool(t, ctx, client, "upsert_uml", map[string]any{"use_case_puml": useCase})
	if !beforeInspect.IsError || !strings.Contains(toolText(beforeInspect), "inspect_context") {
		t.Fatalf("upsert_uml before inspection was accepted: %q", toolText(beforeInspect))
	}
	inspect := callTool(t, ctx, client, "inspect_context", map[string]any{})
	if inspect.IsError {
		t.Fatalf("inspect_context failed: %s", toolText(inspect))
	}
	var initial InspectResult
	decodeResult(t, inspect, &initial)
	if !strings.Contains(initial.Message, "upsert_uml") || !graph.IsUMLPlaceholder(initial.UseCasePUML) {
		t.Fatalf("placeholder guidance or content missing: %#v", initial)
	}
	invalid := callTool(t, ctx, client, "upsert_uml", map[string]any{
		"use_case_puml": useCase, "activities": map[string]string{"Ship Feature": "@startuml\nmissing end"},
	})
	if !invalid.IsError || !strings.Contains(toolText(invalid), "@enduml") {
		t.Fatalf("invalid UML was accepted: %q", toolText(invalid))
	}
	empty := callTool(t, ctx, client, "upsert_uml", map[string]any{})
	if !empty.IsError {
		t.Fatal("empty upsert_uml was accepted")
	}
	activity := "@startuml\nstart\n:Ship feature;\nstop\n@enduml\n"
	upsert := callTool(t, ctx, client, "upsert_uml", map[string]any{"use_case_puml": useCase, "activities": map[string]string{"Ship Feature": activity}})
	if upsert.IsError {
		t.Fatalf("upsert_uml failed: %s", toolText(upsert))
	}
	var updated UpsertUMLResult
	decodeResult(t, upsert, &updated)
	if len(updated.UpdatedFiles) != 2 || updated.UpdatedFiles[0] != ".featguard/activities/ship-feature.puml" || updated.UpdatedFiles[1] != ".featguard/use-case.puml" {
		t.Fatalf("updated files = %v", updated.UpdatedFiles)
	}
	inspect = callTool(t, ctx, client, "inspect_context", map[string]any{})
	if inspect.IsError {
		t.Fatalf("reinspection failed: %s", toolText(inspect))
	}
	var after InspectResult
	decodeResult(t, inspect, &after)
	if after.UseCasePUML != useCase || after.Activities["ship-feature"] != activity || !graph.IsUMLPlaceholder(after.ClassPUML) || len(after.ActivitySlugs) != 1 || after.ActivitySlugs[0] != "ship-feature" {
		t.Fatalf("inspect_context did not return updated diagrams: %#v", after)
	}
	remove := callTool(t, ctx, client, "upsert_uml", map[string]any{"delete_activities": []string{"ship-feature"}})
	if remove.IsError {
		t.Fatalf("delete_activities failed: %s", toolText(remove))
	}
}

func TestInspectSelectsRelevantActivitiesOverFive(t *testing.T) {
	root := testGitRepo(t)
	writeSource(t, root, "query_rag.go", "package app\n")
	server := mustServer(t, root)
	if err := server.handlers.store.Update(context.Background(), func(g *graph.FeatureGraph) error {
		g.Features["query-rag"] = &graph.FeatureNode{ID: "query-rag", Name: "Query RAG", Description: "Retrieve context", Files: []string{"query_rag.go"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	activities := map[string]string{}
	for _, slug := range []string{"query-rag", "generate-response", "sign-in", "upload-file", "export-report", "manage-users"} {
		activities[slug] = "@startuml\nstart\n:Complete " + slug + ";\nstop\n@enduml\n"
	}
	if _, err := server.handlers.store.UpdateUML(context.Background(), graph.UMLUpdate{Activities: activities}); err != nil {
		t.Fatal(err)
	}
	ctx, client := connectTestClient(t, server)
	inspect := callTool(t, ctx, client, "inspect_context", map[string]any{"paths": []string{"query_rag.go"}})
	if inspect.IsError {
		t.Fatal(toolText(inspect))
	}
	var result InspectResult
	decodeResult(t, inspect, &result)
	if len(result.ActivitySlugs) != 6 || len(result.Activities) != 1 || result.Activities["query-rag"] == "" {
		t.Fatalf("activity matching failed: %#v", result)
	}
	if result.ConfirmationPolicy == "" {
		t.Fatal("matched feature without invariants is missing confirmation_policy")
	}
	inspect = callTool(t, ctx, client, "inspect_context", map[string]any{"keywords": []string{"export report"}})
	if inspect.IsError {
		t.Fatal(toolText(inspect))
	}
	result = InspectResult{}
	decodeResult(t, inspect, &result)
	if len(result.Activities) != 1 || result.Activities["export-report"] == "" {
		t.Fatalf("keyword matching failed: %#v", result.Activities)
	}
}

func TestEmptyGraphAndWorkflowOrdering(t *testing.T) {
	root := testGitRepo(t)
	server := mustServer(t, root)
	ctx, client := connectTestClient(t, server)
	beforeInspect := callTool(t, ctx, client, "upsert_feature", map[string]any{
		"id": "initial", "name": "Initial", "description": "Initial feature",
		"files": []string{}, "depends_on": []string{}, "invariants": []string{},
	})
	if !beforeInspect.IsError || !strings.Contains(toolText(beforeInspect), "inspect_context") {
		t.Fatalf("upsert before inspection was accepted: %q", toolText(beforeInspect))
	}
	inspected := callTool(t, ctx, client, "inspect_context", map[string]any{})
	if inspected.IsError {
		t.Fatalf("empty-graph inspection failed: %s", toolText(inspected))
	}
	var result InspectResult
	decodeResult(t, inspected, &result)
	if !strings.Contains(result.Message, "Scan the repository") || !strings.Contains(result.Message, "upsert_feature") {
		t.Fatalf("empty-graph instructions = %q", result.Message)
	}
	if result.ConfirmationPolicy != "" {
		t.Fatalf("empty graph unexpectedly requires confirmation: %q", result.ConfirmationPolicy)
	}
	beforeUpsert := callTool(t, ctx, client, "finalize_check", map[string]any{})
	if !beforeUpsert.IsError || !strings.Contains(toolText(beforeUpsert), "upsert_feature") {
		t.Fatalf("finalize before upsert was accepted: %q", toolText(beforeUpsert))
	}
	missing := callTool(t, ctx, client, "upsert_feature", map[string]any{
		"id": "initial", "name": "Initial", "description": "Initial feature",
		"files": []string{"missing.go"}, "depends_on": []string{}, "invariants": []string{},
	})
	if !missing.IsError || !strings.Contains(toolText(missing), "missing.go") {
		t.Fatalf("missing path was accepted: %q", toolText(missing))
	}
}

func assertToolSchema(t *testing.T, tools []*sdkmcp.Tool) {
	t.Helper()
	byName := make(map[string]*sdkmcp.Tool)
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	for _, name := range []string{"inspect_context", "upsert_feature", "upsert_uml", "finalize_check"} {
		if byName[name] == nil || byName[name].Description == "" {
			t.Fatalf("missing tool description for %q", name)
		}
	}
	if !strings.Contains(byName["inspect_context"].Description, "BEFORE editing") || !strings.Contains(byName["finalize_check"].Description, "AFTER editing") {
		t.Fatal("mandatory tool ordering is absent from descriptions")
	}
	schema, err := json.Marshal(byName["upsert_feature"].InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"name", "description", "invariants", "ALWAYS write", "English"} {
		if !strings.Contains(string(schema), term) {
			t.Fatalf("upsert input schema lacks %q: %s", term, schema)
		}
	}
	umlSchema, err := json.Marshal(byName["upsert_uml"].InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"use_case_puml", "activities", "delete_activities", "class_puml", "English", "@startuml"} {
		if !strings.Contains(string(umlSchema), term) {
			t.Fatalf("UML input schema lacks %q: %s", term, umlSchema)
		}
	}
	var umlInput struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(umlSchema, &umlInput); err != nil {
		t.Fatal(err)
	}
	if len(umlInput.Required) != 0 {
		t.Fatalf("UML fields must be optional: %s", umlSchema)
	}
}

func connectTestClient(t *testing.T, server *Server) (context.Context, *sdkmcp.ClientSession) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	serverTransport, clientTransport := sdkmcp.NewInMemoryTransports()
	serverSession, err := server.sdkServer.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { serverSession.Close() })
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "featguard-test-client", Version: "v0.1.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clientSession.Close() })
	return ctx, clientSession
}

func callTool(t *testing.T, ctx context.Context, client *sdkmcp.ClientSession, name string, args any) *sdkmcp.CallToolResult {
	t.Helper()
	result, err := client.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return result
}

func decodeResult(t *testing.T, result *sdkmcp.CallToolResult, output any) {
	t.Helper()
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, output); err != nil {
		t.Fatalf("decode tool result %s: %v", data, err)
	}
}

func toolText(result *sdkmcp.CallToolResult) string {
	var parts []string
	for _, block := range result.Content {
		if text, ok := block.(*sdkmcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func mustServer(t *testing.T, root string) *Server {
	t.Helper()
	server, err := NewServer(root)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func testGitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	git(t, root, "init", "-q")
	git(t, root, "config", "user.name", "MCP Test")
	git(t, root, "config", "user.email", "mcp@example.test")
	return root
}

func git(t *testing.T, root string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-C", root}, args...)...)
	command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

func writeSource(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}
