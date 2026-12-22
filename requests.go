package main

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Jellyseerr, Overseerr and Seerr share one API. The key is under Settings,
// General, and belongs to an admin so the user list can be read.

// tmdbImages is where posters come from. Jellyseerr hands out TMDB file names,
// and this server fetches the pictures, so a browser never talks to TMDB.
var tmdbImages = cmp.Or(os.Getenv("HOMELAB_SCREEN_TMDB"), "https://image.tmdb.org/t/p") // the variable is for tests

const weeks = 12

// Req is one request, as the page draws it.
type Req struct {
	ID       int    `json:"id"`
	TMDB     int    `json:"tmdb"`
	Kind     string `json:"kind"` // movie or tv
	Title    string `json:"title"`
	Year     string `json:"year,omitempty"`
	Poster   string `json:"poster,omitempty"`
	Backdrop string `json:"backdrop,omitempty"`
	State    string `json:"state"` // waiting, working, partial, available, declined, failed
	By       string `json:"by"`
	At       int64  `json:"at"` // ms since epoch
	FourK    bool   `json:"fourk,omitempty"`
	Seasons  int    `json:"seasons,omitempty"`
}

type Pick struct {
	TMDB   int    `json:"tmdb"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Year   string `json:"year,omitempty"`
	Poster string `json:"poster,omitempty"`
	State  string `json:"state,omitempty"` // empty when nobody asked yet
}

type Person struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Requests struct {
	Total     int    `json:"total"`
	Movies    int    `json:"movies"`
	Shows     int    `json:"shows"`
	Waiting   int    `json:"waiting"`
	Working   int    `json:"working"`
	Available int    `json:"available"`
	Declined  int    `json:"declined"`
	Issues    int    `json:"issues"`
	Version   string `json:"version,omitempty"`
	Update    bool   `json:"update,omitempty"`
	// Weeks counts requests per week, oldest first. -1 means the history fetched
	// does not reach back that far.
	Weeks    []int    `json:"weeks"`
	Titles   bool     `json:"titles"` // names and pictures are on
	Queue    []Req    `json:"queue"`
	Moving   []Req    `json:"moving"`
	Recent   []Req    `json:"recent"`
	People   []Person `json:"people"`
	Trending []Pick   `json:"trending"`
}

type rawReq struct {
	ID        int       `json:"id"`
	Status    int       `json:"status"`
	Type      string    `json:"type"`
	Is4k      bool      `json:"is4k"`
	CreatedAt time.Time `json:"createdAt"`
	Media     struct {
		TMDB     int `json:"tmdbId"`
		Status   int `json:"status"`
		Status4k int `json:"status4k"`
	} `json:"media"`
	By struct {
		Display  string `json:"displayName"`
		Username string `json:"username"`
	} `json:"requestedBy"`
	Seasons []struct{} `json:"seasons"`
}

type requestPage struct {
	Info struct {
		Pages int `json:"pages"`
	} `json:"pageInfo"`
	Results []rawReq `json:"results"`
}

// stateOf says where a request stands, in the words the page uses.
func stateOf(r rawReq) string {
	media := r.Media.Status
	if r.Is4k {
		media = r.Media.Status4k
	}
	switch {
	case r.Status == 1:
		return "waiting"
	case r.Status == 3:
		return "declined"
	case r.Status == 4:
		return "failed"
	case r.Status == 5 || media == 5:
		return "available"
	case media == 4:
		return "partial"
	}
	return "working"
}

func (a API) seerr(ctx context.Context, path string, v any) error {
	return a.get(ctx, "/api/v1"+path, "X-Api-Key", a.Key, v)
}

func (a API) requests(ctx context.Context, query string) ([]rawReq, error) {
	var p requestPage
	if err := a.seerr(ctx, "/request?"+query, &p); err != nil {
		return nil, err
	}
	return p.Results, nil
}

// ---------- Titles and posters ----------

type shown struct{ Title, Year, Poster, Backdrop string }

// What Jellyseerr said about a title never changes much, so it is kept.
var known struct {
	sync.Mutex
	m map[string]shown
}

// offered holds the picture files the page was told about, and only those can be
// fetched through this server.
var offeredFiles struct {
	sync.Mutex
	m map[string]bool
}

var tmdbFile = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}\.(jpg|png)$`)

func offerFile(path string) string {
	file := strings.TrimPrefix(path, "/")
	if !tmdbFile.MatchString(file) {
		return ""
	}
	offeredFiles.Lock()
	defer offeredFiles.Unlock()
	if offeredFiles.m == nil || len(offeredFiles.m) > 600 {
		offeredFiles.m = map[string]bool{}
	}
	offeredFiles.m[file] = true
	return file
}

