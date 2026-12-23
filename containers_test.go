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
		if r.Method == "POST" {
			calls = append(calls, r.Method+" "+r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		switch r.URL.Path {
		case "/containers/jellyfin/json", "/containers/unlisted/json":
			w.Write([]byte(`{"Config":{"Image":"jellyfin/jellyfin"},"State":{"Status":"running"}}`))
		case "/containers/homelab-docker-control/json":
			w.Write([]byte(`{"Config":{"Image":"tecnativa/docker-socket-proxy"}}`))
		case "/containers/json":
			w.Write([]byte(`[{"Id":"1","Names":["/jellyfin"],"State":"running","Status":"Up 1 day"}]`))
		case "/containers/jellyfin/logs":
			w.Write([]byte("hello"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer docker.Close()

	config := filepath.Join(t.TempDir(), "config.json")
	body := `{"title":"t","services":[{"name":"Jellyfin","group":"g","local":"","public":"","container":"jellyfin"}],
	 "docker":{"read":"` + docker.URL + `","control":"` + docker.URL + `"}}`
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	started := 0
	g := testGate(t, config)
	containerRoutes(mux, g, func() { started++ }, newMonitor(""))
	ok := pairForTest(g.keys, "Laptop")

	do := func(method, path, cookie string, headers map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://192.168.1.38:7070"+path, nil)
		r.RemoteAddr = "192.168.1.20:5000"
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "glance-device", Value: cookie})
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

	const stop = "/containers/jellyfin/stop"
	refused := []struct {
		name, path, cookie string
		headers            map[string]string
		want               int
	}{
		{"not paired", stop, "", nil, 401},
		{"made-up cookie", stop, "abc.def", nil, 401},
		{"right ID, wrong token", stop, ok[:strings.Index(ok, ".")] + ".AAAA", nil, 401},
		{"away, through the tunnel", stop, ok, map[string]string{"CF-Connecting-IP": "203.0.113.7", "Peer": "127.0.0.1:1"}, 403},
		{"away, internet peer", stop, ok, map[string]string{"Peer": "198.51.100.1:1"}, 403},
		{"cross origin", stop, ok, map[string]string{"Origin": "http://evil.example.com"}, 403},
		{"cross site fetch", stop, ok, map[string]string{"Sec-Fetch-Site": "cross-site"}, 403},
		{"missing container", "/containers/missing/stop", ok, nil, 404},
		{"glance's own proxy", "/containers/homelab-docker-control/stop", ok, nil, 404},
		{"odd name", "/containers/..%2fx/stop", ok, nil, 404},
		{"unlisted action", "/containers/jellyfin/kill", ok, nil, 404},
		{"api not paired", "/api/containers/jellyfin/restart", "", nil, 401},
		{"api tunnel", "/api/containers/jellyfin/restart", ok, map[string]string{"CF-Connecting-IP": "203.0.113.7", "Peer": "127.0.0.1:1"}, 403},
		{"api missing", "/api/containers/missing/restart", ok, nil, 404},
		{"update without its proxy", "/api/containers/jellyfin/update", ok, nil, 403},
		{"api cross origin", "/api/containers/jellyfin/restart", ok, map[string]string{"Origin": "http://evil.example.com"}, 403},
	}
	for _, c := range refused {
		if w := do("POST", c.path, c.cookie, c.headers); w.Code != c.want {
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
	for path, want := range map[string]int{"/api/containers/missing/logs": 404, "/api/containers/jellyfin/logs": 200} {
		if w := do("GET", path, ok, nil); w.Code != want {
			t.Errorf("%s: %d", path, w.Code)
		}
		if w := do("GET", path, "", nil); w.Code != 401 {
			t.Errorf("%s when not paired: %d", path, w.Code)
		}
	}
	named := httptest.NewRequest("GET", "http://myserver:7070/", nil)
	named.RemoteAddr = "192.168.1.20:1"
	if directLAN(named, nil) || !directLAN(named, []string{"MyServer"}) {
		t.Error("hostnames must be refused unless listed")
	}
	// Containers the config does not list can be controlled too.
	calls = nil
	if w := do("POST", "/api/containers/unlisted/restart", ok, nil); w.Code != 204 || len(calls) != 2 {
		t.Fatalf("unlisted: %d %v", w.Code, calls)
	}
	// The list needs no pairing at home, and away from it only a paired device sees it.
	w := do("GET", "/api/control", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"title":"Jellyfin"`) || !strings.Contains(w.Body.String(), `"icon":"/static/icons/jellyfin.svg`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	away := map[string]string{"CF-Connecting-IP": "203.0.113.7", "Peer": "127.0.0.1:1"}
	if w := do("GET", "/api/control", "", away); w.Code != 401 {
		t.Fatalf("list through the tunnel: %d", w.Code)
	}
	if w := do("GET", "/api/control", ok, away); w.Code != 200 {
		t.Fatalf("list on a paired device away: %d", w.Code)
	}
	if w := do("GET", "/api/control", "", map[string]string{"Host": "evil.example.com"}); w.Code != 401 {
		t.Fatalf("list by a rebound name: %d", w.Code)
	}
	if w := do("GET", "/containers", "", nil); w.Code != 301 || w.Header().Get("Location") != "/control" {
		t.Fatalf("old page: %d", w.Code)
	}
}
