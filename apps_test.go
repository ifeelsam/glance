package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeApp serves canned JSON by path and rejects requests without the key.
func fakeApp(t *testing.T, header, value string, bodies map[string]string) API {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok || r.Header.Get(header) != value {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return API{URL: s.URL + "/", Key: "k"}
}

func check(t *testing.T, fetch func(context.Context) ([]Stat, error), want map[string]string) {
	t.Helper()
	stats, err := fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range stats {
		got[s.Label] = s.Value
	}
	for label, v := range want {
		if got[label] != v {
			t.Errorf("%s: got %q, want %q", label, got[label], v)
		}
	}
}

func TestImmich(t *testing.T) {
	a := fakeApp(t, "x-api-key", "k", map[string]string{
		"/api/server/statistics": `{"photos":12,"videos":3,"usage":1048576}`,
	})
	check(t, immich(a), map[string]string{"Photos": "12", "Videos": "3", "Storage used": "1.0 MiB"})
}

func TestJellyfin(t *testing.T) {
	a := fakeApp(t, "Authorization", `MediaBrowser Token="k"`, map[string]string{
		"/Items/Counts": `{"MovieCount":5,"SeriesCount":2,"EpisodeCount":40,"SongCount":0}`,
		"/Sessions":     `[{"NowPlayingItem":{"Name":"x"}},{"UserName":"idle"}]`,
	})
	check(t, jellyfin(a), map[string]string{"Playing now": "1", "Movies": "5", "Episodes": "40"})
}

func TestJellyfinTitles(t *testing.T) {
	a := fakeApp(t, "Authorization", `MediaBrowser Token="k"`, map[string]string{
		"/Items/Counts": `{}`,
		"/Sessions": `[{"NowPlayingItem":{"Name":"Paused film","RunTimeTicks":10},"PlayState":{"IsPaused":true}},
			{"NowPlayingItem":{"Name":"Pilot","SeriesName":"A Show","IndexNumber":4,"ParentIndexNumber":2,"RunTimeTicks":200},"PlayState":{"PositionTicks":50}}]`,
	})
	stats, _ := jellyfin(a)(context.Background())
	for _, s := range stats {
		if s.Label == "Title" {
			t.Fatal("titles are private until asked for")
		}
	}
	a.Titles = true
	check(t, jellyfin(a), map[string]string{"Playing now": "2", "Title": "A Show", "Part": "Season 2, episode 4", "Progress": "25"})
	// Nothing playing: the newest addition, with artwork that may be fetched.
	idle := fakeApp(t, "Authorization", `MediaBrowser Token="k"`, map[string]string{
		"/Items/Counts": `{}`, "/Sessions": `[]`, "/Items": `{"Items":[{"Id":"abc123","Name":"New Film"}]}`,
	})
	idle.Titles = true
	check(t, jellyfin(idle), map[string]string{"Latest": "New Film", "Art": "abc123"})
	arts.Lock()
	ok := arts.ids["abc123"]
	arts.Unlock()
	if !ok {
		t.Error("the artwork must be offered")
	}
}

func TestPhotos(t *testing.T) {
	var asked string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/memories" {
			asked = r.URL.Query().Get("for")
			w.Write([]byte(`[{"type":"on_this_day","data":{"year":2023},"assets":[
				{"id":"good","type":"IMAGE","visibility":"timeline"},{"id":"film","type":"VIDEO","visibility":"timeline"},
				{"id":"secret","type":"IMAGE","visibility":"locked"},{"id":"binned","type":"IMAGE","isTrashed":true},{"id":"../x","type":"IMAGE"}]},
				{"type":"birthday","data":{"year":2020},"assets":[{"id":"party","type":"IMAGE"}]}]`))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte(r.URL.Path))
	}))
	defer s.Close()
	a := API{URL: s.URL, Key: "k", Photos: true}
	got, err := onThisDay(a, func() time.Time { return time.Date(2026, 12, 20, 1, 0, 0, 0, time.Local) })(context.Background())
	if p, ok := got.([]Photo); err != nil || !ok || len(p) != 1 || p[0] != (Photo{"good", 2023}) || asked != "2026-12-20" {
		t.Fatal(got, err, asked)
	}

	config := filepath.Join(t.TempDir(), "config.json")
	fetch := func(photos, id string) (int, string) {
		body := `{"title":"t","widgets":{"immich":{"url":"` + s.URL + `","key":"k","photos":` + photos + `}}}`
		if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/photos/"+id, nil)
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		photoHandler(config)(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := fetch("true", "good"); code != 200 || body != "/api/assets/good/thumbnail" {
		t.Fatal(code, body)
	}
	// Nothing outside today's offer, even with a real id.
	for _, id := range []string{"secret", "film", "party", "anything"} {
		if code, _ := fetch("true", id); code != 404 {
			t.Errorf("%s: %d", id, code)
		}
	}
	if code, _ := fetch("false", "good"); code != 404 {
		t.Error("photos are off by default:", code)
	}
}

func TestText(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -1000: "-1,000"} {
		if got := countText(n); got != want {
			t.Errorf("countText(%d) = %q, want %q", n, got, want)
		}
	}
}