func lookup(ctx context.Context, a API, kind string, id int) shown {
	key := fmt.Sprintf("%s:%d", kind, id)
	known.Lock()
	s, ok := known.m[key]
	known.Unlock()
	if ok {
		offerFile(s.Poster)
		offerFile(s.Backdrop)
		return s
	}
	var m struct {
		Title, Name  string
		ReleaseDate  string `json:"releaseDate"`
		FirstAirDate string `json:"firstAirDate"`
		PosterPath   string `json:"posterPath"`
		BackdropPath string `json:"backdropPath"`
	}
	if err := a.seerr(ctx, fmt.Sprintf("/%s/%d", kind, id), &m); err != nil {
		log.Printf("seerr %s: %v", key, err)
		return shown{Title: "Unknown title"}
	}
	s = shown{cmp.Or(m.Title, m.Name, "Unknown title"), yearOf(cmp.Or(m.ReleaseDate, m.FirstAirDate)), offerFile(m.PosterPath), offerFile(m.BackdropPath)}
	known.Lock()
	if known.m == nil || len(known.m) > 2000 {
		known.m = map[string]shown{}
	}
	known.m[key] = s
	known.Unlock()
	return s
}

func yearOf(date string) string {
	if len(date) >= 4 {
		return date[:4]
	}
	return ""
}

// fill names the requests, a few lookups at a time.
func fill(ctx context.Context, a API, raws []rawReq) []Req {
	out := make([]Req, len(raws))
	var wg sync.WaitGroup
	gate := make(chan struct{}, 6)
	for i, r := range raws {
		kind := "movie"
		if r.Type == "tv" {
			kind = "tv"
		}
		out[i] = Req{ID: r.ID, TMDB: r.Media.TMDB, Kind: kind, State: stateOf(r), By: cmp.Or(r.By.Display, r.By.Username, "Someone"),
			At: r.CreatedAt.UnixMilli(), FourK: r.Is4k, Seasons: len(r.Seasons)}
		wg.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			s := lookup(ctx, a, kind, r.Media.TMDB)
			out[i].Title, out[i].Year, out[i].Poster, out[i].Backdrop = s.Title, s.Year, s.Poster, s.Backdrop
		})
	}
	wg.Wait()
	return out
}

// ---------- The tile ----------

type counts struct {
	Total      int `json:"total"`
	Movie      int `json:"movie"`
	TV         int `json:"tv"`
	Pending    int `json:"pending"`
	Processing int `json:"processing"`
	Available  int `json:"available"`
	Declined   int `json:"declined"`
}

func (a API) counts(ctx context.Context) (c counts, err error) {
	err = a.seerr(ctx, "/request/count", &c)
	return
}

// seerrTile is what the home screen shows: the numbers, and with titles on, the
// request that most needs a look.
func seerrTile(a API) func(context.Context) ([]Stat, error) {
	return func(ctx context.Context) ([]Stat, error) {
		c, err := a.counts(ctx)
		if err != nil {
			return nil, err
		}
		stats := []Stat{
			{Label: "Waiting", Value: fmt.Sprint(c.Pending)}, {Label: "On the way", Value: fmt.Sprint(c.Processing)},
			{Label: "Available", Value: countText(c.Available)}, {Label: "Requests", Value: countText(c.Total)},
			{Label: "Movies", Value: countText(c.Movie)}, {Label: "Shows", Value: countText(c.TV)},
		}
		if !a.Titles {
			return stats, nil
		}
		// The one waiting longest, or else the newest.
		query := "take=1&sort=added&sortDirection=desc"
		if c.Pending > 0 {
			query = "take=1&filter=pending&sort=added&sortDirection=asc"
		}
		if raws, err := a.requests(ctx, query); err == nil && len(raws) > 0 {
			r := fill(ctx, a, raws)[0]
			stats = append(stats, Stat{Label: "Title", Value: r.Title}, Stat{Label: "By", Value: r.By}, Stat{Label: "State", Value: r.State})
			if art := cmp.Or(r.Backdrop, r.Poster); art != "" {
				stats = append(stats, Stat{Label: "Art", Value: art})
			}
		}
		return stats, nil
	}
}

// ---------- The page ----------

