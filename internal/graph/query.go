package graph

import (
	"fmt"
	"sort"
)

// QueryEngine traverses a snapshot of a feature graph.
type QueryEngine struct {
	graph *FeatureGraph
}

// NewQueryEngine creates a query engine for a graph snapshot.
func NewQueryEngine(graph *FeatureGraph) *QueryEngine {
	return &QueryEngine{graph: graph}
}

// ImpactedByPaths returns the direct owners of repository-relative paths.
// Invalid or escaping input paths do not match any feature.
func (q *QueryEngine) ImpactedByPaths(paths []string) []*FeatureNode {
	if q == nil || q.graph == nil {
		return nil
	}
	wanted := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if normalized, err := normalizeRelativePath(path); err == nil {
			wanted[normalized] = struct{}{}
		}
	}
	var result []*FeatureNode
	for _, id := range sortedFeatureIDs(q.graph) {
		node := q.graph.Features[id]
		if node == nil {
			continue
		}
		for _, file := range node.Files {
			if _, ok := wanted[file]; ok {
				result = append(result, node)
				break
			}
		}
	}
	return result
}

// Dependencies returns dependencies one through maxHops edges away, in BFS order.
func (q *QueryEngine) Dependencies(id string, maxHops int) ([]*FeatureNode, error) {
	return q.traverseBFS(id, maxHops, "dependencies")
}

// Dependents returns reverse dependencies one through maxHops edges away.
func (q *QueryEngine) Dependents(id string, maxHops int) ([]*FeatureNode, error) {
	return q.traverseBFS(id, maxHops, "dependents")
}

// DependencyClosure returns every reachable dependency in depth-first order.
func (q *QueryEngine) DependencyClosure(id string) ([]*FeatureNode, error) {
	return q.traverseDFS(id)
}

func (q *QueryEngine) traverseBFS(start string, maxHops int, direction string) ([]*FeatureNode, error) {
	if err := q.validateStart(start); err != nil {
		return nil, err
	}
	if maxHops < 0 {
		return nil, fmt.Errorf("maxHops must not be negative")
	}
	if maxHops == 0 {
		return []*FeatureNode{}, nil
	}
	type entry struct {
		id    string
		depth int
	}
	queue := []entry{{id: start, depth: 0}}
	visited := map[string]struct{}{start: {}}
	result := make([]*FeatureNode, 0)
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.depth == maxHops {
			continue
		}
		neighbors, err := q.neighbors(current.id, direction)
		if err != nil {
			return nil, err
		}
		for _, next := range neighbors {
			if _, seen := visited[next]; seen {
				continue
			}
			visited[next] = struct{}{}
			node, err := q.graph.FindFeature(next)
			if err != nil {
				return nil, err
			}
			result = append(result, node)
			queue = append(queue, entry{id: next, depth: current.depth + 1})
		}
	}
	return result, nil
}

func (q *QueryEngine) traverseDFS(start string) ([]*FeatureNode, error) {
	if err := q.validateStart(start); err != nil {
		return nil, err
	}
	stack := []string{start}
	visited := make(map[string]struct{})
	result := make([]*FeatureNode, 0)
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, seen := visited[current]; seen {
			continue
		}
		visited[current] = struct{}{}
		if current != start {
			node, err := q.graph.FindFeature(current)
			if err != nil {
				return nil, err
			}
			result = append(result, node)
		}
		neighbors, err := q.neighbors(current, "dependencies")
		if err != nil {
			return nil, err
		}
		for i := len(neighbors) - 1; i >= 0; i-- {
			next := neighbors[i]
			if _, seen := visited[next]; seen {
				continue
			}
			stack = append(stack, next)
		}
	}
	return result, nil
}

func (q *QueryEngine) validateStart(id string) error {
	if q == nil || q.graph == nil {
		return fmt.Errorf("query graph is nil")
	}
	_, err := q.graph.FindFeature(id)
	return err
}

func (q *QueryEngine) neighbors(id, direction string) ([]string, error) {
	if direction == "dependencies" {
		node, err := q.graph.FindFeature(id)
		if err != nil {
			return nil, err
		}
		neighbors := append([]string(nil), node.DependsOn...)
		sort.Strings(neighbors)
		return neighbors, nil
	}
	if direction != "dependents" {
		return nil, fmt.Errorf("unknown traversal direction %q", direction)
	}
	var neighbors []string
	for _, featureID := range sortedFeatureIDs(q.graph) {
		node := q.graph.Features[featureID]
		if node == nil {
			continue
		}
		for _, dependencyID := range node.DependsOn {
			if dependencyID == id {
				neighbors = append(neighbors, featureID)
				break
			}
		}
	}
	return neighbors, nil
}

func sortedFeatureIDs(graph *FeatureGraph) []string {
	ids := make([]string, 0, len(graph.Features))
	for id := range graph.Features {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
