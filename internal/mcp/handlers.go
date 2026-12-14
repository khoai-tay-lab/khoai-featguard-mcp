package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/graph"
	"github.com/khoai-tay-lab/khoai-featguard-mcp/internal/validator"
)

// InspectRequest identifies paths or feature IDs to inspect before editing.
type InspectRequest struct {
	Paths      []string `json:"paths,omitempty" jsonschema:"Repository-relative source paths expected to be edited. Inspect their current feature owners before changing any file. Pass an empty list to inspect all features."`
	FeatureIDs []string `json:"feature_ids,omitempty" jsonschema:"Optional known feature IDs to inspect in addition to owners of paths."`
	Keywords   []string `json:"keywords,omitempty" jsonschema:"Optional use-case or workflow keywords for selecting relevant per-use-case Activity diagrams when more than five exist."`
	MaxHops    int      `json:"max_hops,omitempty" jsonschema:"Dependency and dependent depth: 1 or 2. Omit for the default of 2."`
}

// InspectResult contains direct owners and bounded graph context.
type InspectResult struct {
	Message            string               `json:"message"`
	ConfirmationPolicy string               `json:"confirmation_policy,omitempty"`
	DirectOwners       []*graph.FeatureNode `json:"direct_owners"`
	Dependencies       []*graph.FeatureNode `json:"dependencies"`
	Dependents         []*graph.FeatureNode `json:"dependents"`
	StrictInvariants   map[string][]string  `json:"strict_invariants"`
	UseCasePUML        string               `json:"use_case_puml"`
	ClassPUML          string               `json:"class_puml"`
	ActivitySlugs      []string             `json:"activity_slugs"`
	Activities         map[string]string    `json:"activities"`
}

// UpsertRequest describes one complete feature node after editing.
type UpsertRequest struct {
	ID          string   `json:"id" jsonschema:"Stable, unique feature ID used by dependency references."`
	Name        string   `json:"name" jsonschema:"ALWAYS write the feature name in English, regardless of the user's prompt language."`
	Description string   `json:"description" jsonschema:"ALWAYS write the feature description in English, regardless of the user's prompt language. Explain the feature's behavior."`
	Files       []string `json:"files" jsonschema:"Complete current list of clean repository-relative file paths owned by this feature. Every path must already exist. Remove deleted and renamed-away paths."`
	DependsOn   []string `json:"depends_on" jsonschema:"Complete list of IDs of existing features this feature depends on. Use an empty list when there are no dependencies."`
	Invariants  []string `json:"invariants" jsonschema:"ALWAYS write every strict feature invariant in English, regardless of the user's prompt language. Include rules that code edits must preserve."`
}

// UpsertResult confirms the persisted feature update.
type UpsertResult struct {
	Message   string   `json:"message"`
	FeatureID string   `json:"feature_id"`
	Files     []string `json:"files"`
}

// UpsertUMLRequest replaces only the supplied living PlantUML diagrams.
type UpsertUMLRequest struct {
	UseCasePUML      *string           `json:"use_case_puml,omitempty" jsonschema:"Optional complete Use Case diagram in English. Start with @startuml and end with @enduml. Update when actors, capabilities, or feature interactions change."`
	ClassPUML        *string           `json:"class_puml,omitempty" jsonschema:"Optional complete Class diagram in English. Start with @startuml and end with @enduml. Update when packages, classes, structs, methods, or relationships change."`
	Activities       map[string]string `json:"activities,omitempty" jsonschema:"Optional map from safe kebab-case use-case slug to complete English PlantUML Activity diagram. Example: generate-response -> @startuml ... @enduml. Use one file per use case."`
	DeleteActivities []string          `json:"delete_activities,omitempty" jsonschema:"Optional activity slugs to delete when use cases are obsolete. Slugs become safe kebab-case filenames."`
}

// UpsertUMLResult identifies the diagrams updated in this call.
type UpsertUMLResult struct {
	Message      string   `json:"message"`
	UpdatedFiles []string `json:"updated_files"`
}

// FinalizeRequest has no parameters; it checks the complete Git worktree.
type FinalizeRequest struct{}

// FinalizeResult confirms that the worktree and updated graph agree.
type FinalizeResult struct {
	Synced  bool   `json:"synced"`
	Message string `json:"message"`
}

// ToolHandlers owns the baseline and updated IDs for a stdio session.
type ToolHandlers struct {
	repoRoot          string
	store             *graph.Store
	pathChecker       *validator.PathChecker
	gitValidator      *validator.GitValidator
	baselineGraph     *graph.FeatureGraph
	updatedFeatureIDs map[string]struct{}
	umlSynced         bool
	mu                sync.Mutex
}

