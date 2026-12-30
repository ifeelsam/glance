package main

// Telling you when a newer release exists. Off unless "updateCheck" is true in the
// config, because it is the one place Glance would phone out on its own: it asks
// GitHub for the latest release once every twelve hours. Nothing about your setup is
// sent, only the request itself and the name "homelab-screen" with its version.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

var releasesURL = cmp.Or(os.Getenv("HOMELAB_SCREEN_RELEASES"), "https://api.github.com/repos/ifeelsam/glance/releases/latest") // the variable is for tests

const releaseEvery = 12 * time.Hour

var release struct {
	sync.Mutex
	tag  string
	at   time.Time
	busy bool
}

// semver reads v1.2.3 (anything after the numbers is ignored). ok is false for
// "dev" and for anything else that is not a release.
func semver(v string) (n [3]int, ok bool) {
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	if len(parts) != 3 {
		return n, false
	}
	for i, p := range parts {
		digits := p
		if j := strings.IndexFunc(p, func(r rune) bool { return r < '0' || r > '9' }); j >= 0 {
			digits = p[:j]
		}
		x, err := strconv.Atoi(digits)
		if err != nil {
			return n, false
		}
		n[i] = x
	}
	return n, true
}

// newer says whether tag is a later release than have.
func newer(have, tag string) bool {
	a, ok1 := semver(have)
	b, ok2 := semver(tag)
	if !ok1 || !ok2 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return b[i] > a[i]
		}
	}
	return false
}

// fetchLatest asks GitHub for the latest release's tag. GitHub wants a User-Agent.
func fetchLatest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", releasesURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "homelab-screen/"+version)
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := apiClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", releasesURL, res.Status)
	}
	var r struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&r); err != nil {
		return "", err
	}
	return r.Tag, nil
}

// newerRelease returns the tag of a newer release, or "". It never waits for the
// network: a stale answer starts a refresh in the background.
func newerRelease(enabled bool) string {
	if !enabled {
		return ""
	}
	release.Lock()
	tag, stale, busy := release.tag, time.Since(release.at) > releaseEvery, release.busy
	if stale && !busy {
		release.busy = true
	}
	release.Unlock()
	if stale && !busy {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			tag, err := fetchLatest(ctx)
			release.Lock()
			defer release.Unlock()
			release.busy, release.at = false, time.Now()
			if err != nil {
				log.Printf("update check: %v", err)
				return
			}
			release.tag = tag
		}()
	}
	if newer(version, tag) {
		return tag
	}
	return ""
}

// welcome is true on a fresh install, where the only tile is the starter one.
func welcome(c Config) bool {
	return len(c.Services) == 1 && c.Services[0].Name == "Homelab Screen" && c.Services[0].Group == "Start here"
}
