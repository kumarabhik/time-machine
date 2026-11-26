// Package dockerproxy is the restricted Docker socket proxy (review F-12, design doc §34.4.9,
// roadmap L08). Only the worker reaches it; the API container has no Docker access at all.
//
// It forwards only the Docker API calls the sandbox engine makes, and it re-checks the requests
// that create attack surface: every container must carry the sandbox hardening (§10.4, §32.4,
// S02) and every build must run without network. A compromised worker therefore still cannot
// start a privileged container, mount the host, or reach volumes, swarm or plugins.
package dockerproxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// route is one allowed method + path pattern (after the optional /v1.xx prefix).
type route struct {
	method string
	re     *regexp.Regexp
}

const name = `[A-Za-z0-9][A-Za-z0-9_.:@/-]*`

var routes = func() []route {
	r := func(method, pattern string) route {
		return route{method, regexp.MustCompile("^" + strings.ReplaceAll(pattern, "{name}", name) + "$")}
	}
	return []route{
		r("GET", "/_ping"), r("HEAD", "/_ping"), r("GET", "/version"), r("GET", "/info"),
		// Classic builder only (the worker sets DOCKER_BUILDKIT=0). BuildKit's /session and /grpc
		// tunnel arbitrary builder calls past checkBuild, so they are not on the list (DEC-028).
		r("POST", "/build"),
		r("GET", "/images/{name}/json"),
		r("GET", "/containers/json"), r("POST", "/containers/create"),
		r("GET", "/containers/[A-Za-z0-9_.-]+/json"), r("POST", "/containers/[A-Za-z0-9_.-]+/start"),
		r("GET", "/containers/[A-Za-z0-9_.-]+/logs"), r("GET", "/containers/[A-Za-z0-9_.-]+/stats"),
		r("POST", "/containers/[A-Za-z0-9_.-]+/wait"), r("DELETE", "/containers/[A-Za-z0-9_.-]+"),
		r("POST", "/containers/[A-Za-z0-9_.-]+/exec"),
		r("POST", "/exec/[A-Za-z0-9]+/start"), r("GET", "/exec/[A-Za-z0-9]+/json"), r("POST", "/exec/[A-Za-z0-9]+/resize"),
		r("GET", "/networks"), r("POST", "/networks/create"), r("GET", "/networks/[A-Za-z0-9_.-]+"),
		r("POST", "/networks/[A-Za-z0-9_.-]+/connect"), r("POST", "/networks/[A-Za-z0-9_.-]+/disconnect"),
		r("DELETE", "/networks/[A-Za-z0-9_.-]+"),
	}
}()

var versionPrefix = regexp.MustCompile(`^/v[0-9]+\.[0-9]+`)

// routeAllowed reports whether method and path are on the allowlist. Paths that change under
// cleaning (.., //) are refused outright.
func routeAllowed(method, p string) bool {
	if path.Clean(p) != p {
		return false
	}
	p = versionPrefix.ReplaceAllString(p, "")
	for _, r := range routes {
		if r.method == method && r.re.MatchString(p) {
			return true
		}
	}
	return false
}

// trimVersion returns the path without its API version prefix.
func trimVersion(p string) string { return versionPrefix.ReplaceAllString(p, "") }

type hostConfig struct {
	Privileged     bool
	Binds          []string
	Mounts         []json.RawMessage
	Devices        []json.RawMessage
	CapAdd         []string
	CapDrop        []string
	SecurityOpt    []string
	ReadonlyRootfs bool
	Memory         int64
	MemorySwap     int64
	PidsLimit      *int64
	NetworkMode    string
	PidMode        string
	IpcMode        string
	UTSMode        string
	UsernsMode     string
	CgroupnsMode   string
}

type createBody struct {
	User       string
	Labels     map[string]string
	HostConfig hostConfig
}

var errNetworkMode = errors.New("dockerproxy: builds must use --network none")

// checkCreate enforces the sandbox hardening on POST /containers/create.
func checkCreate(b []byte) error {
	var c createBody
	if err := json.Unmarshal(b, &c); err != nil {
		return fmt.Errorf("dockerproxy: container create body: %w", err)
	}
	h := c.HostConfig
	var problems []string
	add := func(cond bool, msg string) {
		if cond {
			problems = append(problems, msg)
		}
	}
	add(h.Privileged, "privileged")
	add(len(h.Binds) > 0 || len(h.Mounts) > 0, "host mounts")
	add(len(h.Devices) > 0, "devices")
	add(len(h.CapAdd) > 0, "added capabilities")
	add(!contains(h.CapDrop, "ALL"), "capabilities not dropped (cap-drop ALL)")
	add(!h.ReadonlyRootfs, "writable root filesystem")
	add(!contains(h.SecurityOpt, "no-new-privileges") && !contains(h.SecurityOpt, "no-new-privileges:true"), "no-new-privileges missing")
	for _, o := range h.SecurityOpt {
		add(strings.Contains(o, "unconfined"), "security option "+o)
	}
	add(h.Memory <= 0, "no memory limit")
	add(h.MemorySwap != h.Memory, "swap allowed (memory-swap must equal memory)")
	add(h.PidsLimit == nil || *h.PidsLimit <= 0, "no pids limit")
	for mode, v := range map[string]string{"network": h.NetworkMode, "pid": h.PidMode, "ipc": h.IpcMode, "uts": h.UTSMode, "userns": h.UsernsMode, "cgroupns": h.CgroupnsMode} {
		add(v == "host", mode+" namespace is the host's")
	}
	user := strings.SplitN(c.User, ":", 2)[0]
	add(user == "" || user == "0" || user == "root", "runs as root")
	add(c.Labels["tm.run"] == "" || c.Labels["tm.gen"] == "", "missing tm.run / tm.gen labels (exact cleanup)")
	if len(problems) > 0 {
		return fmt.Errorf("dockerproxy: container refused: %s", strings.Join(problems, "; "))
	}
	return nil
}

// checkExec refuses privileged or root exec sessions.
func checkExec(b []byte) error {
	var e struct {
		Privileged bool
		User       string
	}
	if err := json.Unmarshal(b, &e); err != nil {
		return fmt.Errorf("dockerproxy: exec body: %w", err)
	}
	user := strings.SplitN(e.User, ":", 2)[0]
	if e.Privileged || user == "0" || user == "root" {
		return errors.New("dockerproxy: privileged or root exec refused")
	}
	return nil
}

// checkBuild requires network-less builds without build arguments (the trusted recipe has none).
func checkBuild(q url.Values) error {
	if q.Get("networkmode") != "none" {
		return errNetworkMode
	}
	if v := q.Get("buildargs"); v != "" && v != "{}" {
		return errors.New("dockerproxy: build arguments refused")
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}
