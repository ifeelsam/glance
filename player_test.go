package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type absLog struct{ calls []string }

func fakeAudiobookshelf(t *testing.T, log *absLog) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		log.calls = append(log.calls, r.Method+" "+r.URL.Path+" "+string(body))
		switch {
		case r.URL.Path == "/api/items/book1/play":
			w.Write([]byte(`{"id":"sess1","displayTitle":"T","displayAuthor":"A","duration":100,"currentTime":42,"chapters":[{"start":0,"end":50,"title":"One"}],
				"audioTracks":[{"duration":60,"startOffset":0,"contentUrl":"/api/items/book1/file/11","mimeType":"audio/mp4"},{"duration":40,"startOffset":60,"contentUrl":"/api/items/book1/file/12","mimeType":"bad mime"}]}`))
		case r.URL.Path == "/api/items/hls/play":
			w.Write([]byte(`{"id":"sess2","duration":1,"audioTracks":[{"contentUrl":"/hls/sess2/output.m3u8"}]}`))
		case strings.HasPrefix(r.URL.Path, "/api/items/book1/file/"):
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Type", "text/html") // must be replaced
			if rng := r.Header.Get("Range"); rng != "" {
				w.Header().Set("Content-Range", "bytes 0-3/10")
				w.WriteHeader(http.StatusPartialContent)
				w.Write([]byte("0123"))
				return
			}
			w.Write([]byte("0123456789"))
		default:
			w.Write([]byte("{}"))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestPlayer(t *testing.T) {
	log := &absLog{}
	abs := fakeAudiobookshelf(t, log)
	config := filepath.Join(t.TempDir(), "config.json")
	write := func(player bool) {
		b, _ := json.Marshal(map[string]any{"widgets": map[string]any{"audiobookshelf": map[string]any{"url": abs.URL, "key": "k", "player": player}}})
		os.WriteFile(config, b, 0o600)
	}
	mux := http.NewServeMux()
	playerRoutes(mux, config, newPlayer())
	do := func(method, path, body string, headers ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://dash.local"+path, strings.NewReader(body))
		for i := 0; i+1 < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	write(false)
	if w := do("POST", "/player/open", `{"id":"book1"}`); w.Code != 404 {
		t.Fatalf("player must be off by default: %d", w.Code)
	}
	write(true)
	for body, want := range map[string]int{`{"id":"../me"}`: 404, `{}`: 404, `nonsense`: 404, `{"id":"hls"}`: 422} {
		if w := do("POST", "/player/open", body); w.Code != want {
			t.Errorf("open %s: %d, want %d", body, w.Code, want)
		}
	}
	if w := do("POST", "/player/open", `{"id":"book1"}`, "Origin", "http://evil.example.com"); w.Code != 403 {
		t.Fatalf("cross-origin open: %d", w.Code)
	}
	w := do("POST", "/player/open", `{"id":"book1"}`)
	var opened Opened
	if json.Unmarshal(w.Body.Bytes(), &opened) != nil || w.Code != 200 || opened.Session != "sess1" || opened.Start != 42 || len(opened.Tracks) != 2 || opened.Tracks[1].Offset != 60 || len(opened.Chapters) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	s := do("GET", "/player/stream/sess1/1", "", "Range", "bytes=0-3")
	if s.Code != 206 || s.Body.String() != "0123" || s.Header().Get("Content-Type") != "audio/mpeg" || s.Header().Get("Content-Range") != "bytes 0-3/10" || s.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("stream: %d %q %v", s.Code, s.Body, s.Header())
	}
	if s := do("GET", "/player/stream/sess1/0", ""); s.Code != 200 || s.Header().Get("Content-Type") != "audio/mp4" || s.Body.Len() != 10 {
		t.Fatalf("whole track: %d %v", s.Code, s.Header())
	}
	for _, path := range []string{"/player/stream/nope/0", "/player/stream/sess1/2", "/player/stream/sess1/-1", "/player/stream/sess1/x"} {
		if s := do("GET", path, ""); s.Code != 404 {
			t.Errorf("%s: %d", path, s.Code)
		}
	}

	for body, want := range map[string]int{`{"currentTime":5,"timeListened":15,"duration":100}`: 204, `{"currentTime":-1}`: 404, `{"timeListened":99999}`: 404, `x`: 404} {
		if w := do("POST", "/player/sync/sess1", body); w.Code != want {
			t.Errorf("sync %s: %d", body, w.Code)
		}
	}
	if w := do("POST", "/player/sync/unknown", `{}`); w.Code != 404 {
		t.Error("unknown session")
	}
	if w := do("POST", "/player/close/sess1", `{"currentTime":6,"timeListened":1,"duration":100}`); w.Code != 204 {
		t.Fatalf("close: %d", w.Code)
	}
	if w := do("POST", "/player/sync/sess1", `{}`); w.Code != 404 {
		t.Error("closed session still known")
	}
	joined := strings.Join(log.calls, "\n")
	if !strings.Contains(joined, `POST /api/session/sess1/sync {"currentTime":5,"timeListened":15,"duration":100}`) || !strings.Contains(joined, "POST /api/session/sess1/close") || !strings.Contains(joined, "POST /api/session/sess2/close") {
		t.Fatalf("calls:\n%s", joined)
	}
}

func TestSessionLimit(t *testing.T) {
	p := newPlayer()
	for i := range maxSessions + 3 {
		p.add(string(rune('a'+i)), &playSession{seen: time.Now()})
	}
	if len(p.sessions) != maxSessions {
		t.Fatal(len(p.sessions))
	}
}
