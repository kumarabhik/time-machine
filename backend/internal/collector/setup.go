package collector

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"timemachine/backend/internal/manifest"
	"timemachine/backend/internal/project"
)

// placeholder is the replay engine's ${var} syntax (replayengine.resolve).
var placeholder = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]{0,63})\}`)

// scenarioSteps is the manifest scenario for a captured request (DEC-058, design §33.11). Without
// a route setup it is the captured request alone. With one, the setup steps run first and every
// bound path parameter of the captured request takes the value a setup step saved, so the
// request acts on the entity the setup created. note describes the synthetic part for the
// manifest's assumptions ("" when there is none).
//
// A setup that cannot bind fails closed: a captured path that does not match the route, a bound
// parameter the route lacks, a bound variable no step saves, or a step that uses a variable no
// earlier step saved.
func scenarioSteps(route project.Route, captured manifest.HTTPRequest) (steps []manifest.Step, note string, err error) {
	if route.Setup == nil {
		return []manifest.Step{{StepID: "s1", Request: captured}}, "", nil
	}
	saved := map[string]bool{}
	var ids []string
	for _, s := range route.Setup.Steps {
		req := manifest.HTTPRequest{Method: s.Request.Method, Path: s.Request.Path, Headers: s.Request.Headers}
		if s.Request.Body != nil {
			b, err := json.Marshal(s.Request.Body)
			if err != nil {
				return nil, "", fmt.Errorf("collector: setup step %s body: %w", s.StepID, err)
			}
			req.Body = b
		}
		used := []string{req.Path, string(req.Body)}
		for _, v := range req.Headers {
			used = append(used, v)
		}
		for _, u := range used {
			for _, m := range placeholder.FindAllStringSubmatch(u, -1) {
				if !saved[m[1]] {
					return nil, "", fmt.Errorf("collector: setup step %s uses ${%s}, which no earlier step saves", s.StepID, m[1])
				}
			}
		}
		for name := range s.Save {
			saved[name] = true
		}
		steps = append(steps, manifest.Step{StepID: s.StepID, Request: req, Save: s.Save})
		ids = append(ids, s.StepID)
	}

	_, tmpl, ok := strings.Cut(route.Route, " ")
	if !ok {
		return nil, "", fmt.Errorf("collector: route %q has no path", route.Route)
	}
	tsegs, csegs := strings.Split(tmpl, "/"), strings.Split(captured.Path, "/")
	if len(tsegs) != len(csegs) {
		return nil, "", fmt.Errorf("collector: captured path %q does not match route %q", captured.Path, route.Route)
	}
	params := map[string]bool{}
	for i, t := range tsegs {
		if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
			name := t[1 : len(t)-1]
			params[name] = true
			if v, bound := route.Setup.PathParams[name]; bound {
				csegs[i] = "${" + v + "}"
			}
			continue
		}
		if t != csegs[i] {
			return nil, "", fmt.Errorf("collector: captured path %q does not match route %q", captured.Path, route.Route)
		}
	}
	bindings := make([]string, 0, len(route.Setup.PathParams))
	for param, v := range route.Setup.PathParams {
		if !params[param] {
			return nil, "", fmt.Errorf("collector: setup binds {%s}, which route %q does not have", param, route.Route)
		}
		if !saved[v] {
			return nil, "", fmt.Errorf("collector: setup binds {%s} to ${%s}, which no setup step saves", param, v)
		}
		bindings = append(bindings, "{"+param+"}")
	}
	sort.Strings(bindings)
	bound := captured
	bound.Path = strings.Join(csegs, "/")
	steps = append(steps, manifest.Step{StepID: "s1", Request: bound})
	note = fmt.Sprintf("Setup steps %s are written by hand in the service registration and were not captured (DEC-058); the captured request's %s comes from them",
		strings.Join(ids, ", "), strings.Join(bindings, ", "))
	return steps, note, nil
}
