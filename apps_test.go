package main

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func TestAudiobookshelf(t *testing.T) {
	today := time.Now().Format(time.DateOnly)
	a := fakeApp(t, "Authorization", "Bearer k", map[string]string{
		"/api/me/listening-stats": `{"totalTime":7260,"today":120,"days":{"` + today + `":120,"2000-01-01":999}}`,
		"/api/libraries":          `{"libraries":[{"id":"b","mediaType":"book"},{"id":"p","mediaType":"podcast"}]}`,
		"/api/libraries/b/stats":  `{"totalItems":3,"totalDuration":3600,"totalSize":2048}`,
	})
	check(t, audiobookshelf(a), map[string]string{
		"Listened today": "2m", "Last 7 days": "2m", "All time": "2h 1m",
		"Books": "3", "Library length": "1h 0m", "Library size": "2.0 KiB",
	})
	a.Key = "wrong"
	if _, err := audiobookshelf(a)(context.Background()); err == nil {
		t.Fatal("want error for bad key")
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

func TestText(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -1000: "-1,000"} {
		if got := countText(n); got != want {
			t.Errorf("countText(%d) = %q, want %q", n, got, want)
		}
	}
	if got := hoursText(2170 * 3600); got != "2,170h" {
		t.Error(got)
	}
}
