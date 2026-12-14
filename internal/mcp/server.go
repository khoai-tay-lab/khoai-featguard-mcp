package mcp

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/graph"
	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/validator"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server exposes feature graph tools over MCP.
type Server struct {
	sdkServer *sdkmcp.Server
	handlers  *ToolHandlers
}

// NewServer creates a server bound to a repository root.
func NewServer(repoRoot string) (*Server, error) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve repository root: %w", err)
	}
	store, err := graph.NewStore(root)
	if err != nil {
		return nil, err
	}
	pathChecker, err := validator.NewPathChecker(root)
	if err != nil {
		return nil, err
	}
	gitValidator, err := validator.NewGitValidator(root)
	if err != nil {
		return nil, err
	}
	server := &Server{
		sdkServer: sdkmcp.NewServer(&sdkmcp.Implementation{Name: "khoai-featguard", Version: "v0.1.0"}, nil),
		handlers: &ToolHandlers{
			repoRoot:          root,
			store:             store,
			pathChecker:       pathChecker,
			gitValidator:      gitValidator,
			updatedFeatureIDs: make(map[string]struct{}),
		},
	}
	server.registerTools()
	return server, nil
}

// InitializeGraph creates the graph and starter UML diagrams if absent.
func (s *Server) InitializeGraph(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("MCP server is nil")
	}
	return s.handlers.store.Initialize(ctx)
}

// RunStdio serves MCP requests on stdin and stdout until the client disconnects.
func (s *Server) RunStdio(ctx context.Context) error {
	if s == nil {
		return fmt.Errorf("MCP server is nil")
	}
	if err := s.InitializeGraph(ctx); err != nil {
		return err
	}
	return s.sdkServer.Run(ctx, &sdkmcp.StdioTransport{})
}

func (s *Server) registerTools() {
	sdkmcp.AddTool(s.sdkServer, &sdkmcp.Tool{
		Name:        "inspect_context",
		Description: "MUST call BEFORE editing any repository files. Load the feature graph, direct owners, one or two hops of dependencies and dependents, strict invariants, the full system-wide Use Case and Class diagrams, all activity slugs, and relevant per-use-case Activity diagram contents. When existing features are returned, obey the confirmation_policy change gate before editing. If more than five activities exist, pass keywords to select relevant workflows. Read returned diagrams before editing. Replace starter placeholders and create missing per-use-case activities with upsert_uml.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, input InspectRequest) (*sdkmcp.CallToolResult, InspectResult, error) {
		result, err := s.handlers.InspectContext(ctx, input)
		return nil, result, err
	})

	sdkmcp.AddTool(s.sdkServer, &sdkmcp.Tool{
		Name:        "upsert_feature",
		Description: "Call AFTER editing to register or update every changed feature in .featguard/graph.json. Every declared file must exist inside the repository. ALWAYS write feature names, descriptions, and invariants in English regardless of the user's prompt language. Update dependencies and file lists, including removing deleted or renamed paths. Then call finalize_check.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, input UpsertRequest) (*sdkmcp.CallToolResult, UpsertResult, error) {
		result, err := s.handlers.UpsertFeature(ctx, input)
		return nil, result, err
	})

	sdkmcp.AddTool(s.sdkServer, &sdkmcp.Tool{
		Name:        "upsert_uml",
		Description: "MUST call AFTER the last upsert_feature in every coding session, before finalize_check. Verify which living diagrams need changes and supply complete English PlantUML with @startuml and @enduml boundaries. Use use_case_puml for system-wide use cases, class_puml for classes/structs, activities for per-use-case workflows keyed by safe kebab-case slugs, and delete_activities for obsolete workflows. ALWAYS write labels, actors, classes, methods, and annotations in English. Omitted diagrams stay unchanged; replace starter placeholders when bootstrapping.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, input UpsertUMLRequest) (*sdkmcp.CallToolResult, UpsertUMLResult, error) {
		result, err := s.handlers.UpsertUML(ctx, input)
		return nil, result, err
	})

	sdkmcp.AddTool(s.sdkServer, &sdkmcp.Tool{
		Name:        "finalize_check",
		Description: "MUST call AFTER editing files, upsert_feature for every changed feature, and upsert_uml after the last feature upsert. Compare staged, unstaged, renamed, deleted, and untracked Git paths against the graph. Session checks require UML synchronization; new features or core workflow changes should update the Use Case, Class, or per-use-case Activity diagrams as appropriate. If drift or UML synchronization is reported, fix it and retry finalize_check.",
	}, func(ctx context.Context, _ *sdkmcp.CallToolRequest, _ FinalizeRequest) (*sdkmcp.CallToolResult, FinalizeResult, error) {
		result, err := s.handlers.FinalizeCheck(ctx)
		return nil, result, err
	})
}
