package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// API is a self-hosted app the server reads stats from. Keys stay server side.
type API struct {
	URL string `json:"url"`
	Key string `json:"key"`
	// Player lets the dashboard play books and save listening progress. Only
	// Audiobookshelf uses it.
	Player bool `json:"player"`
	// Photos shows pictures from this day in past years. Only Immich uses it.
	Photos bool `json:"photos"`
	// Background lets the page use these photos, picked in its Background sheet.
	// Only Immich uses it.
	Background bool `json:"background"`
	// Titles names what people watch or request, with pictures. Only Jellyfin and
	// Jellyseerr use it.
	Titles bool `json:"titles"`
}

func (a API) set() bool { return a.URL != "" && a.Key != "" }

// Redirects are refused so keys never follow one to another host.
var apiClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// get decodes the JSON at path, authenticating with one header.
func (a API) get(ctx context.Context, path, header, value string, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(a.URL, "/")+path, nil)
	if err != nil {
		return err
	}
	if header != "" {
		req.Header.Set(header, value)
	}
	res, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", path, res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(v)
}

// send makes a request with a JSON body and, if out is not nil, decodes the reply.
// Audiobookshelf-style bearer authentication.
func (a API) send(ctx context.Context, method, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.URL, "/")+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.Key)
	req.Header.Set("Content-Type", "application/json")
	res, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s: %s", method, path, res.Status)
	}
	if out == nil {
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(out)
}

// countText adds thousands separators.
func countText(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// The key needs the server.statistics permission and must belong to an admin.
func immich(a API) func(context.Context) ([]Stat, error) {
	return func(ctx context.Context) ([]Stat, error) {
		var s struct {
			Photos int     `json:"photos"`
			Videos int     `json:"videos"`
			Usage  float64 `json:"usage"`

			UsagePhotos float64 `json:"usagePhotos"`
			UsageVideos float64 `json:"usageVideos"`
		}
		if err := a.get(ctx, "/api/server/statistics", "x-api-key", a.Key, &s); err != nil {
			return nil, err
		}
		stats := []Stat{
			{Label: "Photos", Value: countText(s.Photos)},
			{Label: "Videos", Value: countText(s.Videos)},
			{Label: "Storage used", Value: bytesText(s.Usage)},
		}
		if s.UsagePhotos+s.UsageVideos > 0 {
			stats = append(stats, Stat{Label: "Storage by type", Parts: []Point{
				{"Photos", s.UsagePhotos, bytesText(s.UsagePhotos)},
				{"Videos", s.UsageVideos, bytesText(s.UsageVideos)},
			}})
		}
		return stats, nil
	}
}

func jellyfin(a API) func(context.Context) ([]Stat, error) {
	return func(ctx context.Context) ([]Stat, error) {
		get := func(path string, v any) error {
			return a.get(ctx, path, "Authorization", `MediaBrowser Token="`+a.Key+`"`, v)
		}
		var count struct{ MovieCount, SeriesCount, EpisodeCount, SongCount int }
		if err := get("/Items/Counts", &count); err != nil {
			return nil, err
		}
		var sessions []struct {
			NowPlayingItem *struct {
				ID                             string `json:"Id"`
				SeriesID                       string `json:"SeriesId"`
				Name, SeriesName               string
				IndexNumber, ParentIndexNumber int
				RunTimeTicks                   float64
			}
			PlayState struct {
				PositionTicks float64
				IsPaused      bool
			}
		}
		if err := get("/Sessions", &sessions); err != nil {
			return nil, err
		}
		playing, first := 0, -1
		for i, s := range sessions {
			if s.NowPlayingItem == nil {
				continue
			}
			playing++
			// Something running beats something paused.
			if first < 0 || sessions[first].PlayState.IsPaused && !s.PlayState.IsPaused {
				first = i
			}
		}
		stats := []Stat{
			{Label: "Playing now", Value: fmt.Sprint(playing)},
			{Label: "Movies", Value: countText(count.MovieCount)},
			{Label: "Series", Value: countText(count.SeriesCount)},
			{Label: "Episodes", Value: countText(count.EpisodeCount)},
			{Label: "Songs", Value: countText(count.SongCount)},
		}
		if a.Titles && first >= 0 {
			item := sessions[first].NowPlayingItem
			title, part := item.Name, ""
			if item.SeriesName != "" {
				title, part = item.SeriesName, item.Name
				if item.IndexNumber > 0 && item.ParentIndexNumber > 0 {
					part = fmt.Sprintf("Season %d, episode %d", item.ParentIndexNumber, item.IndexNumber)
				}
			}
			stats = append(stats, Stat{Label: "Title", Value: title}, Stat{Label: "Part", Value: part})
			// The show's artwork rather than one episode's.
			if art := cmp.Or(item.SeriesID, item.ID); itemID.MatchString(art) {
				offerArt(art)
				stats = append(stats, Stat{Label: "Art", Value: art})
			}
			if item.RunTimeTicks > 0 {
				stats = append(stats, Stat{Label: "Progress", Value: fmt.Sprintf("%.0f", min(100, 100*sessions[first].PlayState.PositionTicks/item.RunTimeTicks))})
			}
		}
		// Nothing playing: what was added last, with its artwork.
		if a.Titles && first < 0 {
			var latest struct {
				Items []struct {
					ID   string `json:"Id"`
					Name string
				}
			}
			if get("/Items?SortBy=DateCreated&SortOrder=Descending&IncludeItemTypes=Movie,Series&Recursive=true&Limit=1&ImageTypes=Backdrop", &latest) == nil && len(latest.Items) > 0 {
				if it := latest.Items[0]; itemID.MatchString(it.ID) {
					offerArt(it.ID)
					stats = append(stats, Stat{Label: "Latest", Value: it.Name}, Stat{Label: "Art", Value: it.ID})
				}
			}
		}
		return stats, nil
	}
}
