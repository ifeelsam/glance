package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

func audiobookshelf(a API) func(context.Context) ([]Stat, error) {
	return func(ctx context.Context) ([]Stat, error) {
		get := func(path string, v any) error {
			return a.get(ctx, path, "Authorization", "Bearer "+a.Key, v)
		}
		var listening struct {
			TotalTime float64            `json:"totalTime"`
			Today     float64            `json:"today"`
			Days      map[string]float64 `json:"days"`
		}
		if err := get("/api/me/listening-stats", &listening); err != nil {
			return nil, err
		}
		var libs struct {
			Libraries []struct {
				ID        string `json:"id"`
				MediaType string `json:"mediaType"`
			} `json:"libraries"`
		}
		if err := get("/api/libraries", &libs); err != nil {
			return nil, err
		}
		var books, duration, size float64
		for _, l := range libs.Libraries {
			if l.MediaType != "book" {
				continue
			}
			var s struct {
				TotalItems    float64 `json:"totalItems"`
				TotalDuration float64 `json:"totalDuration"`
				TotalSize     float64 `json:"totalSize"`
			}
			if err := get("/api/libraries/"+url.PathEscape(l.ID)+"/stats", &s); err != nil {
				return nil, err
			}
			books += s.TotalItems
			duration += s.TotalDuration
			size += s.TotalSize
		}
		return []Stat{
			{"Listened today", hoursText(listening.Today)},
			{"Last 7 days", hoursText(lastDays(listening.Days, time.Now(), 7))},
			{"All time", hoursText(listening.TotalTime)},
			{"Books", fmt.Sprintf("%.0f", books)},
			{"Library length", hoursText(duration)},
			{"Library size", bytesText(size)},
		}, nil
	}
}

// lastDays sums the per-day seconds (keys "2006-01-02") for the n days ending now.
func lastDays(days map[string]float64, now time.Time, n int) (sum float64) {
	for i := range n {
		sum += days[now.AddDate(0, 0, -i).Format(time.DateOnly)]
	}
	return sum
}

func hoursText(seconds float64) string {
	m := int(seconds) / 60
	if m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dh %dm", m/60, m%60)
}

// The key needs the server.statistics permission and must belong to an admin.
func immich(a API) func(context.Context) ([]Stat, error) {
	return func(ctx context.Context) ([]Stat, error) {
		var s struct {
			Photos int     `json:"photos"`
			Videos int     `json:"videos"`
			Usage  float64 `json:"usage"`
		}
		if err := a.get(ctx, "/api/server/statistics", "x-api-key", a.Key, &s); err != nil {
			return nil, err
		}
		return []Stat{
			{"Photos", fmt.Sprint(s.Photos)},
			{"Videos", fmt.Sprint(s.Videos)},
			{"Storage used", bytesText(s.Usage)},
		}, nil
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
			{"Playing now", fmt.Sprint(playing)},
			{"Movies", fmt.Sprint(count.MovieCount)},
			{"Series", fmt.Sprint(count.SeriesCount)},
			{"Episodes", fmt.Sprint(count.EpisodeCount)},
			{"Songs", fmt.Sprint(count.SongCount)},
		}, nil
	}
}
