package main

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The player streams a book from Audiobookshelf through this server, so the key
// never reaches the browser, and reports progress back like any other client.
// It is off unless widgets.audiobookshelf.player is true, because it writes to
// the account's listening history.

type track struct {
	Path, Mime string // Path is on Audiobookshelf
}

type playSession struct {
	tracks []track
	seen   time.Time
}

type Player struct {
	mu       sync.Mutex
	sessions map[string]*playSession
}

func newPlayer() *Player { return &Player{sessions: map[string]*playSession{}} }

const maxSessions = 8

var (
	trackPath = regexp.MustCompile(`^/api/items/[A-Za-z0-9_-]+/file/[0-9]+$`)
	mimeType  = regexp.MustCompile(`^audio/[a-z0-9.+-]+$`)
	sessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// playClient has no overall timeout, since a book streams for hours.
var playClient = &http.Client{
	Transport:     &http.Transport{ResponseHeaderTimeout: 20 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type Chapter struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Title string  `json:"title"`
}

type TrackInfo struct {
	Offset   float64 `json:"offset"`
	Duration float64 `json:"duration"`
}

type Opened struct {
	Session  string      `json:"session"`
	Title    string      `json:"title"`
	Author   string      `json:"author"`
	Duration float64     `json:"duration"`
	Start    float64     `json:"start"`
	Chapters []Chapter   `json:"chapters"`
	Tracks   []TrackInfo `json:"tracks"`
}

type progress struct {
	CurrentTime  float64 `json:"currentTime"`
	TimeListened float64 `json:"timeListened"`
	Duration     float64 `json:"duration"`
}

func (p progress) valid() bool {
	for _, n := range []float64{p.CurrentTime, p.TimeListened, p.Duration} {
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
			return false
		}
	}
	return p.TimeListened <= 7200 // a sync covers seconds, not hours
}

// forget drops sessions idle for half a day, and the oldest when full.
func (p *Player) add(id string, s *playSession) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range p.sessions {
		if time.Since(v.seen) > 12*time.Hour {
			delete(p.sessions, k)
		}
	}
	for len(p.sessions) >= maxSessions {
		oldest := ""
		for k, v := range p.sessions {
			if oldest == "" || v.seen.Before(p.sessions[oldest].seen) {
				oldest = k
			}
		}
		delete(p.sessions, oldest)
	}
	p.sessions[id] = s
}

func (p *Player) get(id string) *playSession {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.sessions[id]
	if s != nil {
		s.seen = time.Now()
	}
	return s
}

func (p *Player) drop(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.sessions, id)
}

// open starts a play session on Audiobookshelf and returns what the page needs.
func (p *Player) open(ctx context.Context, a API, item string) (Opened, int, string) {
	body := map[string]any{
		"deviceInfo":      map[string]string{"clientName": "Homelab Screen", "deviceId": "homelab-screen"},
		"forceDirectPlay": true, "forceTranscode": false, "mediaPlayer": "html5",
		"supportedMimeTypes": []string{"audio/flac", "audio/mpeg", "audio/mp4", "audio/x-m4a", "audio/x-m4b", "audio/m4b", "audio/aac", "audio/ogg", "audio/opus", "audio/webm", "audio/wav"},
	}
	var s struct {
		ID           string  `json:"id"`
		DisplayTitle string  `json:"displayTitle"`
		DisplayAuth  string  `json:"displayAuthor"`
		Duration     float64 `json:"duration"`
		CurrentTime  float64 `json:"currentTime"`
		Chapters     []Chapter
		AudioTracks  []struct {
			Duration    float64 `json:"duration"`
			StartOffset float64 `json:"startOffset"`
			ContentURL  string  `json:"contentUrl"`
			MimeType    string  `json:"mimeType"`
		} `json:"audioTracks"`
	}
	if err := a.send(ctx, "POST", "/api/items/"+url.PathEscape(item)+"/play", body, &s); err != nil {
		log.Printf("player: open %s: %v", item, err)
		return Opened{}, http.StatusBadGateway, "Audiobookshelf did not start the book. See the server log."
	}
	fail := func(status int, message string) (Opened, int, string) {
		// Don't leave the session open on Audiobookshelf.
		if sessionID.MatchString(s.ID) {
			a.send(ctx, "POST", "/api/session/"+s.ID+"/close", progress{CurrentTime: s.CurrentTime, Duration: s.Duration}, nil)
		}
		return Opened{}, status, message
	}
	if !sessionID.MatchString(s.ID) || len(s.AudioTracks) == 0 {
		return fail(http.StatusBadGateway, "Audiobookshelf sent no playable audio.")
	}
	out := Opened{Session: s.ID, Title: s.DisplayTitle, Author: s.DisplayAuth, Duration: s.Duration, Start: s.CurrentTime, Chapters: s.Chapters}
	if out.Chapters == nil {
		out.Chapters = []Chapter{}
	}
	ps := &playSession{seen: time.Now()}
	for _, t := range s.AudioTracks {
		if !trackPath.MatchString(t.ContentURL) {
			return fail(http.StatusUnprocessableEntity, "This book needs converting for the browser. Open it in Audiobookshelf.")
		}
		mime := t.MimeType
		if !mimeType.MatchString(mime) {
			mime = "audio/mpeg"
		}
		ps.tracks = append(ps.tracks, track{t.ContentURL, mime})
		out.Tracks = append(out.Tracks, TrackInfo{t.StartOffset, t.Duration})
	}
	p.add(s.ID, ps)
	return out, http.StatusOK, ""
}

