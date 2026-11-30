package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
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

func TestText(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", -1000: "-1,000"} {
		if got := countText(n); got != want {
			t.Errorf("countText(%d) = %q, want %q", n, got, want)
		}
	}
}
