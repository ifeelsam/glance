package main

// Unsplash photos as the page's background. The key stays on the server, which asks
// Unsplash for one photo a day per topic. The browser then loads that picture from
// Unsplash's own address and shows the photographer's credit, as Unsplash's API
// rules ask: pictures must be hotlinked, credited, and a download counted.

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

var unsplashAPI = cmp.Or(os.Getenv("HOMELAB_SCREEN_UNSPLASH"), "https://api.unsplash.com") // the variable is for tests

// Unsplash is the widget's config. Create a key at unsplash.com/developers.
type Unsplash struct {
	Key string `json:"key"`
	// Credit shows the photographer's name in the corner. It is on unless set to
	// false. Unsplash's API rules ask for it, so turning it off is a choice made
	// for one's own server.
	Credit *bool `json:"credit"`
}

func (u Unsplash) credit() bool { return u.Credit == nil || *u.Credit }

type UnsplashPhoto struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Colour string `json:"colour"`
	Name   string `json:"name"`
	Link   string `json:"link"`  // the photographer
	Photo  string `json:"photo"` // the picture's page
	Home   string `json:"home"`
	Credit bool   `json:"credit"` // whether the page shows the name above
}

var unsplashCache struct {
	sync.Mutex
	day   map[string]int64 // topic -> day it was picked
	last  map[string]time.Time
	photo map[string]UnsplashPhoto
}

// The same photo all day, unless you ask for another, and never more than one
// request per topic every few seconds: free keys are allowed 50 an hour.
const unsplashEvery = 5 * time.Second

var unsplashNow = time.Now

func unsplashPhoto(ctx context.Context, key, topic string, another bool) (UnsplashPhoto, error) {
	c := &unsplashCache
	c.Lock()
	defer c.Unlock()
	if c.photo == nil {
		c.day, c.last, c.photo = map[string]int64{}, map[string]time.Time{}, map[string]UnsplashPhoto{}
	}
	now := unsplashNow()
	today := now.Unix() / 86400
	have, ok := c.photo[topic]
	fresh := ok && c.day[topic] == today
	if fresh && (!another || now.Sub(c.last[topic]) < unsplashEvery) {
		return have, nil
	}
	if len(c.photo) > 50 {
		c.day, c.last, c.photo = map[string]int64{}, map[string]time.Time{}, map[string]UnsplashPhoto{}
	}

	q := url.Values{"orientation": {"landscape"}, "content_filter": {"high"}}
	if topic != "" {
		q.Set("query", topic)
	}
	var raw struct {
		ID    string `json:"id"`
		Color string `json:"color"`
		URLs  struct {
			Raw     string `json:"raw"`
			Regular string `json:"regular"`
		} `json:"urls"`
		Links struct {
			HTML     string `json:"html"`
			Download string `json:"download_location"`
		} `json:"links"`
		User struct {
			Name  string `json:"name"`
			Links struct {
				HTML string `json:"html"`
			} `json:"links"`
		} `json:"user"`
	}
	a := API{URL: unsplashAPI, Key: key}
	if err := a.get(ctx, "/photos/random?"+q.Encode(), "Authorization", "Client-ID "+key, &raw); err != nil {
		if fresh {
			return have, nil // keep today's picture rather than show an error
		}
		return UnsplashPhoto{}, err
	}
	img := cmp.Or(raw.URLs.Regular, raw.URLs.Raw)
	if raw.URLs.Raw != "" && strings.HasPrefix(raw.URLs.Raw, "https://images.unsplash.com/") {
		img = raw.URLs.Raw + "&w=1920&q=80&fit=max&auto=format"
	}
	utm := "utm_source=glance&utm_medium=referral"
	p := UnsplashPhoto{ID: raw.ID, URL: img, Colour: raw.Color, Name: raw.User.Name, Link: withUTM(raw.User.Links.HTML, utm), Photo: withUTM(raw.Links.HTML, utm), Home: "https://unsplash.com/?" + utm}
	c.photo[topic], c.day[topic], c.last[topic] = p, today, now

	// A photo that is shown counts as a download. Only Unsplash's own address is called.
	if d := raw.Links.Download; strings.HasPrefix(d, unsplashAPI+"/photos/") {
		go func() {
			if err := (API{URL: unsplashAPI, Key: key}).get(context.Background(), strings.TrimPrefix(d, unsplashAPI), "Authorization", "Client-ID "+key, &struct{}{}); err != nil {
				log.Printf("unsplash: counting the download: %v", err)
			}
		}()
	}
	return p, nil
}

func withUTM(link, utm string) string {
	if link == "" || !strings.HasPrefix(link, "https://unsplash.com/") {
		return "https://unsplash.com/?" + utm
	}
	return link + map[bool]string{true: "&", false: "?"}[strings.Contains(link, "?")] + utm
}

func unsplashHandler(configPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		key := cfg.Widgets.Unsplash.Key
		if err != nil || key == "" {
			http.NotFound(w, r)
			return
		}
		topic := strings.TrimSpace(r.URL.Query().Get("query"))
		if len(topic) > 60 {
			topic = topic[:60]
		}
		p, err := unsplashPhoto(r.Context(), key, topic, r.URL.Query().Get("new") == "1")
		if err != nil {
			log.Printf("unsplash: %v", err)
			problem(w, http.StatusBadGateway, "Unsplash did not answer. Check the key, and that it has not used its 50 requests this hour.")
			return
		}
		p.Credit = cfg.Widgets.Unsplash.credit() // read each time, so it follows the config
		jsonOut(w, http.StatusOK, p)
	}
}