func playerAPI(configPath string) (API, bool) {
	cfg, err := loadConfig(configPath)
	a := cfg.Widgets.Audiobookshelf
	return a, err == nil && a.set() && a.Player
}

func playerRoutes(mux *http.ServeMux, configPath string, p *Player) {
	protect := http.NewCrossOriginProtection()
	mux.Handle("POST /player/open", protect.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := playerAPI(configPath)
		var in struct {
			ID string `json:"id"`
		}
		if !ok || json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in) != nil || !itemID.MatchString(in.ID) {
			http.NotFound(w, r)
			return
		}
		opened, status, message := p.open(r.Context(), a, in.ID)
		if status != http.StatusOK {
			http.Error(w, message, status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(opened)
	})))

	mux.HandleFunc("GET /player/stream/{session}/{track}", func(w http.ResponseWriter, r *http.Request) {
		a, ok := playerAPI(configPath)
		s := p.get(r.PathValue("session"))
		var index int
		var err error
		if index, err = strconv.Atoi(r.PathValue("track")); !ok || s == nil || err != nil || index < 0 || index >= len(s.tracks) {
			http.NotFound(w, r)
			return
		}
		t := s.tracks[index]
		req, err := http.NewRequestWithContext(r.Context(), "GET", strings.TrimRight(a.URL, "/")+t.Path, nil)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		req.Header.Set("Authorization", "Bearer "+a.Key)
		for _, h := range []string{"Range", "If-Range"} {
			if v := r.Header.Get(h); v != "" {
				req.Header.Set(h, v)
			}
		}
		res, err := playClient.Do(req)
		if err != nil {
			if r.Context().Err() == nil {
				log.Printf("player: stream: %v", err)
			}
			http.Error(w, "unavailable", http.StatusBadGateway)
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent && res.StatusCode != http.StatusRequestedRangeNotSatisfiable {
			http.Error(w, "unavailable", http.StatusBadGateway)
			return
		}
		for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "Etag"} {
			if v := res.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.Header().Set("Content-Type", t.Mime)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-cache")
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
	})

	report := func(close bool) http.Handler {
		return protect.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a, ok := playerAPI(configPath)
			id := r.PathValue("session")
			var in progress
			if !ok || p.get(id) == nil || json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&in) != nil || !in.valid() {
				http.NotFound(w, r)
				return
			}
			action := "sync"
			if close {
				action = "close"
				defer p.drop(id)
			}
			if err := a.send(r.Context(), "POST", "/api/session/"+id+"/"+action, in, nil); err != nil {
				log.Printf("player: %s: %v", action, err)
				http.Error(w, "Audiobookshelf did not accept progress.", http.StatusBadGateway)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
	}
	mux.Handle("POST /player/sync/{session}", report(false))
	mux.Handle("POST /player/close/{session}", report(true))
}
