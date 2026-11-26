package dockerproxy

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFilterForwardsAllowedAndRefusesTheRest(t *testing.T) {
	var gotBody []byte
	daemon := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	})
	srv := httptest.NewServer(Filter(daemon, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer srv.Close()

	post := func(path string, b []byte) (*http.Response, map[string]string) {
		resp, err := http.Post(srv.URL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp, m
	}
	good := body(hardened())
	if resp, _ := post("/v1.53/containers/create?name=tm-app-x", good); resp.StatusCode != 201 || !bytes.Equal(gotBody, good) {
		t.Fatalf("hardened create = %d, body forwarded intact: %v", resp.StatusCode, bytes.Equal(gotBody, good))
	}
	weak := hardened()
	weak["HostConfig"].(map[string]any)["Privileged"] = true
	gotBody = nil
	resp, m := post("/v1.53/containers/create", body(weak))
	if resp.StatusCode != 403 || m["message"] == "" || gotBody != nil {
		t.Fatalf("privileged create = %d %v (reached daemon: %v)", resp.StatusCode, m, gotBody != nil)
	}
	if resp, _ := post("/v1.53/volumes/create", []byte(`{}`)); resp.StatusCode != 403 {
		t.Fatalf("volumes = %d", resp.StatusCode)
	}
	if resp, _ := post("/v1.53/build?networkmode=default", nil); resp.StatusCode != 403 {
		t.Fatalf("networked build = %d", resp.StatusCode)
	}
	if resp, _ := post("/v1.53/build?networkmode=none&t=tm-app:x", []byte("tar")); resp.StatusCode != 201 {
		t.Fatalf("network-less build = %d", resp.StatusCode)
	}
}
