package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMonitor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	m := newMonitor(path)
	at := time.Unix(1_800_000_000, 0)
	step := func(up bool, minutes int) []string {
		return m.observe([]Status{{Name: "A", Up: up, MS: 5}}, at.Add(time.Duration(minutes)*time.Minute))
	}
	if n := step(true, 0); len(n) != 0 {
		t.Fatal("first sight is not news", n)
	}
	if n := step(false, 1); len(n) != 0 || !m.latest[0].Up {
		t.Fatal("one failure must not count", n)
	}
	if n := step(false, 2); len(n) != 1 || !strings.Contains(n[0], "A is down") {
		t.Fatal(n)
	}
	if n := step(false, 3); len(n) != 0 {
		t.Fatal("told twice", n)
	}
	if n := step(true, 12); len(n) != 1 || !strings.Contains(n[0], "back after 10m") {
		t.Fatal(n)
	}
	got := m.statuses(canceled())[0]
	if got.Day != 40 || got.Bars[slotCount-1] < 0 || got.Bars[0] != -1 || len(m.events()) != 2 || !m.events()[0].Up {
		t.Fatalf("%+v %+v", got, m.events())
	}
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	again := newMonitor(path)
	if len(again.events()) != 2 || !again.state.Services["A"].Up {
		t.Fatal("history lost on restart")
	}
	again.observe(nil, at)
	if len(again.state.Services) != 0 {
		t.Fatal("removed service kept")
	}
	// old periods fall away
	list := addTally(nil, 1, true, 2)
	list = addTally(addTally(list, 2, false, 2), 3, false, 2)
	if len(list) != 2 || share(list) != 0 || share(nil) != -1 {
		t.Fatal(list)
	}
	if len(m.limit("d", 91, 90, 85, "full")) != 1 || len(m.limit("d", 95, 90, 85, "full")) != 0 || len(m.limit("d", 88, 90, 85, "full")) != 0 {
		t.Fatal("alert should fire once")
	}
	m.limit("d", 80, 90, 85, "full")
	if len(m.limit("d", 92, 90, 85, "full")) != 1 {
		t.Fatal("alert should re-arm")
	}
}

func TestPublicLink(t *testing.T) {
	m := newMonitor("")
	at := time.Unix(1_800_000_000, 0)
	step := func(up bool, public string) (string, []string) {
		at = at.Add(time.Minute)
		news := m.observe([]Status{{Name: "A", Up: up, Public: public}}, at)
		return m.last()[0].Public, news
	}
	// A router that cannot reach its own public address is not an outage.
	for range 3 {
		if s, n := step(true, "down"); s != "unseen" || len(n) != 0 {
			t.Fatal(s, n)
		}
	}
	if s, n := step(true, "up"); s != "up" || len(n) != 0 {
		t.Fatal(s, n)
	}
	if s, n := step(true, "down"); s != "up" || len(n) != 0 {
		t.Fatal("one failure must not count", s, n)
	}
	if s, n := step(true, "down"); s != "down" || len(n) != 1 || !strings.Contains(n[0], "public link is down") {
		t.Fatal(s, n)
	}
	if s, n := step(true, "down"); s != "down" || len(n) != 0 {
		t.Fatal("told twice", s, n)
	}
	if s, n := step(true, "up"); s != "up" || len(n) != 1 || !strings.Contains(n[0], "again") {
		t.Fatal(s, n)
	}
	// While the app itself is down, its link is not news.
	step(false, "down")
	if s, n := step(false, "down"); s != "up" || len(n) != 1 || !strings.Contains(n[0], "A is down") {
		t.Fatal(s, n)
	}
	if s, _ := step(true, ""); s != "" {
		t.Fatal("link removed from the config", s)
	}
}

