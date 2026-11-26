package dockerproxy

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func hardened() map[string]any {
	return map[string]any{
		"Image": "tm-app:x", "User": "65534:65534",
		"Labels": map[string]any{"tm.run": "job_1", "tm.gen": "1"},
		"HostConfig": map[string]any{
			"ReadonlyRootfs": true, "CapDrop": []any{"ALL"}, "SecurityOpt": []any{"no-new-privileges"},
			"Memory": 536870912, "MemorySwap": 536870912, "PidsLimit": 128, "NetworkMode": "tm-net-job_1-g1",
		},
	}
}

func body(m map[string]any) []byte { b, _ := json.Marshal(m); return b }

func TestPathAllowlist(t *testing.T) {
	allowed := []struct{ method, path string }{
		{"GET", "/_ping"}, {"HEAD", "/_ping"}, {"GET", "/v1.47/version"}, {"GET", "/v1.47/info"},
		{"GET", "/v1.47/containers/json"}, {"GET", "/v1.47/containers/tm-app-x/json"},
		{"POST", "/v1.47/containers/abc/start"}, {"DELETE", "/v1.47/containers/abc"},
		{"GET", "/v1.47/containers/abc/logs"}, {"GET", "/v1.47/containers/abc/stats"},
		{"POST", "/v1.47/containers/abc/exec"}, {"POST", "/v1.47/exec/e1/start"}, {"GET", "/v1.47/exec/e1/json"},
		{"POST", "/v1.47/exec/e1/resize"},
		{"GET", "/v1.47/networks"}, {"GET", "/v1.47/networks/n1"}, {"POST", "/v1.47/networks/n1/connect"},
		{"POST", "/v1.47/networks/n1/disconnect"}, {"DELETE", "/v1.47/networks/n1"},
		{"GET", "/v1.47/images/tm-app:abc/json"}, {"POST", "/v1.47/build"},
	}
	for _, c := range allowed {
		if d := routeAllowed(c.method, c.path); !d {
			t.Errorf("%s %s denied", c.method, c.path)
		}
	}
	denied := []struct{ method, path string }{
		{"GET", "/v1.47/volumes"}, {"POST", "/v1.47/volumes/create"}, {"GET", "/v1.47/swarm"},
		{"GET", "/v1.47/secrets"}, {"POST", "/v1.47/plugins/pull"}, {"POST", "/v1.47/images/create"},
		{"DELETE", "/v1.47/images/tm-app:abc"}, {"POST", "/v1.47/containers/abc/archive"},
		{"PUT", "/v1.47/containers/abc/archive"}, {"POST", "/v1.47/containers/abc/commit"}, {"POST", "/v1.47/commit"},
		{"GET", "/v1.47/containers/abc/export"}, {"POST", "/v1.47/containers/abc/update"},
		{"POST", "/v1.47/system/prune"}, {"POST", "/v1.47/containers/prune"}, {"GET", "/v1.47/events"},
		{"POST", "/v1.47/../volumes/create"}, {"GET", "/v1.47/containers/abc/../../volumes"},
		{"POST", "/session"}, {"POST", "/grpc"}, {"POST", "/v1.47/session"},
	}
	for _, c := range denied {
		if routeAllowed(c.method, c.path) {
			t.Errorf("%s %s allowed", c.method, c.path)
		}
	}
}

func TestContainerCreateRequiresHardening(t *testing.T) {
	if err := checkCreate(body(hardened())); err != nil {
		t.Fatalf("hardened container refused: %v", err)
	}
	muts := map[string]func(m map[string]any){
		"privileged": func(m map[string]any) { m["HostConfig"].(map[string]any)["Privileged"] = true },
		"host bind":  func(m map[string]any) { m["HostConfig"].(map[string]any)["Binds"] = []any{"/:/host"} },
		"mounts": func(m map[string]any) {
			m["HostConfig"].(map[string]any)["Mounts"] = []any{map[string]any{"Source": "/"}}
		},
		"devices": func(m map[string]any) {
			m["HostConfig"].(map[string]any)["Devices"] = []any{map[string]any{"PathOnHost": "/dev/kmsg"}}
		},
		"cap add":         func(m map[string]any) { m["HostConfig"].(map[string]any)["CapAdd"] = []any{"SYS_ADMIN"} },
		"no cap drop":     func(m map[string]any) { delete(m["HostConfig"].(map[string]any), "CapDrop") },
		"writable rootfs": func(m map[string]any) { m["HostConfig"].(map[string]any)["ReadonlyRootfs"] = false },
		"new privileges":  func(m map[string]any) { m["HostConfig"].(map[string]any)["SecurityOpt"] = []any{} },
		"seccomp unconfined": func(m map[string]any) {
			m["HostConfig"].(map[string]any)["SecurityOpt"] = []any{"no-new-privileges", "seccomp=unconfined"}
		},
		"no memory limit": func(m map[string]any) { delete(m["HostConfig"].(map[string]any), "Memory") },
		"swap allowed":    func(m map[string]any) { m["HostConfig"].(map[string]any)["MemorySwap"] = -1 },
		"no pids limit":   func(m map[string]any) { delete(m["HostConfig"].(map[string]any), "PidsLimit") },
		"host network":    func(m map[string]any) { m["HostConfig"].(map[string]any)["NetworkMode"] = "host" },
		"host pid":        func(m map[string]any) { m["HostConfig"].(map[string]any)["PidMode"] = "host" },
		"root user":       func(m map[string]any) { m["User"] = "0" },
		"no user":         func(m map[string]any) { delete(m, "User") },
		"unlabelled":      func(m map[string]any) { delete(m, "Labels") },
	}
	for name, mut := range muts {
		t.Run(name, func(t *testing.T) {
			m := hardened()
			mut(m)
			if err := checkCreate(body(m)); err == nil {
				t.Fatal("weak container accepted")
			}
		})
	}
	if err := checkCreate([]byte("{not json")); err == nil {
		t.Fatal("malformed body accepted")
	}
}

func TestExecAndBuildChecks(t *testing.T) {
	if err := checkExec(body(map[string]any{"Cmd": []any{"/usr/local/bin/runner", "request"}})); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string]map[string]any{
		"privileged": {"Cmd": []any{"sh"}, "Privileged": true},
		"root":       {"Cmd": []any{"sh"}, "User": "root"},
	} {
		if err := checkExec(body(b)); err == nil {
			t.Errorf("%s exec accepted", name)
		}
	}
	ok, _ := url.ParseQuery("t=tm-app:x&networkmode=none&dockerfile=.tm.Dockerfile")
	if err := checkBuild(ok); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"t=x", "networkmode=host", "networkmode=default", "networkmode=none&buildargs=" + url.QueryEscape(`{"x":"y"}`)} {
		v, _ := url.ParseQuery(q)
		if err := checkBuild(v); err == nil {
			t.Errorf("build %q accepted", q)
		}
	}
	if !strings.Contains(errNetworkMode.Error(), "network") {
		t.Fatal("message")
	}
}
