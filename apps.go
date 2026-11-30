package main

import (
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
		var sessions []struct{ NowPlayingItem *struct{} }
		if err := get("/Sessions", &sessions); err != nil {
			return nil, err
		}
		playing := 0
		for _, s := range sessions {
			if s.NowPlayingItem != nil {
				playing++
			}
		}
		return []Stat{
			{Label: "Playing now", Value: fmt.Sprint(playing)},
			{Label: "Movies", Value: countText(count.MovieCount)},
			{Label: "Series", Value: countText(count.SeriesCount)},
			{Label: "Episodes", Value: countText(count.EpisodeCount)},
			{Label: "Songs", Value: countText(count.SongCount)},
		}, nil
	}
}