func seerrRequests(a API) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		c, err := a.counts(ctx)
		if err != nil {
			return nil, err
		}
		out := Requests{Total: c.Total, Movies: c.Movie, Shows: c.TV, Waiting: c.Pending, Working: c.Processing, Available: c.Available, Declined: c.Declined,
			Titles: a.Titles, Weeks: make([]int, weeks),
			Queue: []Req{}, Moving: []Req{}, Recent: []Req{}, People: []Person{}, Trending: []Pick{}} // never null in the JSON

		var wg sync.WaitGroup
		var waiting, moving, history []rawReq
		var cut bool // the history stops before the weeks do
		var oldest time.Time
		wg.Go(func() {
			var s struct {
				Version         string `json:"version"`
				UpdateAvailable bool   `json:"updateAvailable"`
			}
			if err := a.seerr(ctx, "/status", &s); err == nil {
				out.Version, out.Update = s.Version, s.UpdateAvailable
			}
		})
		wg.Go(func() {
			var s struct {
				Open int `json:"open"`
			}
			if err := a.seerr(ctx, "/issue/count", &s); err == nil {
				out.Issues = s.Open
			}
		})
		wg.Go(func() {
			// Pages of the newest requests until the weeks are covered.
			// ponytail: five pages, so a very busy server shows -1 for the oldest weeks.
			since := time.Now().AddDate(0, 0, -7*weeks)
			for skip := 0; skip < 500; skip += 100 {
				raws, err := a.requests(ctx, fmt.Sprintf("take=100&skip=%d&sort=added&sortDirection=desc", skip))
				if err != nil {
					log.Printf("seerr history: %v", err)
					break
				}
				history = append(history, raws...)
				if len(raws) < 100 || raws[len(raws)-1].CreatedAt.Before(since) {
					return
				}
				cut = skip == 400
			}
		})
		if a.Titles {
			wg.Go(func() { waiting, _ = a.requests(ctx, "take=12&filter=pending&sort=added&sortDirection=asc") })
			wg.Go(func() { moving, _ = a.requests(ctx, "take=12&filter=processing&sort=added&sortDirection=desc") })
			wg.Go(func() {
				var u struct {
					Results []struct {
						Display  string `json:"displayName"`
						Username string `json:"username"`
						Count    int    `json:"requestCount"`
					} `json:"results"`
				}
				if err := a.seerr(ctx, "/user?take=6&sort=requests", &u); err != nil {
					return
				}
				for _, p := range u.Results {
					if p.Count > 0 {
						out.People = append(out.People, Person{cmp.Or(p.Display, p.Username, "Someone"), p.Count})
					}
				}
			})
			wg.Go(func() {
				var t struct {
					Results []struct {
						ID           int    `json:"id"`
						Type         string `json:"mediaType"`
						Title, Name  string
						ReleaseDate  string `json:"releaseDate"`
						FirstAirDate string `json:"firstAirDate"`
						PosterPath   string `json:"posterPath"`
						Info         *struct {
							Status int `json:"status"`
						} `json:"mediaInfo"`
					} `json:"results"`
				}
				if err := a.seerr(ctx, "/discover/trending?page=1", &t); err != nil {
					return
				}
				for _, r := range t.Results {
					if (r.Type != "movie" && r.Type != "tv") || len(out.Trending) == 14 {
						continue
					}
					p := Pick{TMDB: r.ID, Kind: r.Type, Title: cmp.Or(r.Title, r.Name), Year: yearOf(cmp.Or(r.ReleaseDate, r.FirstAirDate)), Poster: offerFile(r.PosterPath)}
					if r.Info != nil {
						p.State = map[int]string{2: "waiting", 3: "working", 4: "partial", 5: "available"}[r.Info.Status]
					}
					out.Trending = append(out.Trending, p)
				}
			})
		}
		wg.Wait()

		now := time.Now()
		if len(history) > 0 {
			oldest = history[len(history)-1].CreatedAt
		}
		for _, r := range history {
			if i := int(now.Sub(r.CreatedAt) / (7 * 24 * time.Hour)); i >= 0 && i < weeks {
				out.Weeks[weeks-1-i]++
			}
		}
		if cut {
			for i := range out.Weeks {
				if now.Add(-time.Duration(weeks-i) * 7 * 24 * time.Hour).Before(oldest) {
					out.Weeks[i] = -1
				}
			}
		}
		if a.Titles {
			recent := history[:min(len(history), 16)]
			// One lookup pass for all three lists.
			all := fill(ctx, a, append(append(append([]rawReq{}, waiting...), moving...), recent...))
			out.Queue, out.Moving, out.Recent = all[:len(waiting)], all[len(waiting):len(waiting)+len(moving)], all[len(waiting)+len(moving):]
		}
		return out, nil
	}
}

// tmdbHandler passes a poster or backdrop that the page was told about.
func tmdbHandler(configPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		size, file := r.PathValue("size"), r.PathValue("file")
		offeredFiles.Lock()
		ok := offeredFiles.m[file]
		offeredFiles.Unlock()
		if err != nil || !cfg.Widgets.Jellyseerr.set() || !cfg.Widgets.Jellyseerr.Titles || !ok || (size != "w342" && size != "w780") {
			http.NotFound(w, r)
			return
		}
		passImage(w, r, tmdbImages+"/"+size+"/"+url.PathEscape(file), "", "")
	}
}
