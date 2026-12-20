package main

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

func TestIsLocal(t *testing.T) {
	home := []netip.Addr{netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8:1:2::1")}
	cases := []struct {
		name, peer, cf string
		want           bool
	}{
		{"lan direct", "192.168.1.20", "", true},
		{"v4-mapped lan", "::ffff:192.168.1.20", "", true},
		{"public direct", "198.51.100.1", "", false},
		{"tunnel from home v4", "127.0.0.1", "203.0.113.7", true},
		{"tunnel from home v6 same /64", "::1", "2001:db8:1:2:aaaa::9", true},
		{"tunnel from other v6 /64", "::1", "2001:db8:1:3::9", false},
		{"tunnel from elsewhere", "127.0.0.1", "198.51.100.1", false},
		{"spoofed header from lan", "192.168.1.20", "203.0.113.7", false},
		{"garbage header", "127.0.0.1", "nope", false},
	}
	for _, c := range cases {
		if got := isLocal(netip.MustParseAddr(c.peer), c.cf, home); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestLinks(t *testing.T) {
	s := []Service{
		{Name: "Immich", Local: "http://10.0.0.1:1", Public: "https://a.example.com"},
		{Name: "B", Local: "http://10.0.0.1:2"},
		{Name: "C", Public: "https://c.example.com"},
		{Name: "Immich"},
	}
	away := links(s, false, map[string]bool{"immich": true})
	if len(away) != 4 || away[0].URL != "https://a.example.com" || away[1].URL != "" {
		t.Fatalf("away: %+v", away)
	}
	if away[0].Live != "immich" || away[1].Live != "" || away[3].Live != "" {
		t.Fatalf("live tiles: %+v", away)
	}
	at := links(s, true, nil)
	if at[0].URL != "http://10.0.0.1:1" || at[2].URL != "https://c.example.com" || at[0].Live != "" {
		t.Fatalf("home: %+v", at)
	}
}

func TestExampleConfig(t *testing.T) {
	if _, err := loadConfig("config.example.json"); err != nil {
		t.Fatal(err)
	}
}

func TestLookAndStatic(t *testing.T) {
	if l := lookFor(Service{Name: "Open WebUI"}); !strings.HasPrefix(l.Icon, "/static/icons/open-webui.svg?v=") {
		t.Error("bundled icon by name:", l.Icon)
	}
	if l := lookFor(Service{Name: "Requests", Icon: "jellyseerr"}); !strings.Contains(l.Icon, "jellyseerr") {
		t.Error("bundled icon by field:", l.Icon)
	}
	if l := lookFor(Service{Name: "zigbee"}); l.Icon != "" || l.Initial != "Z" || l.Brand == "" {
		t.Errorf("fallback: %+v", l)
	}
	get := func(path string) int {
		w := httptest.NewRecorder()
		staticHandler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code
	}
	for path, want := range map[string]int{"/static/app.css": 200, "/static/logo.svg": 200, "/static/": 404, "/static/icons/": 404, "/static/../main.go": 404} {
		if got := get(path); got != want && !(want == 404 && got >= 300) {
			t.Errorf("%s: %d", path, got)
		}
	}
}

var nowhere = &atomic.Pointer[[]netip.Addr]{}

func get(h http.HandlerFunc, path, peer, cookie string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = peer
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "net", Value: cookie})
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func TestPages(t *testing.T) {
	page := handler("config.example.json", nowhere, newMonitor(""))
	const lan, out = "192.168.1.20:1", "198.51.100.1:1"
	w := get(page, "/", lan, "")
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(body, "ZgotmplZ") || !strings.Contains(body, `href="http://192.168.1.10:8096"`) || strings.Contains(body, "Only at home") {
		t.Fatalf("home: %d %s", w.Code, body)
	}
	body = get(page, "/", out, "").Body.String()
	if strings.Contains(body, `href="http://192.168.1.10`) || !strings.Contains(body, "Only at home") {
		t.Fatalf("away: %s", body)
	}
	// Every file a page asks for must exist, or it 404s on each load.
	for _, name := range []string{"index.html", "listening.html", "ui.html", "containers.html", "message.html", "static/app.css", "static/listening.css"} {
		b, err := files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`asset "([^"]+)"|/static/([\w./-]+)|url\("([^"]+)"\)`).FindAllStringSubmatch(string(b), -1) {
			if _, err := files.ReadFile("static/" + m[1] + m[2] + m[3]); err != nil {
				t.Errorf("%s asks for a missing file: %v", name, err)
			}
		}
	}
}

func TestPin(t *testing.T) {
	page := handler("config.example.json", nowhere, newMonitor(""))
	w := get(page, "/?net=public", "192.168.1.20:1", "")
	if w.Code != 303 || w.Header().Get("Location") != "/" || !strings.HasPrefix(w.Header().Get("Set-Cookie"), "net=public;") {
		t.Fatal(w.Code, w.Header())
	}
	if w := get(page, "/?net=auto", "192.168.1.20:1", "public"); !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatal("auto must clear the cookie", w.Header())
	}
	for _, c := range []struct{ peer, cookie, want string }{
		{"192.168.1.20:1", "", "true"}, {"192.168.1.20:1", "public", "false"},
		{"198.51.100.1:1", "", "false"}, {"198.51.100.1:1", "local", "true"}, {"198.51.100.1:1", "junk", "false"},
	} {
		if got := get(netHandler(nowhere), "/net", c.peer, c.cookie).Body.String(); !strings.Contains(got, c.want) {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestListeningPage(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	write := func(key string) {
		body := `{"title":"t","widgets":{"audiobookshelf":{"url":"http://x","key":"` + key + `"}},"services":[{"name":"Audiobookshelf","local":"http://10.0.0.1:1","public":"https://books.example.com"}]}`
		if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("")
	if w := get(listeningPage(config, nowhere), "/listening", "10.0.0.2:1", ""); w.Code != 404 {
		t.Fatal("no key:", w.Code)
	}
	write("secret-key")
	w := get(listeningPage(config, nowhere), "/listening", "198.51.100.1:1", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `href="https://books.example.com"`) || strings.Contains(w.Body.String(), "secret-key") {
		t.Fatal(w.Code, w.Body)
	}
}
