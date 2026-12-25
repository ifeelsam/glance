package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackground(t *testing.T) {
	var searched string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/search/metadata":
			b := make([]byte, 200)
			n, _ := r.Body.Read(b)
			searched = string(b[:n])
			w.Write([]byte(`{"assets":{"items":[{"id":"fav1","type":"IMAGE","visibility":"timeline"},{"id":"film","type":"VIDEO"},{"id":"locked","type":"IMAGE","visibility":"locked"},{"id":"binned","type":"IMAGE","isTrashed":true},{"id":"../x","type":"IMAGE"}]}}`))
		case "/api/albums":
			w.Write([]byte(`[{"id":"b2","albumName":"Zebra","assetCount":3},{"id":"a1","albumName":"apple","assetCount":2},{"id":"e0","albumName":"Empty","assetCount":0}]`))
		case "/api/albums/a1":
			w.Write([]byte(`{"assets":[{"id":"pic1","type":"IMAGE"},{"id":"pic2","type":"IMAGE","visibility":"archive"}]}`))
		default:
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte(r.URL.Path))
		}
	}))
	defer s.Close()
	config := filepath.Join(t.TempDir(), "config.json")
	setup := func(flag string) {
		body := `{"title":"t","widgets":{"immich":{"url":"` + s.URL + `","key":"k","background":` + flag + `}}}`
		if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	get := func(h http.HandlerFunc, target string) (int, string) {
		r := httptest.NewRequest("GET", target, nil)
		if i := strings.LastIndex(target, "/"); strings.HasPrefix(target, "/bg/immich/") && !strings.Contains(target, "?") {
			r.SetPathValue("id", target[i+1:])
		}
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code, w.Body.String()
	}
	list, albums := background(config, bgList), background(config, bgAlbums)

	setup("true")
	if code, body := get(list, "/bg/immich/list"); code != 200 || strings.TrimSpace(body) != `["fav1"]` || !strings.Contains(searched, `"isFavorite":true`) {
		t.Fatal(code, body, searched)
	}
	if code, body := get(list, "/bg/immich/list?album=a1"); code != 200 || strings.TrimSpace(body) != `["pic1"]` {
		t.Fatal("album:", code, body)
	}
	if code, _ := get(list, "/bg/immich/list?album=../x"); code != http.StatusBadGateway {
		t.Error("a bad album id must be refused:", code)
	}
	if code, body := get(albums, "/bg/immich/albums"); code != 200 || !strings.Contains(body, `"apple"`) || strings.Index(body, "apple") > strings.Index(body, "Zebra") || strings.Contains(body, "Empty") {
		t.Fatal("albums:", code, body)
	}
	image := bgImage(config)
	if code, body := get(image, "/bg/immich/fav1"); code != 200 || body != "/api/assets/fav1/thumbnail" {
		t.Fatal("offered picture:", code, body)
	}
	// Only what the list offered: not a video, a locked picture, or a guess.
	for _, id := range []string{"film", "locked", "pic2", "anything"} {
		if code, _ := get(image, "/bg/immich/"+id); code != 404 {
			t.Errorf("%s: %d", id, code)
		}
	}
	setup("false")
	for name, h := range map[string]http.HandlerFunc{"list": list, "albums": albums, "image": image} {
		if code, _ := get(h, "/bg/immich/fav1"); code != 404 {
			t.Errorf("%s must be off until background is true: %d", name, code)
		}
	}
}
