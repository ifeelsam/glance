package main

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// Immich photos as the page's background, picked in the Background sheet. It is
// off until widgets.immich.background is true, because anyone who can open the
// page can see these pictures.

// The pictures the page was last told about. Only these can be fetched, so a
// visitor cannot use this to browse the library.
var bgOffered struct {
	sync.Mutex
	ids map[string]bool
}

func offerBackground(ids []string) {
	bgOffered.Lock()
	defer bgOffered.Unlock()
	if bgOffered.ids == nil || len(bgOffered.ids) > 1000 {
		bgOffered.ids = map[string]bool{}
	}
	for _, id := range ids {
		bgOffered.ids[id] = true
	}
}

type bgAsset struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Visibility string `json:"visibility"`
	IsTrashed  bool   `json:"isTrashed"`
}

// usable keeps pictures that belong on a timeline: not videos, not binned, and
// never archived, hidden or locked ones, which were put away on purpose.
func usable(list []bgAsset) []string {
	ids := []string{}
	for _, p := range list {
		if p.Type == "IMAGE" && !p.IsTrashed && (p.Visibility == "" || p.Visibility == "timeline") && itemID.MatchString(p.ID) {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// background answers for one Immich route, with the key kept on the server.
func background(configPath string, serve func(ctx context.Context, a API, r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		a := cfg.Widgets.Immich
		if err != nil || !a.set() || !a.Background {
			http.NotFound(w, r)
			return
		}
		out, err := serve(r.Context(), a, r)
		if err != nil {
			log.Printf("background: %v", err)
			http.Error(w, "Immich did not answer", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(out)
	}
}

type Album struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func bgAlbums(ctx context.Context, a API, _ *http.Request) (any, error) {
	var list []struct {
		ID    string `json:"id"`
		Name  string `json:"albumName"`
		Count int    `json:"assetCount"`
	}
	if err := a.get(ctx, "/api/albums", "x-api-key", a.Key, &list); err != nil {
		return nil, err
	}
	out := []Album{}
	for _, al := range list {
		if al.Count > 0 && itemID.MatchString(al.ID) {
			out = append(out, Album{al.ID, cmp.Or(al.Name, "Untitled"), al.Count})
		}
	}
	slices.SortFunc(out, func(x, y Album) int { return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)) })
	return out[:min(len(out), 100)], nil
}

// bgList is the favourites, or one album with ?album=ID.
func bgList(ctx context.Context, a API, r *http.Request) (any, error) {
	var assets []bgAsset
	if album := r.URL.Query().Get("album"); album != "" {
		if !itemID.MatchString(album) {
			return nil, io.ErrUnexpectedEOF
		}
		var al struct {
			Assets []bgAsset `json:"assets"`
		}
		if err := a.get(ctx, "/api/albums/"+url.PathEscape(album), "x-api-key", a.Key, &al); err != nil {
			return nil, err
		}
		assets = al.Assets
	} else {
		var res struct {
			Assets struct {
				Items []bgAsset `json:"items"`
			} `json:"assets"`
		}
		if err := a.post(ctx, "/api/search/metadata", map[string]any{"isFavorite": true, "type": "IMAGE", "size": 200}, &res); err != nil {
			return nil, err
		}
		assets = res.Assets.Items
	}
	ids := usable(assets)
	if len(ids) > 200 {
		ids = ids[:200]
	}
	offerBackground(ids)
	return ids, nil
}

// bgImage passes one offered picture through, at the size of a large screen.
func bgImage(configPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		a, id := cfg.Widgets.Immich, r.PathValue("id")
		bgOffered.Lock()
		ok := bgOffered.ids[id]
		bgOffered.Unlock()
		if err != nil || !a.set() || !a.Background || !ok {
			http.NotFound(w, r)
			return
		}
		passImage(w, r, strings.TrimRight(a.URL, "/")+"/api/assets/"+url.PathEscape(id)+"/thumbnail?size=preview", "x-api-key", a.Key)
	}
}

// post sends a JSON body to Immich, which authenticates with x-api-key.
func (a API) post(ctx context.Context, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(a.URL, "/")+path, strings.NewReader(string(b)))
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", a.Key)
	req.Header.Set("Content-Type", "application/json")
	res, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return &statusError{path, res.Status}
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(out)
}

type statusError struct{ path, status string }

func (e *statusError) Error() string { return "POST " + e.path + ": " + e.status }
