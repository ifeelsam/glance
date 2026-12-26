package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnsplash(t *testing.T) {
	var asked atomic.Int32
	var mu sync.Mutex
	var downloads []string
	var queries []string
	var s *httptest.Server
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Client-ID secret-key" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/photos/random") {
			n := asked.Add(1)
			queries = append(queries, r.URL.Query().Get("query")+"|"+r.URL.Query().Get("orientation"))
			id := string(rune('a' + n - 1))
			w.Write([]byte(`{"id":"` + id + `","color":"#223344","urls":{"regular":"https://images.unsplash.com/photo-` + id + `?w=1080"},
				"links":{"html":"https://unsplash.com/photos/` + id + `","download_location":"` + s.URL + `/photos/` + id + `/download"},
				"user":{"name":"Ada Lens","links":{"html":"https://unsplash.com/@ada"}}}`))
			return
		}
		downloads = append(downloads, r.URL.Path)
		w.Write([]byte(`{}`))
	}))
	defer s.Close()
	oldAPI, oldNow := unsplashAPI, unsplashNow
	unsplashAPI = s.URL
	clock := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	unsplashNow = func() time.Time { return clock }
	defer func() { unsplashAPI, unsplashNow = oldAPI, oldNow }()

	config := filepath.Join(t.TempDir(), "config.json")
	setKey := func(key string) {
		if err := os.WriteFile(config, []byte(`{"title":"t","widgets":{"unsplash":{"key":"`+key+`"}}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	get := func(target string) (int, string) {
		w := httptest.NewRecorder()
		unsplashHandler(config)(w, httptest.NewRequest("GET", target, nil))
		return w.Code, w.Body.String()
	}

	setKey("")
	if code, _ := get("/bg/unsplash"); code != 404 {
		t.Fatal("off without a key:", code)
	}
	setKey("secret-key")
	code, body := get("/bg/unsplash?query=mountains")
	if code != 200 || !strings.Contains(body, `"name":"Ada Lens"`) || !strings.Contains(body, "utm_source=glance") || !strings.Contains(body, "images.unsplash.com/photo-a") {
		t.Fatal(code, body)
	}
	if strings.Contains(body, "secret-key") {
		t.Fatal("the key must never reach the browser")
	}
	if queries[0] != "mountains|landscape" {
		t.Errorf("asked %q", queries[0])
	}
	// The same photo all day, however often the page is opened.
	get("/bg/unsplash?query=mountains")
	get("/bg/unsplash?query=mountains")
	if asked.Load() != 1 {
		t.Fatalf("asked Unsplash %d times for one topic and one day", asked.Load())
	}
	// "Show another" is held back for a few seconds, then allowed.
	get("/bg/unsplash?query=mountains&new=1")
	if asked.Load() != 1 {
		t.Error("asking for another straight away must not hit Unsplash again")
	}
	clock = clock.Add(10 * time.Second)
	if _, body := get("/bg/unsplash?query=mountains&new=1"); !strings.Contains(body, "photo-b") || asked.Load() != 2 {
		t.Errorf("another photo: %d %s", asked.Load(), body)
	}
	// Each topic has its own.
	get("/bg/unsplash?query=city")
	if asked.Load() != 3 {
		t.Error("a new topic needs its own photo")
	}
	// A new day, a new photo.
	clock = clock.Add(24 * time.Hour)
	if _, body := get("/bg/unsplash?query=city"); !strings.Contains(body, "photo-d") {
		t.Error("tomorrow is another photo:", body)
	}
	// Each shown photo is counted with Unsplash, and only at Unsplash.
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	if len(downloads) != 4 || downloads[0] != "/photos/a/download" {
		t.Errorf("downloads %v", downloads)
	}
	mu.Unlock()
	// A wrong key is an error the page can explain, and still not the key.
	setKey("wrong")
	clock = clock.Add(24 * time.Hour)
	if code, body := get("/bg/unsplash?query=fresh"); code != http.StatusBadGateway || strings.Contains(body, "wrong") {
		t.Error(code, body)
	}
	// If Unsplash fails later in the day, today's picture stays.
	setKey("secret-key")
	get("/bg/unsplash?query=keep")
	setKey("wrong")
	clock = clock.Add(time.Minute)
	if code, body := get("/bg/unsplash?query=keep&new=1"); code != 200 || body == "" {
		t.Error("keep today's photo when Unsplash says no:", code, body)
	}
	// The credit is on by default and off only when the config says so.
	for body, want := range map[string]string{
		`{"title":"t","widgets":{"unsplash":{"key":"secret-key"}}}`:                `"credit":true`,
		`{"title":"t","widgets":{"unsplash":{"key":"secret-key","credit":true}}}`:  `"credit":true`,
		`{"title":"t","widgets":{"unsplash":{"key":"secret-key","credit":false}}}`: `"credit":false`,
	} {
		if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, got := get("/bg/unsplash?query=keep"); !strings.Contains(got, want) {
			t.Errorf("%s: wanted %s in %s", body, want, got)
		}
	}
	for in, want := range map[string]string{"https://unsplash.com/@a": "https://unsplash.com/@a?u=1", "https://unsplash.com/p?x=2": "https://unsplash.com/p?x=2&u=1", "https://evil.example/x": "https://unsplash.com/?u=1", "": "https://unsplash.com/?u=1"} {
		if got := withUTM(in, "u=1"); got != want {
			t.Errorf("withUTM(%q) = %q, want %q", in, got, want)
		}
	}
}
