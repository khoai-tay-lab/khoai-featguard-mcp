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
	if len(list.Tools) != 3 {
		t.Fatalf("registered tools = %d, want 3", len(list.Tools))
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
	for _, name := range []string{"inspect_context", "upsert_feature", "finalize_check"} {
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
