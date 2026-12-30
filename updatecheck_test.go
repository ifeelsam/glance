package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		have, tag string
		want      bool
	}{{"v0.12.1", "v0.13.0", true}, {"v0.12.1", "v0.12.2", true}, {"v0.12.1", "v1.0.0", true}, {"v0.12.1", "v0.12.1", false},
		{"v0.12.1", "v0.12.0", false}, {"v0.9.1", "v0.10.0", true}, {"v0.12.1", "v0.9.9", false}, {"dev", "v9.0.0", false}, {"v0.1.0", "nightly", false}, {"v0.1.0-rc1", "v0.1.0", false}} {
		if got := newer(c.have, c.tag); got != c.want {
			t.Errorf("newer(%q, %q) = %v, want %v", c.have, c.tag, got, c.want)
		}
	}
}

func TestUpdateCheck(t *testing.T) {
	var asked atomic.Int32
	var agent atomic.Value
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		agent.Store(r.Header.Get("User-Agent"))
		w.Write([]byte(`{"tag_name":"v9.9.9"}`))
	}))
	defer s.Close()
	oldURL, oldVersion := releasesURL, version
	releasesURL, version = s.URL, "v0.12.1"
	defer func() { releasesURL, version = oldURL, oldVersion }()

	if got := newerRelease(false); got != "" || asked.Load() != 0 {
		t.Fatal("off means off: nothing asked, nothing said", got, asked.Load())
	}
	newerRelease(true) // starts the lookup, and does not wait for it
	var got string
	for i := 0; i < 50 && got == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		got = newerRelease(true)
	}
	if got != "v9.9.9" {
		t.Fatalf("got %q", got)
	}
	if a, _ := agent.Load().(string); !strings.HasPrefix(a, "homelab-screen/") {
		t.Errorf("GitHub wants a User-Agent: %q", a)
	}
	newerRelease(true)
	newerRelease(true)
	if asked.Load() != 1 {
		t.Errorf("asked %d times, should be once in twelve hours", asked.Load())
	}
	version = "v9.9.9"
	if newerRelease(true) != "" {
		t.Error("up to date says nothing")
	}
}

func TestWelcome(t *testing.T) {
	starter := Config{Services: []Service{{Name: "Homelab Screen", Group: "Start here"}}}
	if !welcome(starter) || welcome(Config{}) || welcome(Config{Services: []Service{{Name: "Jellyfin", Group: "Media"}}}) ||
		welcome(Config{Services: append(starter.Services, Service{Name: "Jellyfin"})}) {
		t.Error("only the untouched starter config gets the welcome")
	}
}
