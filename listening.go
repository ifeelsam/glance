package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Book struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Author   string  `json:"author"`
	Narrator string  `json:"narrator"`
	Duration float64 `json:"duration"`
	Progress float64 `json:"progress"` // 0 to 1
	Current  float64 `json:"current"`  // seconds in
	Finished bool    `json:"finished"`
	Played   int64   `json:"played"` // ms since epoch, 0 if never
}

type Year struct {
	Year     int     `json:"year"`
	Seconds  float64 `json:"seconds"`
	Sessions int     `json:"sessions"`
	Books    int     `json:"books"`
	Finished int     `json:"finished"`
	Author   string  `json:"author"`
	Narrator string  `json:"narrator"`
	Genre    string  `json:"genre"`
	Month    int     `json:"month"` // 0 is January, -1 unknown
}

type Listening struct {
	Books    []Book             `json:"books"`
	Today    float64            `json:"today"`
	Total    float64            `json:"total"`
	Days     map[string]float64 `json:"days"`
	Count    int                `json:"count"`
	Authors  int                `json:"authors"`
	Duration float64            `json:"duration"`
	Size     float64            `json:"size"`
	Year     *Year              `json:"year,omitempty"`
	Player   bool               `json:"player"` // the dashboard may play books
}

// listening gathers what the listening room draws, for the key's own user.
func listening(a API) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		get := func(path string, v any) error {
			return a.get(ctx, path, "Authorization", "Bearer "+a.Key, v)
		}
		out := Listening{Books: []Book{}, Days: map[string]float64{}, Player: a.Player}

		var stats struct {
			TotalTime float64            `json:"totalTime"`
			Today     float64            `json:"today"`
			Days      map[string]float64 `json:"days"`
		}
		if err := get("/api/me/listening-stats", &stats); err != nil {
			return nil, err
		}
		out.Total, out.Today = stats.TotalTime, stats.Today
		if stats.Days != nil {
			out.Days = stats.Days
		}

		// Only progress is decoded: this response also carries account tokens.
		var me struct {
			MediaProgress []struct {
				LibraryItemID string  `json:"libraryItemId"`
				Progress      float64 `json:"progress"`
				CurrentTime   float64 `json:"currentTime"`
				IsFinished    bool    `json:"isFinished"`
				LastUpdate    int64   `json:"lastUpdate"`
			} `json:"mediaProgress"`
		}
		if err := get("/api/me", &me); err != nil {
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
		for _, l := range libs.Libraries {
			if l.MediaType != "book" {
				continue
			}
			base := "/api/libraries/" + url.PathEscape(l.ID)
			var s struct {
				TotalItems    int     `json:"totalItems"`
				TotalAuthors  int     `json:"totalAuthors"`
				TotalDuration float64 `json:"totalDuration"`
				TotalSize     float64 `json:"totalSize"`
			}
			if err := get(base+"/stats", &s); err != nil {
				return nil, err
			}
			out.Count += s.TotalItems
			out.Authors += s.TotalAuthors
			out.Duration += s.TotalDuration
			out.Size += s.TotalSize

			var items struct {
				Results []struct {
					ID    string `json:"id"`
					Media struct {
						Duration float64 `json:"duration"`
						Metadata struct {
							Title        string `json:"title"`
							AuthorName   string `json:"authorName"`
							NarratorName string `json:"narratorName"`
						} `json:"metadata"`
					} `json:"media"`
				} `json:"results"`
			}
			// ponytail: the 60 newest per library; page through if the shelf needs more.
			if err := get(base+"/items?limit=60&sort=addedAt&desc=1&minified=1", &items); err != nil {
				return nil, err
			}
			for _, i := range items.Results {
				m := i.Media.Metadata
				b := Book{ID: i.ID, Title: m.Title, Author: m.AuthorName, Narrator: m.NarratorName, Duration: i.Media.Duration}
				for _, p := range me.MediaProgress {
					if p.LibraryItemID == i.ID {
						b.Progress, b.Current, b.Finished, b.Played = p.Progress, p.CurrentTime, p.IsFinished, p.LastUpdate
					}
				}
				out.Books = append(out.Books, b)
			}
		}

		// The year in review is a bonus: older servers may not offer it.
		year := time.Now().Year()
		var y struct {
			Sessions int     `json:"totalListeningSessions"`
			Seconds  float64 `json:"totalListeningTime"`
			Books    int     `json:"numBooksListened"`
			Finished int     `json:"numBooksFinished"`
			Authors  []struct {
				Name string `json:"name"`
			} `json:"topAuthors"`
			Genres []struct {
				Genre string `json:"genre"`
			} `json:"topGenres"`
			Narrator *struct {
				Name string `json:"name"`
			} `json:"mostListenedNarrator"`
			Month *struct {
				Month int `json:"month"`
			} `json:"mostListenedMonth"`
		}
		if err := get("/api/me/stats/year/"+strconv.Itoa(year), &y); err != nil {
			log.Printf("audiobookshelf year stats: %v", err)
		} else if y.Seconds > 0 {
			r := &Year{Year: year, Seconds: y.Seconds, Sessions: y.Sessions, Books: y.Books, Finished: y.Finished, Month: -1}
			if len(y.Authors) > 0 {
				r.Author = y.Authors[0].Name
			}
			if len(y.Genres) > 0 {
				r.Genre = y.Genres[0].Genre
			}
			if y.Narrator != nil {
				r.Narrator = y.Narrator.Name
			}
			if y.Month != nil {
				r.Month = y.Month.Month
			}
			out.Year = r
		}
		return out, nil
	}
}

var itemID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// coverHandler passes book covers through, so the key stays on the server.
func coverHandler(configPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		id := r.PathValue("id")
		if err != nil || !cfg.Widgets.Audiobookshelf.set() || !itemID.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		a := cfg.Widgets.Audiobookshelf
		req, err := http.NewRequestWithContext(r.Context(), "GET", strings.TrimRight(a.URL, "/")+"/api/items/"+id+"/cover?width=400", nil)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		req.Header.Set("Authorization", "Bearer "+a.Key)
		res, err := apiClient.Do(req)
		if err != nil {
			log.Printf("cover: %v", err)
			http.Error(w, "unavailable", http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		kind := res.Header.Get("Content-Type")
		// Raster images only: an SVG or HTML answer must not run on this origin.
		if res.StatusCode != http.StatusOK || !strings.HasPrefix(kind, "image/") || strings.Contains(kind, "svg") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", kind)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		io.Copy(w, io.LimitReader(res.Body, 8<<20))
	}
}
