package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContainerControls(t *testing.T) {
	var calls []string
	docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Method == "POST" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Write([]byte(`[{"Names":["/jellyfin"],"State":"running","Status":"Up 1 day"},{"Names":["/secret"],"State":"running"}]`))
	}))
	defer docker.Close()

	config := filepath.Join(t.TempDir(), "config.json")
	body := `{"title":"t","services":[{"name":"Jellyfin","group":"g","local":"","public":"","container":"jellyfin"}],
	 "docker":{"read":"` + docker.URL + `","control":"` + docker.URL + `","password":"correct-horse"}}`
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	started := 0
	containerRoutes(mux, config, func() { started++ })

	do := func(method, path, password string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://192.168.1.38:7070"+path, nil)
		r.RemoteAddr = "192.168.1.20:5000"
		if password != "" {
			r.SetBasicAuth("me", password)
		}
		for k, v := range headers {
			if k == "Host" {
				r.Host = v
			} else if k == "Peer" {
				r.RemoteAddr = v
			} else {
				r.Header.Set(k, v)
			}
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	const ok, stop = "correct-horse", "/containers/jellyfin/stop"
	refused := []struct {
		name, path, password string
		headers              map[string]string
		want                 int
	}{
		{"no password", stop, "", nil, 401},
		{"wrong password", stop, "nope", nil, 401},
		{"tunnel", stop, ok, map[string]string{"CF-Connecting-IP": "203.0.113.7", "Peer": "127.0.0.1:1"}, 403},
		{"proxy", stop, ok, map[string]string{"X-Forwarded-For": "203.0.113.7"}, 403},
		{"internet peer", stop, ok, map[string]string{"Peer": "198.51.100.1:1"}, 403},
		{"dns rebinding", stop, ok, map[string]string{"Host": "evil.example.com"}, 403},
		{"cross origin", stop, ok, map[string]string{"Origin": "http://evil.example.com"}, 403},
		{"unlisted container", "/containers/secret/stop", ok, nil, 404},
		{"unlisted action", "/containers/jellyfin/kill", ok, nil, 404},
		{"api no password", "/api/containers/jellyfin/restart", "", nil, 401},
		{"api tunnel", "/api/containers/jellyfin/restart", ok, map[string]string{"CF-Connecting-IP": "203.0.113.7", "Peer": "127.0.0.1:1"}, 403},
		{"api unlisted", "/api/containers/secret/restart", ok, nil, 404},
		{"api cross origin", "/api/containers/jellyfin/restart", ok, map[string]string{"Origin": "http://evil.example.com"}, 403},
	}
	for _, c := range refused {
		if w := do("POST", c.path, c.password, c.headers); w.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, w.Code, c.want)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("refused requests reached docker: %v", calls)
	}

	if w := do("POST", stop, ok, map[string]string{"Origin": "http://192.168.1.38:7070"}); w.Code != 303 {
		t.Fatalf("stop: %d %s", w.Code, w.Body)
	}
	if len(calls) != 1 || calls[0] != "POST "+stop || started != 0 {
		t.Fatalf("calls: %v, started %d", calls, started)
	}
	calls = nil
	if w := do("POST", "/api/containers/jellyfin/restart", ok, nil); w.Code != 204 || strings.Join(calls, ",") != "POST /containers/jellyfin/stop,POST /containers/jellyfin/start" {
		t.Fatalf("restart: %d %v", w.Code, calls)
	}
	if started != 1 {
		t.Fatal("a restart must prompt an early check")
	}
	for path, want := range map[string]int{"/api/containers/secret/logs": 404, "/api/containers/jellyfin/logs": 200} {
		if w := do("GET", path, ok, nil); w.Code != want {
			t.Errorf("%s: %d", path, w.Code)
		}
		if w := do("GET", path, "", nil); w.Code != 401 {
			t.Errorf("%s without password: %d", path, w.Code)
		}
	}
	named := httptest.NewRequest("GET", "http://myserver:7070/", nil)
	named.RemoteAddr = "192.168.1.20:1"
	if directLAN(named, nil) || !directLAN(named, []string{"MyServer"}) {
		t.Error("hostnames must be refused unless listed")
	}
	w := do("GET", "/containers", ok, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Up 1 day") || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
}
