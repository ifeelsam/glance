package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDocker is just enough of the Engine API to update a container.
type fakeDocker struct {
	mu         sync.Mutex
	calls      []string
	containers map[string]map[string]any // by name
	images     map[string]string         // ref -> image id
	newImage   string                    // what a pull turns the ref into
	created    map[string]any
	crash      bool // the new container dies at once
	failCreate bool
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	f.calls = append(f.calls, r.Method+" "+path)
	byID := func(key string) (string, map[string]any) {
		for n, c := range f.containers {
			if n == key || c["Id"] == key {
				return n, c
			}
		}
		return "", nil
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case r.Method == "GET" && path == "/containers/json":
		out := []map[string]any{}
		for n, c := range f.containers {
			out = append(out, map[string]any{"Id": c["Id"], "Names": []string{"/" + n}, "Image": c["Config"].(map[string]any)["Image"], "State": "running", "HostConfig": map[string]any{"NetworkMode": c["HostConfig"].(map[string]any)["NetworkMode"]}})
		}
		json.NewEncoder(w).Encode(out)
	case r.Method == "GET" && parts[0] == "containers" && len(parts) == 3:
		if _, c := byID(parts[1]); c != nil {
			json.NewEncoder(w).Encode(c)
			return
		}
		http.NotFound(w, r)
	case r.Method == "GET" && parts[0] == "images":
		ref := strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/json")
		id := f.images[ref]
		if id == "" && strings.HasPrefix(ref, "sha256:") {
			id = ref
		}
		if id == "" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Id": id, "Config": map[string]any{"Env": []string{"PATH=/bin", "VERSION=1"}, "Cmd": []string{"/init"}, "Labels": map[string]string{"maintainer": "x"}}})
	case r.URL.Path == "/images/create":
		ref := r.URL.Query().Get("fromImage") + ":" + r.URL.Query().Get("tag")
		f.images[ref] = f.newImage
		fmt.Fprintln(w, `{"status":"Downloading","id":"a","progressDetail":{"current":5,"total":10}}`)
		fmt.Fprintln(w, `{"status":"Pull complete","id":"a"}`)
	case parts[0] == "containers" && parts[1] == "create":
		if f.failCreate {
			http.Error(w, `{"message":"no"}`, 500)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.created = body
		name := r.URL.Query().Get("name")
		if _, taken := f.containers[name]; taken {
			http.Error(w, `{"message":"name in use"}`, 409)
			return
		}
		f.containers[name] = map[string]any{"Id": "new", "Image": f.newImage, "Config": body, "HostConfig": body["HostConfig"], "State": map[string]any{"Running": false}}
		json.NewEncoder(w).Encode(map[string]string{"Id": "new"})
	case r.Method == "POST" && parts[0] == "containers":
		name, c := byID(parts[1])
		if c == nil {
			http.NotFound(w, r)
			return
		}
		switch parts[2] {
		case "rename":
			delete(f.containers, name)
			f.containers[r.URL.Query().Get("name")] = c
		case "start":
			c["State"] = map[string]any{"Running": !(f.crash && c["Id"] == "new")}
		case "stop":
			c["State"] = map[string]any{"Running": false}
		}
		w.WriteHeader(204)
	case r.Method == "DELETE":
		if name, _ := byID(parts[1]); name != "" {
			delete(f.containers, name)
		}
		w.WriteHeader(204)
	case r.Method == "POST" && parts[0] == "networks":
		w.WriteHeader(200)
	default:
		http.NotFound(w, r)
	}
}

func newFake() *fakeDocker {
	return &fakeDocker{
		images:   map[string]string{"lscr.io/linuxserver/sonarr:latest": "sha256:old"},
		newImage: "sha256:new",
		containers: map[string]map[string]any{"sonarr": {
			"Id": "abcdef1234567890", "Image": "sha256:old",
			"Config": map[string]any{"Image": "lscr.io/linuxserver/sonarr:latest", "Hostname": "abcdef123456",
				"Env": []any{"PATH=/bin", "VERSION=1", "TZ=Asia/Kolkata"}, "Cmd": []any{"/init"},
				"Labels": map[string]any{"maintainer": "x", "com.docker.compose.project": "media"}},
			"HostConfig": map[string]any{"NetworkMode": "media_default", "Binds": []any{"/srv/sonarr:/config"}, "RestartPolicy": map[string]any{"Name": "unless-stopped"}},
			"Mounts": []any{
				map[string]any{"Type": "bind", "Source": "/srv/sonarr", "Destination": "/config"},
				map[string]any{"Type": "volume", "Name": "0123abcd", "Destination": "/cache"},
			},
			"NetworkSettings": map[string]any{"Networks": map[string]any{
				"media_default": map[string]any{"Aliases": []any{"sonarr", "abcdef123456"}, "IPAddress": "172.18.0.5"},
				"proxy":         map[string]any{"Aliases": []any{"sonarr"}},
			}},
			"State": map[string]any{"Running": true},
		}},
	}
}

func TestUpdate(t *testing.T) {
	settle = 10 * time.Millisecond
	f := newFake()
	s := httptest.NewServer(f)
	defer s.Close()
	cfg := Config{Docker: Docker{Read: s.URL, Update: s.URL}}
	var phases []string
	changed, err := update(context.Background(), cfg, "sonarr", func(p string, n float64) { phases = append(phases, fmt.Sprintf("%s %.0f", p, n)) })
	if err != nil || !changed {
		t.Fatal(changed, err, f.calls)
	}
	if !slices.Contains(phases, "Downloading 50") || !slices.Contains(phases, "Downloading 100") {
		t.Error("progress:", phases)
	}
	c := f.created
	env := fmt.Sprint(c["Env"])
	// The new image's own PATH and VERSION must win; the user's TZ must stay.
	if env != "[TZ=Asia/Kolkata]" || c["Cmd"] != nil || c["Hostname"] != nil || c["Image"] != "lscr.io/linuxserver/sonarr:latest" {
		t.Errorf("config carried over wrongly: %v", c)
	}
	if labels := fmt.Sprint(c["Labels"]); labels != "map[com.docker.compose.project:media]" {
		t.Error("labels:", labels)
	}
	host := c["HostConfig"].(map[string]any)
	if fmt.Sprint(host["Binds"]) != "[/srv/sonarr:/config 0123abcd:/cache]" || host["RestartPolicy"] == nil {
		t.Error("an anonymous volume or a setting was lost:", host)
	}
	nets := fmt.Sprint(c["NetworkingConfig"])
	if !strings.Contains(nets, "media_default") || strings.Contains(nets, "abcdef123456") || strings.Contains(nets, "172.18") {
		t.Error("networks:", nets)
	}
	if !slices.Contains(f.calls, "POST /networks/proxy/connect") || !slices.Contains(f.calls, "DELETE /containers/abcdef1234567890") {
		t.Error("calls:", f.calls)
	}
	if _, ok := f.containers["sonarr"]; !ok || len(f.containers) != 1 {
		t.Error("containers after:", f.containers)
	}

	// Nothing new to download: nothing is touched.
	f2 := newFake()
	f2.newImage = "sha256:old"
	s2 := httptest.NewServer(f2)
	defer s2.Close()
	if changed, err := update(context.Background(), Config{Docker: Docker{Read: s2.URL, Update: s2.URL}}, "sonarr", func(string, float64) {}); err != nil || changed || slices.Contains(f2.calls, "POST /containers/abcdef1234567890/stop") {
		t.Fatal("same image:", changed, err, f2.calls)
	}
}

func TestUpdatePutsTheOldOneBack(t *testing.T) {
	settle = 10 * time.Millisecond
	for _, how := range []string{"crash", "create"} {
		f := newFake()
		f.crash, f.failCreate = how == "crash", how == "create"
		s := httptest.NewServer(f)
		_, err := update(context.Background(), Config{Docker: Docker{Read: s.URL, Update: s.URL}}, "sonarr", func(string, float64) {})
		s.Close()
		old := f.containers["sonarr"]
		if err == nil || !strings.Contains(err.Error(), "old container is back") || old == nil || old["Id"] != "abcdef1234567890" || len(f.containers) != 1 {
			t.Fatalf("%s: %v %v", how, err, f.containers)
		}
		if running, _ := old["State"].(map[string]any)["Running"].(bool); !running {
			t.Fatalf("%s: the old container was left stopped", how)
		}
	}
}

func TestUpdateRefuses(t *testing.T) {
	f := newFake()
	f.containers["vpn-client"] = map[string]any{"Id": "zz", "Config": map[string]any{"Image": "x"}, "HostConfig": map[string]any{"NetworkMode": "container:sonarr"}}
	s := httptest.NewServer(f)
	defer s.Close()
	_, err := update(context.Background(), Config{Docker: Docker{Read: s.URL, Update: s.URL}}, "sonarr", func(string, float64) {})
	if err == nil || !strings.Contains(err.Error(), "vpn-client") || slices.Contains(f.calls, "POST /images/create") {
		t.Fatal(err, f.calls)
	}
}

func TestDockerLook(t *testing.T) {
	cfg := Config{Services: []Service{{Name: "My Films", Container: "radarr", Local: "http://10.0.0.1:7878"}}}
	for _, c := range []struct{ name, image, icon, title string }{
		{"radarr", "lscr.io/linuxserver/radarr:latest", "radarr", "My Films"},
		{"immich_machine_learning", "ghcr.io/immich-app/immich-machine-learning:release", "immich", "immich_machine_learning"},
		{"immich_postgres", "ghcr.io/immich-app/postgres:14-vectorchord0.4.3", "postgres", "immich_postgres"},
		{"tunnel", "cloudflare/cloudflared:latest", "cloudflare", "tunnel"},
		{"cache", "valkey/valkey:8-bookworm", "redis", "cache"},
		{"thing", "example/unknown:1", "", "thing"},
	} {
		l, title, _ := dockerLook(cfg, c.name, c.image)
		if !strings.Contains(l.Icon, "/"+c.icon+".") && !(c.icon == "" && l.Icon == "") || title != c.title {
			t.Errorf("%s: %q %q", c.name, l.Icon, title)
		}
	}
}

func TestCPUSince(t *testing.T) {
	const second = uint64(time.Second)
	step := []struct {
		name          string
		total, system uint64
		want          float64
	}{
		{"first reading", 0, 0, -1},
		{"half a core of four, over 5 seconds", 5 * second / 2, 20 * second, 50},
		{"too soon to tell", 5 * second / 2, 22 * second, 50},
		{"two cores", 5*second/2 + 10*second, 40 * second, 200},
		{"the page was closed for an hour", 14 * second, 40*second + 4*3600*second, -1},
		{"restarted, so it counts from zero", second, 41*second + 4*3600*second, -1},
	}
	for _, s := range step {
		if got := cpuSince("cpu-test", s.total, s.system, 4); got != s.want {
			t.Errorf("%s: got %v, want %v", s.name, got, s.want)
		}
	}
	keepSamples([]Box{{ID: "cpu-test", State: "exited"}})
	if _, ok := samples.last["cpu-test"]; ok {
		t.Error("a stopped container's sample is kept")
	}
}

// An update that ends while a check is running must not be marked as waiting
// again by what that check saw before it.
func TestCheckKeepsWhatWasJustUpdated(t *testing.T) {
	inspected := make(chan struct{})
	carryOn := make(chan struct{})
	docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/containers/json":
			io.WriteString(w, `[{"Id":"abc","Image":"me/app:latest"}]`)
		case strings.HasPrefix(r.URL.Path, "/containers/"):
			io.WriteString(w, `{"Image":"sha256:old","Config":{"Image":"me/app:latest"}}`)
		case strings.HasPrefix(r.URL.Path, "/images/"):
			io.WriteString(w, `{"Id":"sha256:old","RepoDigests":["me/app@sha256:1"]}`)
		default: // the registry already has a newer one
			close(inspected)
			<-carryOn
			io.WriteString(w, `{"Descriptor":{"digest":"sha256:2"}}`)
		}
	}))
	defer docker.Close()
	cfg := Config{Docker: Docker{Read: docker.URL}}
	done := make(chan struct{})
	go func() { checkUpdates(cfg); close(done) }()
	<-inspected
	markCurrent(t.Context(), cfg, "app")
	close(carryOn)
	<-done
	checked.Lock()
	defer checked.Unlock()
	if got := checked.result["me/app:latest"]; got != "current" {
		t.Errorf("after the update it is %q, want current", got)
	}
}