// InspectContext captures the first baseline and returns owners and one- or
// two-hop dependency context with all associated strict invariants.
func (h *ToolHandlers) InspectContext(ctx context.Context, req InspectRequest) (InspectResult, error) {
	if h == nil {
		return InspectResult{}, fmt.Errorf("tool handlers are nil")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	maxHops := req.MaxHops
	if maxHops == 0 {
		maxHops = 2
	}
	if maxHops < 1 || maxHops > 2 {
		return InspectResult{}, fmt.Errorf("max_hops must be 1 or 2")
	}
	current, err := h.store.Load(ctx)
	if err != nil {
		return InspectResult{}, err
	}
	diagrams, err := h.store.LoadUML(ctx)
	if err != nil {
		return InspectResult{}, err
	}
	if h.baselineGraph == nil {
		h.baselineGraph = cloneGraph(current)
	}
	result := InspectResult{
		DirectOwners:     make([]*graph.FeatureNode, 0),
		Dependencies:     make([]*graph.FeatureNode, 0),
		Dependents:       make([]*graph.FeatureNode, 0),
		StrictInvariants: make(map[string][]string),
		UseCasePUML:      diagrams.UseCase,
		ClassPUML:        diagrams.Class,
		ActivitySlugs:    sortedActivitySlugs(diagrams.Activities),
		Activities:       make(map[string]string),
	}
	diagramInstruction := " Read the returned Use Case, Class, and relevant per-use-case Activity diagrams before editing. Call upsert_uml after upsert_feature in every coding session; update affected diagrams when workflows, use cases, or struct/class interfaces change."
	if graph.IsUMLPlaceholder(diagrams.UseCase) || graph.IsUMLPlaceholder(diagrams.Class) {
		diagramInstruction += " A system-wide diagram is a starter placeholder; scan the repository and replace it with real English PlantUML using upsert_uml."
	}
	if len(current.Features) == 0 {
		result.Activities = selectActivities(diagrams.Activities, req.Keywords, req.Paths, req.FeatureIDs)
		result.Message = "The feature graph is empty. Scan the repository, identify its initial features, and call upsert_feature for each feature before finalize_check." + diagramInstruction
		if len(diagrams.Activities) == 0 {
			result.Message += " No Activity diagrams exist yet; create one per use case in .featguard/activities/."
		}
		return result, nil
	}
	paths := make([]string, 0, len(req.Paths))
	for _, path := range req.Paths {
		normalized, err := graph.NormalizeRepoPath(h.repoRoot, path)
		if err != nil {
			return InspectResult{}, fmt.Errorf("inspect path %q: %w", path, err)
		}
		paths = append(paths, normalized)
	}
	query := graph.NewQueryEngine(current)
	direct := make(map[string]*graph.FeatureNode)
	for _, node := range query.ImpactedByPaths(paths) {
		direct[node.ID] = node
	}
	for _, id := range req.FeatureIDs {
		node, err := current.FindFeature(id)
		if err != nil {
			return InspectResult{}, fmt.Errorf("inspect feature ID %q: %w", id, err)
		}
		direct[id] = node
	}
	if len(paths) == 0 && len(req.FeatureIDs) == 0 && len(req.Keywords) == 0 {
		for id, node := range current.Features {
			direct[id] = node
		}
	}
	dependencies := make(map[string]*graph.FeatureNode)
	dependents := make(map[string]*graph.FeatureNode)
	for _, id := range sortedNodeIDs(direct) {
		node := direct[id]
		result.DirectOwners = append(result.DirectOwners, node)
		addInvariants(result.StrictInvariants, node)
		deps, err := query.Dependencies(id, maxHops)
		if err != nil {
			return InspectResult{}, err
		}
		for _, dependency := range deps {
			if _, isDirect := direct[dependency.ID]; !isDirect {
				dependencies[dependency.ID] = dependency
			}
		}
		reverse, err := query.Dependents(id, maxHops)
		if err != nil {
			return InspectResult{}, err
		}
		for _, dependent := range reverse {
			if _, isDirect := direct[dependent.ID]; !isDirect {
				dependents[dependent.ID] = dependent
			}
		}
	}
	for _, id := range sortedNodeIDs(dependencies) {
		node := dependencies[id]
		result.Dependencies = append(result.Dependencies, node)
		addInvariants(result.StrictInvariants, node)
	}
	for _, id := range sortedNodeIDs(dependents) {
		node := dependents[id]
		result.Dependents = append(result.Dependents, node)
		addInvariants(result.StrictInvariants, node)
	}
	if len(result.StrictInvariants) > 0 {
		result.ConfirmationPolicy = "CHANGE GATE (MANDATORY CONFIRMATION): Additive changes that preserve all existing feature behaviors and invariants may proceed directly. If fulfilling the request requires altering existing behavior, changing public contracts or schemas, or modifying or removing any existing invariant or Use Case or Activity flow, the agent MUST STOP before editing any source files. Explain the affected features, the existing behavior, invariant, or flow versus the proposed change, and downstream dependents. Ask the user for explicit confirmation and proceed only after approval. Then call upsert_feature and upsert_uml to reflect the approved change."
	}
	activityCandidates := append([]string{}, req.Keywords...)
	activityCandidates = append(activityCandidates, req.Paths...)
	activityCandidates = append(activityCandidates, req.FeatureIDs...)
	for _, group := range [][]*graph.FeatureNode{result.DirectOwners, result.Dependencies, result.Dependents} {
		for _, node := range group {
			activityCandidates = append(activityCandidates, node.ID, node.Name)
		}
	}
	result.Activities = selectActivities(diagrams.Activities, activityCandidates)
	if len(diagrams.Activities) > 5 && len(result.Activities) == 0 {
		diagramInstruction += " More than five Activity diagrams exist and none matched; call inspect_context with use-case keywords before editing."
	}
	if len(result.DirectOwners) == 0 {
		if len(req.Keywords) > 0 && len(req.Paths) == 0 && len(req.FeatureIDs) == 0 {
			result.Message = "Read the matching Activity diagrams and system-wide UML before editing. Supply paths or feature_ids to inspect feature ownership and strict invariants." + diagramInstruction
		} else {
			result.Message = "No feature owns the requested paths. Scan the relevant code and call upsert_feature to register a feature before finalize_check." + diagramInstruction
		}
	} else {
		result.Message = "Read all returned strict invariants and one- or two-hop dependencies and dependents before editing. After editing, call upsert_feature for each changed feature, sync UML with upsert_uml, then finalize_check." + diagramInstruction
	}
	return result, nil
}

// UpsertUML validates and persists the supplied diagrams after inspection.
func (h *ToolHandlers) UpsertUML(ctx context.Context, req UpsertUMLRequest) (UpsertUMLResult, error) {
	if h == nil {
		return UpsertUMLResult{}, fmt.Errorf("tool handlers are nil")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.baselineGraph == nil {
		return UpsertUMLResult{}, fmt.Errorf("call inspect_context and read the existing diagrams before calling upsert_uml")
	}
	_, err := h.store.UpdateUML(ctx, graph.UMLUpdate{
		UseCase: req.UseCasePUML, Class: req.ClassPUML, Activities: req.Activities, DeleteActivities: req.DeleteActivities,
	})
	if err != nil {
		return UpsertUMLResult{}, fmt.Errorf("upsert_uml: %w", err)
	}
	updated := make([]string, 0, 2+len(req.Activities)+len(req.DeleteActivities))
	if req.UseCasePUML != nil {
		updated = append(updated, ".featguard/use-case.puml")
	}
	if req.ClassPUML != nil {
		updated = append(updated, ".featguard/class.puml")
	}
	for slug := range req.Activities {
		normalized, _ := graph.NormalizeActivitySlug(slug)
		updated = append(updated, ".featguard/activities/"+normalized+".puml")
	}
	for _, slug := range req.DeleteActivities {
		normalized, _ := graph.NormalizeActivitySlug(slug)
		updated = append(updated, ".featguard/activities/"+normalized+".puml (deleted)")
	}
	sort.Strings(updated)
	h.umlSynced = true
	return UpsertUMLResult{Message: "Diagrams synchronized for this session. Call finalize_check after all feature upserts; sync UML again if features change later.", UpdatedFiles: updated}, nil
}

// UpsertFeature validates paths, persists a complete node, and records its ID.
func (h *ToolHandlers) UpsertFeature(ctx context.Context, req UpsertRequest) (UpsertResult, error) {
	if h == nil {
		return UpsertResult{}, fmt.Errorf("tool handlers are nil")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.baselineGraph == nil {
		return UpsertResult{}, fmt.Errorf("call inspect_context before editing or calling upsert_feature")
	}
	if strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Description) == "" {
		return UpsertResult{}, fmt.Errorf("id, name, and description are required; write name and description in English")
	}
	for _, invariant := range req.Invariants {
		if strings.TrimSpace(invariant) == "" {
			return UpsertResult{}, fmt.Errorf("invariants must be nonempty English rules")
		}
	}
	if err := h.pathChecker.ValidateFeatureFiles(req.Files); err != nil {
		return UpsertResult{}, fmt.Errorf("fix feature paths before upsert_feature: %w", err)
	}
	node := &graph.FeatureNode{
		ID:          req.ID,
		Name:        req.Name,
		Description: req.Description,
		Files:       append([]string(nil), req.Files...),
		DependsOn:   append([]string(nil), req.DependsOn...),
		Invariants:  append([]string(nil), req.Invariants...),
	}
	if err := h.store.Update(ctx, func(current *graph.FeatureGraph) error {
		current.Features[req.ID] = node
		return nil
	}); err != nil {
		return UpsertResult{}, fmt.Errorf("upsert feature %q: %w", req.ID, err)
	}
	h.updatedFeatureIDs[req.ID] = struct{}{}
	h.umlSynced = false
	return UpsertResult{
		Message:   "Feature persisted. Call upsert_uml to synchronize the affected diagrams after all feature updates, then finalize_check.",
		FeatureID: req.ID,
		Files:     append([]string(nil), node.Files...),
	}, nil
}

// FinalizeCheck compares changed Git paths with the session's graph updates.
func (h *ToolHandlers) FinalizeCheck(ctx context.Context) (FinalizeResult, error) {
	if h == nil {
		return FinalizeResult{}, fmt.Errorf("tool handlers are nil")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.baselineGraph == nil {
		return FinalizeResult{}, fmt.Errorf("call inspect_context before editing and finalize_check")
	}
	if len(h.updatedFeatureIDs) == 0 {
		return FinalizeResult{}, fmt.Errorf("call upsert_feature for each changed feature before finalize_check")
	}
	current, err := h.store.Load(ctx)
	if err != nil {
		return FinalizeResult{}, err
	}
	updatedIDs := make([]string, 0, len(h.updatedFeatureIDs))
	for id := range h.updatedFeatureIDs {
		updatedIDs = append(updatedIDs, id)
	}
	sort.Strings(updatedIDs)
	if err := h.gitValidator.CheckUpdatedFeatures(ctx, h.baselineGraph, current, updatedIDs); err != nil {
		return FinalizeResult{}, fmt.Errorf("finalize_check found graph drift; update the listed features with upsert_feature and retry: %w", err)
	}
	if !h.umlSynced {
		var newFeatures []string
		for _, id := range updatedIDs {
			if _, existed := h.baselineGraph.Features[id]; !existed {
				newFeatures = append(newFeatures, id)
			}
		}
		message := "call upsert_uml after the last upsert_feature to verify and synchronize the Use Case diagram, Class diagram, and per-use-case Activity diagrams before finalize_check"
		if len(newFeatures) > 0 {
			message += fmt.Sprintf("; new features %q may require new use cases or activity diagrams", newFeatures)
		}
		return FinalizeResult{}, fmt.Errorf("UML synchronization required: %s", message)
	}
	return FinalizeResult{Synced: true, Message: "Git changes, updated feature graph nodes, and session UML synchronization are complete. The coding session may complete."}, nil
}

func sortedActivitySlugs(activities map[string]string) []string {
	slugs := make([]string, 0, len(activities))
	for slug := range activities {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	return slugs
}

func selectActivities(activities map[string]string, candidates ...[]string) map[string]string {
	selected := make(map[string]string)
	if len(activities) <= 5 {
		for slug, text := range activities {
			selected[slug] = text
		}
		return selected
	}
	keywords := make(map[string]struct{})
	for _, group := range candidates {
		for _, candidate := range group {
			for _, token := range activityTokens(candidate) {
				if len(token) >= 3 {
					keywords[token] = struct{}{}
				}
			}
		}
	}
	for slug, text := range activities {
		for _, token := range strings.Split(slug, "-") {
			if _, matched := keywords[token]; matched {
				selected[slug] = text
				break
			}
		}
	}
	return selected
}

func activityTokens(value string) []string {
	return strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
	})
}

func cloneGraph(source *graph.FeatureGraph) *graph.FeatureGraph {
	copy := &graph.FeatureGraph{Version: source.Version, Features: make(map[string]*graph.FeatureNode, len(source.Features))}
	for id, node := range source.Features {
		clone := *node
		clone.Files = append([]string(nil), node.Files...)
		clone.DependsOn = append([]string(nil), node.DependsOn...)
		clone.Invariants = append([]string(nil), node.Invariants...)
		copy.Features[id] = &clone
	}
	return copy
}

func addInvariants(target map[string][]string, node *graph.FeatureNode) {
	target[node.ID] = append([]string{}, node.Invariants...)
}

func sortedNodeIDs(nodes map[string]*graph.FeatureNode) []string {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