// After a restart the page should not wait for the next round, and an app that is
// still starting must not be reported.
func TestEarlyLook(t *testing.T) {
	var up atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !up.Load() {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer s.Close()
	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, []byte(`{"title":"t","services":[{"name":"A","local":"`+s.URL+`"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newMonitor("")
	m.observe([]Status{{Name: "A"}}, time.Now())
	if m.recovered(context.Background(), []Service{{Name: "A", Local: s.URL}}) {
		t.Fatal("still down")
	}
	m.expect()
	m.expect() // must not block
	time.AfterFunc(500*time.Millisecond, func() { up.Store(true) })
	start := time.Now()
	m.wait(config, time.Minute)
	if took := time.Since(start); took > 10*time.Second {
		t.Fatal("waited for the whole round:", took)
	}
	if len(m.events()) != 0 {
		t.Fatal("early looks must not record anything", m.events())
	}
}

func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestNotify(t *testing.T) {
	var title, body string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		title, body = r.Header.Get("Title"), string(b)
	}))
	defer s.Close()
	if err := notify(context.Background(), s.URL+"/topic", "Home", "down"); err != nil || title != "Home" || body != "down" {
		t.Fatal(err, title, body)
	}
	err := notify(context.Background(), "http://127.0.0.1:1/secret-topic", "Home", "x")
	if err == nil || strings.Contains(err.Error(), "secret-topic") {
		t.Fatal("error must not reveal the URL:", err)
	}
}

func TestCompare(t *testing.T) {
	mk := func(name, ip string, ports ...int) (c dockerContainer) {
		c.Names = []string{"/" + name}
		for _, p := range ports {
			c.Ports = append(c.Ports, struct {
				IP         string
				PublicPort int
				Type       string
			}{ip, p, "tcp"})
		}
		return c
	}
	got := compare(
		[]Service{
			{Name: "Wrong", Local: "http://myserver:3000/x", Container: "webui"},
			{Name: "Right", Local: "http://myserver:8096", Container: "jelly"},
			{Name: "HostNet", Local: "http://myserver:1", Container: "host"},
		},
		[]dockerContainer{mk("webui", "0.0.0.0", 8085), mk("jelly", "0.0.0.0", 8096, 8920), mk("host", ""), mk("new", "0.0.0.0", 9000), mk("private", "127.0.0.1", 2375), mk("homelab-docker-read", "0.0.0.0", 7), mk("nextcloud-aio-apache", "0.0.0.0", 11000), mk("nextcloud-aio-mastercontainer", "0.0.0.0", 8080)},
	)
	if len(got.Mismatches) != 1 || got.Mismatches[0].Suggested[0] != "http://myserver:8085/x" {
		t.Fatalf("%+v", got.Mismatches)
	}
	names := []string{}
	for _, f := range got.Found {
		names = append(names, f.Container)
	}
	if strings.Join(names, " ") != "new nextcloud-aio-apache nextcloud-aio-mastercontainer" {
		t.Fatalf("%v", names)
	}
}

func TestIgnoredNotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	m := newMonitor(path)
	if m.ignoring("flaresolverr") {
		t.Fatal("nothing is hidden at first")
	}
	if err := m.ignore("flaresolverr", true); err != nil {
		t.Fatal(err)
	}
	if !newMonitor(path).ignoring("flaresolverr") {
		t.Error("a hidden note must stay hidden after a restart")
	}
	for _, bad := range []string{"", "../etc", "a b", strings.Repeat("a", 200)} {
		if m.ignore(bad, true) == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	m.ignore("flaresolverr", false)
	if newMonitor(path).ignoring("flaresolverr") {
		t.Error("showing it again must stick")
	}

	// The button works from the home network, through the real route, and only by POST.
	config := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(config, []byte(`{"title":"t","docker":{"read":"http://127.0.0.1:1"}}`), 0o600)
	mux := http.NewServeMux()
	containerRoutes(mux, testGate(t, config), func() {}, m)
	post := func(body string) int {
		r := httptest.NewRequest("POST", "/api/setup/ignore", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.RemoteAddr, r.Host = "192.168.1.20:5555", "192.168.1.5:7070"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if code := post("name=flaresolverr&ignore=1"); code != http.StatusNoContent || !m.ignoring("flaresolverr") {
		t.Fatalf("hide: %d", code)
	}
	if code := post("name=flaresolverr&ignore=0"); code != http.StatusNoContent || m.ignoring("flaresolverr") {
		t.Fatalf("show again: %d", code)
	}
	if code := post("name=..%2Fx"); code != http.StatusBadRequest {
		t.Errorf("bad name: %d", code)
	}
	// Someone away from home cannot press it.
	r := httptest.NewRequest("POST", "/api/setup/ignore", strings.NewReader("name=flaresolverr"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.RemoteAddr, r.Host = "203.0.113.9:5555", "192.168.1.5:7070"
	if w := httptest.NewRecorder(); func() int { mux.ServeHTTP(w, r); return w.Code }() == http.StatusNoContent {
		t.Error("only the home network may hide a note")
	}
}

func TestPlainLogs(t *testing.T) {
	frame := func(s string) string { return "\x01\x00\x00\x00\x00\x00\x00" + string(rune(len(s))) + s }
	if got := plainLogs([]byte(frame("one\n") + frame("\x1b[31mtwo\x1b[0m\n"))); got != "one\ntwo\n" {
		t.Fatalf("%q", got)
	}
	if got := plainLogs([]byte("tty line\n")); got != "tty line\n" {
		t.Fatalf("%q", got)
	}
}

func TestAddToPage(t *testing.T) {
	t.Cleanup(func() { extra.Store(nil) })
	docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"Names":["/jellyfin"],"Ports":[{"IP":"0.0.0.0","PublicPort":8096,"Type":"tcp"}]},
			{"Names":["/open-webui"],"Ports":[{"IP":"0.0.0.0","PublicPort":3000,"Type":"tcp"}]},
			{"Names":["/quiet"],"Ports":[]}]`))
	}))
	defer docker.Close()
	state := filepath.Join(t.TempDir(), "state.json")
	m := newMonitor(state)
	config := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(config, []byte(`{"title":"t","docker":{"read":"`+docker.URL+`"},"services":[{"name":"Jellyfin","group":"Media","local":"http://192.168.1.10:8096","container":"jellyfin"}]}`), 0o600)
	g := testGate(t, config)
	mux := http.NewServeMux()
	containerRoutes(mux, g, func() {}, m)
	cookie := pairForTest(g.keys, "Laptop")
	post := func(path, body, with string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.RemoteAddr, r.Host = "192.168.1.20:5555", "192.168.1.5:7070"
		if with != "" {
			r.AddCookie(&http.Cookie{Name: "glance-device", Value: with})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	services := func() []Service { c, _ := loadConfig(config); return c.Services }

	if code := post("/api/setup/add", "container=open-webui", ""); code != http.StatusUnauthorized || len(services()) != 1 {
		t.Fatalf("an unpaired device must not add: %d", code)
	}
	// The address comes from Docker, never from the request.
	if code := post("/api/setup/add", "container=open-webui&local=http://evil.example&name=x", cookie); code != http.StatusNoContent {
		t.Fatalf("add: %d", code)
	}
	got := services()
	if len(got) != 2 || got[1].Name != "Open Webui" || got[1].Local != "http://192.168.1.10:3000" || got[1].Container != "open-webui" || !got[1].Added || got[0].Added {
		t.Fatalf("%+v", got)
	}
	for _, c := range []string{"open-webui", "jellyfin", "quiet", "nothing", ""} {
		if code := post("/api/setup/add", "container="+c, cookie); code != http.StatusNotFound {
			t.Errorf("%q should not be added: %d", c, code)
		}
	}
	if len(services()) != 2 {
		t.Error("nothing else should have been added")
	}
	if found, _ := setupCheck(mustLoad(t, config), m)(context.Background()); len(found.(Setup).Found) != 0 {
		t.Errorf("the note should be gone once added: %+v", found)
	}

	// It survives a restart, and can be taken back without touching the config file.
	extra.Store(nil)
	newMonitor(state)
	if len(services()) != 2 {
		t.Fatal("an added service must survive a restart")
	}
	if code := post("/api/setup/remove", "container=open-webui", ""); code != http.StatusUnauthorized {
		t.Errorf("an unpaired device must not remove: %d", code)
	}
	if code := post("/api/setup/remove", "container=jellyfin", cookie); code != http.StatusNoContent || len(services()) != 2 {
		t.Errorf("a service from the config file cannot be removed here: %d", code)
	}
	if code := post("/api/setup/remove", "container=open-webui", cookie); code != http.StatusNoContent || len(services()) != 1 {
		t.Errorf("remove: %d %+v", code, services())
	}
	if b, _ := os.ReadFile(config); !strings.Contains(string(b), "Jellyfin") || strings.Contains(string(b), "open-webui") {
		t.Error("the config file must never be rewritten")
	}
}

func mustLoad(t *testing.T, path string) Config {
	t.Helper()
	c, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
