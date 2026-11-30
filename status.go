package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"time"
)

type Status struct {
	Name string `json:"name"`
	Up   bool   `json:"up"`
	MS   int64  `json:"ms"`
}

func checkClient(insecure bool) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{InsecureSkipVerify: insecure}
	return &http.Client{
		Timeout:       4 * time.Second,
		Transport:     t,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// LAN apps often use self-signed certificates. Nothing secret is sent by a
// check, so they are accepted for private addresses only.
var strictCheck, lanCheck = checkClient(false), checkClient(true)

// ping asks one URL. Any answer below 500 means the app is there: a login
// redirect or 401 is still a running app.
func ping(ctx context.Context, target string) (bool, int64) {
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return false, 0
	}
	client := strictCheck
	if u, err := url.Parse(target); err == nil {
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && (ip.IsPrivate() || ip.IsLoopback()) {
			client = lanCheck
		}
	}
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return false, 0
	}
	res.Body.Close()
	return res.StatusCode < 500, time.Since(start).Milliseconds()
}

// checkAll checks every service at once, preferring the LAN address.
func checkAll(ctx context.Context, services []Service) []Status {
	out := []Status{}
	var targets []string
	for _, s := range services {
		target := s.Local
		if target == "" {
			target = s.Public
		}
		if target != "" {
			out = append(out, Status{Name: s.Name})
			targets = append(targets, target)
		}
	}
	var wg sync.WaitGroup
	for i := range out {
		wg.Go(func() { out[i].Up, out[i].MS = ping(ctx, targets[i]) })
	}
	wg.Wait()
	return out
}

// statusHandler caches results briefly so many open tabs do not multiply checks.
func statusHandler(configPath string) http.HandlerFunc {
	var mu sync.Mutex
	var at time.Time
	var last []Status
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		if err != nil {
			log.Print(err)
			http.Error(w, "config error", http.StatusInternalServerError)
			return
		}
		mu.Lock()
		if time.Since(at) > 20*time.Second {
			// Not the request's context: a closed tab must not cache everything as down.
			last, at = checkAll(context.Background(), cfg.Services), time.Now()
		}
		result := last
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(result)
	}
}
