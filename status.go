package main

import (
	"context"
	"crypto/tls"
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
	// Public is how the public link answers when a service has both links:
	// "up", "down", "unseen" if it never answered, or "" if there is no second link.
	Public string `json:"public"`
	// Filled in by the monitor.
	Since int64     `json:"since"`
	Day   float64   `json:"day"`   // percent up over 24 hours, -1 unknown
	Month float64   `json:"month"` // percent up over 30 days, -1 unknown
	Bars  []float64 `json:"bars"`  // half hours, oldest first, -1 unknown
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

// checkAll checks every service at once, preferring the LAN address. A service
// with both links has its public one checked too: a dead tunnel would otherwise
// look fine from here.
func checkAll(ctx context.Context, services []Service) []Status {
	out := []Status{}
	var targets, public []string
	for _, s := range services {
		target := s.Local
		if target == "" {
			target = s.Public
		}
		if target != "" {
			out = append(out, Status{Name: s.Name})
			targets = append(targets, target)
			if target == s.Public {
				public = append(public, "")
			} else {
				public = append(public, s.Public)
			}
		}
	}
	var wg sync.WaitGroup
	for i := range out {
		wg.Go(func() { out[i].Up, out[i].MS = ping(ctx, targets[i]) })
		if public[i] != "" {
			wg.Go(func() {
				out[i].Public = "down"
				if up, _ := ping(ctx, public[i]); up {
					out[i].Public = "up"
				}
			})
		}
	}
	wg.Wait()
	return out
}
