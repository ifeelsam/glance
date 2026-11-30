package main

import (
	"net/http/httptest"
	"net/netip"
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

func TestGroups(t *testing.T) {
	s := []Service{
		{Name: "A", Group: "x", Local: "http://10.0.0.1:1", Public: "https://a.example.com"},
		{Name: "B", Group: "y", Local: "http://10.0.0.1:2"},
		{Name: "C", Group: "x", Public: "https://c.example.com"},
	}
	away := groups(s, false)
	if len(away) != 2 || len(away[0].Links) != 2 || away[1].Links[0].URL != "" {
		t.Fatalf("away: %+v", away)
	}
	at := groups(s, true)
	if at[0].Links[0].Host != "10.0.0.1:1" || at[0].Links[1].URL != "https://c.example.com" {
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

func TestPageRenders(t *testing.T) {
	w := httptest.NewRecorder()
	handler("config.example.json", &atomic.Pointer[[]netip.Addr]{})(w, httptest.NewRequest("GET", "/", nil))
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(body, "ZgotmplZ") || !strings.Contains(body, "--brand: #8b6cf0") {
		t.Fatalf("%d %s", w.Code, body)
	}
}
