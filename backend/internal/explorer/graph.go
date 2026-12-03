// Package explorer serves read-only views across a project's stored data (FR17, P2-12; P2-16):
// the dependency graph (declared dependencies and the calls the trusted mock recorder counted) and
// trace correlation (stored events that share a W3C trace ID). Nothing here guesses: a link that is
// not stored is not drawn, and the notes say what is and is not observed.
package explorer

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/project"
)

// Service reads a project's views.
type Service struct {
	Pool *pgxpool.Pool
	Regs []project.Registration
}

// Graph is a project's services and their dependencies.
type Graph struct {
	ProjectID    string        `json:"project_id"`
	ObservedRuns int           `json:"observed_runs"`
	Services     []ServiceNode `json:"services"`
	Notes        []string      `json:"notes"`
}

// ServiceNode is one service of the project.
type ServiceNode struct {
	Service      string           `json:"service"`
	Routes       []string         `json:"routes"`
	Dependencies []DependencyNode `json:"dependencies"`
}

// DependencyNode is one outbound dependency, declared or only observed.
type DependencyNode struct {
	Name          string      `json:"name"`
	ObservedCalls int         `json:"observed_calls"`
	Operations    []Operation `json:"operations"`
}

// Operation is one dependency operation. Endpoint is empty when it is not declared.
type Operation struct {
	Operation     string `json:"operation"`
	Endpoint      string `json:"endpoint,omitempty"`
	Declared      bool   `json:"declared"`
	ObservedCalls int    `json:"observed_calls"`
}

var graphNotes = []string{
	"Observed calls are what the trusted mock recorder counted in this project's stored sandbox runs (replays, experiments, trials); production traffic is not observed.",
	"Every dependency runs as a strict mock in a sandbox, so an undeclared operation is refused there and shown here, never hidden.",
	"A service without a registration shows no routes or dependencies.",
}

// Graph builds the project's dependency graph. The caller checks the project is the caller's.
func (s *Service) Graph(ctx context.Context, projectID string) (Graph, error) {
	g := Graph{ProjectID: projectID, Services: []ServiceNode{}, Notes: append([]string(nil), graphNotes...)}

	rows, err := s.Pool.Query(ctx, `SELECT name FROM services WHERE project_id = $1 ORDER BY name`, projectID)
	if err != nil {
		return Graph{}, fmt.Errorf("explorer: services: %w", err)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return Graph{}, err
		}
		names = append(names, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Graph{}, err
	}

	run := ` FROM sandbox_runs sr JOIN replay_manifests rm ON rm.id = sr.manifest_id
		JOIN investigations i ON i.id = rm.investigation_id JOIN incidents inc ON inc.id = i.incident_id
		JOIN services svc ON svc.id = inc.service_id
		WHERE inc.project_id = $1 AND jsonb_typeof(sr.outcome->'mock_calls'->'counts') = 'object'`
	if err := s.Pool.QueryRow(ctx, `SELECT count(*)`+run, projectID).Scan(&g.ObservedRuns); err != nil {
		return Graph{}, fmt.Errorf("explorer: observed runs: %w", err)
	}
	// counts[service][dependency][operation]
	counts := map[string]map[string]map[string]int{}
	crow, err := s.Pool.Query(ctx, `SELECT svc.name, kv.key, sum((kv.value)::int)`+
		strings.Replace(run, "WHERE", ", jsonb_each_text(sr.outcome->'mock_calls'->'counts') kv WHERE", 1)+
		` GROUP BY svc.name, kv.key`, projectID)
	if err != nil {
		return Graph{}, fmt.Errorf("explorer: recorded calls: %w", err)
	}
	for crow.Next() {
		var svc, key string
		var n int
		if err := crow.Scan(&svc, &key, &n); err != nil {
			crow.Close()
			return Graph{}, err
		}
		dep, op, ok := strings.Cut(key, ".")
		if !ok {
			dep, op = key, ""
		}
		if counts[svc] == nil {
			counts[svc] = map[string]map[string]int{}
		}
		if counts[svc][dep] == nil {
			counts[svc][dep] = map[string]int{}
		}
		counts[svc][dep][op] += n
	}
	crow.Close()
	if err := crow.Err(); err != nil {
		return Graph{}, err
	}

	for _, name := range names {
		node := ServiceNode{Service: name, Routes: []string{}, Dependencies: []DependencyNode{}}
		declared := map[string]map[string]string{} // dependency -> operation -> endpoint
		for _, r := range s.Regs {
			if r.Service != name {
				continue
			}
			for _, rt := range r.Routes {
				node.Routes = append(node.Routes, rt.Route)
			}
			for _, d := range r.Dependencies {
				declared[d.Name] = d.Operations
			}
		}
		sort.Strings(node.Routes)
		seen := map[string]bool{}
		for dep := range declared {
			seen[dep] = true
		}
		for dep := range counts[name] {
			seen[dep] = true
		}
		for _, dep := range sortedKeys(seen) {
			d := DependencyNode{Name: dep, Operations: []Operation{}}
			ops := map[string]bool{}
			for op := range declared[dep] {
				ops[op] = true
			}
			for op := range counts[name][dep] {
				ops[op] = true
			}
			for _, op := range sortedKeys(ops) {
				endpoint, isDeclared := declared[dep][op]
				n := counts[name][dep][op]
				d.Operations = append(d.Operations, Operation{Operation: op, Endpoint: endpoint, Declared: isDeclared, ObservedCalls: n})
				d.ObservedCalls += n
			}
			node.Dependencies = append(node.Dependencies, d)
		}
		g.Services = append(g.Services, node)
	}
	return g, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
