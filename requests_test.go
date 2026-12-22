package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeSeerr answers like Jellyseerr and counts title lookups.
func fakeSeerr(t *testing.T, lookups *atomic.Int32) *httptest.Server {
	day := func(n int) string {
		return time.Now().Add(-time.Duration(n) * 24 * time.Hour).UTC().Format(time.RFC3339)
	}
	request := func(id, status, media int, kind, who, when string) string {
		return fmt.Sprintf(`{"id":%d,"status":%d,"type":%q,"is4k":false,"createdAt":%q,"media":{"tmdbId":%d,"status":%d},"requestedBy":{"displayName":%q},"seasons":[{},{}]}`, id, status, kind, when, id*10, media, who)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch p := r.URL.Path; p {
		case "/api/v1/request/count":
			w.Write([]byte(`{"total":3,"movie":2,"tv":1,"pending":1,"processing":1,"available":1,"declined":0}`))
		case "/api/v1/request":
			list := request(1, 2, 5, "movie", "Ada", day(1)) + "," + request(2, 1, 1, "tv", "Bo", day(2)) + "," + request(3, 2, 3, "movie", "Ada", day(20))
			switch r.URL.Query().Get("filter") {
			case "pending":
				list = request(2, 1, 1, "tv", "Bo", day(2))
			case "processing":
				list = request(3, 2, 3, "movie", "Ada", day(20))
			}
			fmt.Fprintf(w, `{"pageInfo":{"pages":1},"results":[%s]}`, list)
		case "/api/v1/status":
			w.Write([]byte(`{"version":"2.7.3","updateAvailable":true}`))
		case "/api/v1/issue/count":
			w.Write([]byte(`{"open":2,"total":5}`))
		case "/api/v1/user":
			w.Write([]byte(`{"results":[{"displayName":"Ada","email":"ada@example.com","requestCount":9},{"username":"idle","requestCount":0}]}`))
		case "/api/v1/discover/trending":
			w.Write([]byte(`{"results":[{"id":7,"mediaType":"movie","title":"Hot","releaseDate":"2025-05-01","posterPath":"/hotposter1.jpg","mediaInfo":{"status":5}},{"id":8,"mediaType":"person","name":"X"},{"id":9,"mediaType":"tv","name":"Cold","firstAirDate":"2024-01-01","posterPath":"/../evil.jpg"}]}`))
		default:
			lookups.Add(1)
			parts := strings.Split(p, "/") // /api/v1/tv/20
			kind, id := parts[3], 0
			fmt.Sscan(parts[4], &id)
			if kind == "tv" {
				fmt.Fprintf(w, `{"name":"Show %d","firstAirDate":"2021-03-04","posterPath":"/poster%03d.jpg","backdropPath":"/backdrop%d.jpg"}`, id, id, id)
				return
			}
			fmt.Fprintf(w, `{"title":"Film %d","releaseDate":"2020-02-02","posterPath":"/poster%03d.jpg"}`, id, id)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestStateOf(t *testing.T) {
	for _, c := range []struct {
		status, media, media4k int
		is4k                   bool
		want                   string
	}{{1, 1, 0, false, "waiting"}, {3, 1, 0, false, "declined"}, {4, 1, 0, false, "failed"}, {2, 5, 0, false, "available"},
		{2, 4, 0, false, "partial"}, {2, 3, 0, false, "working"}, {2, 2, 0, false, "working"}, {5, 1, 0, false, "available"},
		{2, 1, 5, true, "available"}, {2, 5, 1, true, "working"}} {
		r := rawReq{Status: c.status, Is4k: c.is4k}
		r.Media.Status, r.Media.Status4k = c.media, c.media4k
		if got := stateOf(r); got != c.want {
			t.Errorf("%+v: %s, want %s", c, got, c.want)
		}
	}
}

func TestRequestsPage(t *testing.T) {
	var lookups atomic.Int32
	s := fakeSeerr(t, &lookups)

	// Titles off: numbers only, and not one lookup.
	got, err := seerrRequests(API{URL: s.URL, Key: "k"})(context.Background())
	d := got.(Requests)
	if err != nil || d.Total != 3 || d.Waiting != 1 || d.Version != "2.7.3" || !d.Update || d.Issues != 2 || d.Titles || len(d.Recent)+len(d.Queue)+len(d.People)+len(d.Trending) != 0 || lookups.Load() != 0 {
		t.Fatalf("%+v %v lookups=%d", d, err, lookups.Load())
	}
	if b, _ := json.Marshal(d); strings.Contains(string(b), "null") {
		t.Errorf("the page needs empty lists, not null: %s", b)
	}
	if d.Weeks[weeks-1] != 2 || d.Weeks[weeks-3] != 1 { // two in the last week, one 20 days ago
		t.Errorf("weeks %v", d.Weeks)
	}

	a := API{URL: s.URL, Key: "k", Titles: true}
	got, err = seerrRequests(a)(context.Background())
	d = got.(Requests)
	if err != nil || len(d.Queue) != 1 || d.Queue[0].Title != "Show 20" || d.Queue[0].State != "waiting" || d.Queue[0].By != "Bo" || d.Queue[0].Seasons != 2 ||
		len(d.Moving) != 1 || d.Moving[0].State != "working" || len(d.Recent) != 3 || d.Recent[0].Year != "2020" {
		t.Fatalf("%+v %v", d, err)
	}
	if len(d.People) != 1 || d.People[0] != (Person{"Ada", 9}) {
		t.Errorf("people %v", d.People)
	}
	// A poster path with dots in it is dropped, and a person is not a title.
	if len(d.Trending) != 2 || d.Trending[0].State != "available" || d.Trending[0].Poster != "hotposter1.jpg" || d.Trending[1].Poster != "" {
		t.Errorf("trending %+v", d.Trending)
	}
	// Each title is looked up once, however many lists it is in.
	seen := lookups.Load()
	seerrRequests(a)(context.Background())
	if lookups.Load() != seen {
		t.Errorf("lookups repeated: %d then %d", seen, lookups.Load())
	}

	stats, err := seerrTile(a)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]string{}
	for _, st := range stats {
		by[st.Label] = st.Value
	}
	if by["Waiting"] != "1" || by["Title"] != "Show 20" || by["Art"] != "backdrop20.jpg" || by["Requests"] != "3" {
		t.Errorf("tile %v", by)
	}
	stats, _ = seerrTile(API{URL: s.URL, Key: "k"})(context.Background())
	for _, st := range stats {
		if st.Label == "Title" || st.Label == "Art" {
			t.Errorf("titles are off, yet %s is shown", st.Label)
		}
	}
}

func TestTMDBHandler(t *testing.T) {
	var lookups atomic.Int32
	s := fakeSeerr(t, &lookups)
	images := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "" {
			t.Error("the key must not go to the picture host")
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte(r.URL.Path))
	}))
	defer images.Close()
	old := tmdbImages
	tmdbImages = images.URL
	defer func() { tmdbImages = old }()

	seerrRequests(API{URL: s.URL, Key: "k", Titles: true})(context.Background())
	config := filepath.Join(t.TempDir(), "config.json")
	fetch := func(titles, size, file string) (int, string) {
		body := `{"title":"t","widgets":{"jellyseerr":{"url":"` + s.URL + `","key":"k","titles":` + titles + `}}}`
		if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/tmdb/"+size+"/"+file, nil)
		r.SetPathValue("size", size)
		r.SetPathValue("file", file)
		w := httptest.NewRecorder()
		tmdbHandler(config)(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := fetch("true", "w342", "poster020.jpg"); code != 200 || body != "/w342/poster020.jpg" {
		t.Fatal(code, body)
	}
	if code, _ := fetch("true", "w780", "backdrop20.jpg"); code != 200 {
		t.Error("backdrops are offered too:", code)
	}
	for _, c := range [][2]string{{"w342", "other0001.jpg"}, {"original", "poster020.jpg"}, {"w342", "..%2Fx.jpg"}} {
		if code, _ := fetch("true", c[0], c[1]); code != 404 {
			t.Errorf("%v: %d", c, code)
		}
	}
	if code, _ := fetch("false", "w342", "poster020.jpg"); code != 404 {
		t.Error("pictures are off until titles is on:", code)
	}
}

func TestSeerrAlias(t *testing.T) {
	for _, name := range []string{"Jellyseerr", "Overseerr", "Seerr"} {
		got := links([]Service{{Name: name, Local: "http://x"}}, true, map[string]bool{"jellyseerr": true})
		if got[0].Live != "jellyseerr" {
			t.Errorf("%s: %q", name, got[0].Live)
		}
	}
}
