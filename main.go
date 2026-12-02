// homelab-screen: one page of links that picks LAN or public URLs per visitor.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

type Service struct {
	Name   string `json:"name"`
	Group  string `json:"group"`
	Local  string `json:"local"`
	Public string `json:"public"`
	// Container is the Docker container that may be started and stopped.
	Container string `json:"container"`
	// Icon is a bundled logo name or an image URL; the service name is the default.
	Icon string `json:"icon"`
}

type Config struct {
	Title    string    `json:"title"`
	Services []Service `json:"services"`
	Widgets  struct {
		Audiobookshelf API `json:"audiobookshelf"`
		Immich         API `json:"immich"`
		Jellyfin       API `json:"jellyfin"`
	} `json:"widgets"`
	Docker Docker `json:"docker"`
	// Disks are mount points shown in the server room; "/" by default.
	Disks []string `json:"disks"`
	// Notify is an ntfy topic, Discord webhook or similar URL for alerts.
	Notify string `json:"notify"`
}

type Link struct {
	Name, URL, Host          string
	Local, Public, Container string
	look
}

type Group struct {
	Name, Icon string
	Links      []Link
}

// loadConfig runs on every request, so edits show on refresh without a restart.
func loadConfig(path string) (Config, error) {
	var c Config
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields() // catch typos like "pubic"
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if n := c.Notify; n != "" && !strings.HasPrefix(n, "https://") && !strings.HasPrefix(n, "http://") {
		return c, fmt.Errorf("%s: notify must be an http or https URL", path)
	}
	if p := c.Docker.Password; p != "" && len(p) < minPassword {
		return c, fmt.Errorf("%s: docker.password needs at least %d characters", path, minPassword)
	}
	return c, nil
}

// groups keeps config order. At home a missing local URL falls back to public;
// away, a service with no public URL is listed without a link.
func groups(services []Service, local bool) []Group {
	var out []Group
	index := map[string]int{}
	for _, s := range services {
		url := s.Public
		if local && s.Local != "" {
			url = s.Local
		}
		i, ok := index[s.Group]
		if !ok {
			i = len(out)
			index[s.Group] = i
			out = append(out, Group{Name: s.Group, Icon: groupIcon(s.Group)})
		}
		_, host, _ := strings.Cut(url, "://")
		host, _, _ = strings.Cut(host, "/")
		out[i].Links = append(out[i].Links, Link{s.Name, url, host, s.Local, s.Public, s.Container, lookFor(s)})
	}
	return out
}

// isLocal reports whether the visitor is on the home network.
// peer is the TCP peer; cfIP is the CF-Connecting-IP header; home holds this
// network's public addresses.
func isLocal(peer netip.Addr, cfIP string, home []netip.Addr) bool {
	peer = peer.Unmap()
	if cfIP == "" {
		return peer.IsLoopback() || peer.IsPrivate() || peer.IsLinkLocalUnicast()
	}
	// Only cloudflared on this machine may speak for a visitor.
	if !peer.IsLoopback() {
		return false
	}
	visitor, err := netip.ParseAddr(cfIP)
	if err != nil {
		return false
	}
	visitor = visitor.Unmap()
	for _, h := range home {
		if visitor == h {
			return true
		}
		// IPv6 devices each have their own address; the /64 is the household.
		// ponytail: assumes one /64 for the LAN, widen if VLANs use several.
		if visitor.Is6() && h.Is6() {
			if p, err := h.Prefix(64); err == nil && p.Contains(visitor) {
				return true
			}
		}
	}
	return false
}

// publicIP asks Cloudflare which address we come from, over tcp4 or tcp6.
func publicIP(network string) (netip.Addr, error) {
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			},
		},
	}
	res, err := client.Get("https://cloudflare.com/cdn-cgi/trace")
	if err != nil {
		return netip.Addr{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	if err != nil {
		return netip.Addr{}, err
	}
	for line := range strings.Lines(string(body)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ip="); ok {
			return netip.ParseAddr(v)
		}
	}
	return netip.Addr{}, fmt.Errorf("no ip in trace response (%s)", res.Status)
}

// watchHome refreshes the home addresses, keeping the last good one per family.
func watchHome(home *atomic.Pointer[[]netip.Addr]) {
	last := map[string]netip.Addr{}
	for {
		for _, network := range []string{"tcp4", "tcp6"} {
			if ip, err := publicIP(network); err == nil {
				if last[network] != ip {
					log.Printf("home %s address: %s", network, ip)
				}
				last[network] = ip
			} else if !last[network].IsValid() {
				log.Printf("no %s address yet: %v", network, err)
			}
		}
		var list []netip.Addr
		for _, ip := range last {
			list = append(list, ip)
		}
		home.Store(&list)
		time.Sleep(5 * time.Minute)
	}
}

func handler(configPath string, home *atomic.Pointer[[]netip.Addr]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// ?net=local|public pins the choice in a cookie, ?net=auto clears it.
		mode := ""
		if c, err := r.Cookie("net"); err == nil {
			mode = c.Value
		}
		if q := r.URL.Query().Get("net"); q != "" {
			mode = q
			c := &http.Cookie{Name: "net", Value: q, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode}
			if q != "local" && q != "public" {
				c.MaxAge = -1
			}
			http.SetCookie(w, c)
		}

		var local bool
		switch mode {
		case "local":
			local = true
		case "public":
			local = false
		default:
			mode = "auto"
			peer, err := netip.ParseAddrPort(r.RemoteAddr)
			var addrs []netip.Addr
			if p := home.Load(); p != nil {
				addrs = *p
			}
			local = err == nil && isLocal(peer.Addr(), r.Header.Get("CF-Connecting-IP"), addrs)
		}

		cfg, err := loadConfig(configPath)
		var buf bytes.Buffer
		if err == nil {
			err = pages.ExecuteTemplate(&buf, "index.html", map[string]any{
				"Title":    cfg.Title,
				"Mode":     mode,
				"Local":    local,
				"Groups":   groups(cfg.Services, local),
				"Widgets":  widgets(cfg, nil),
				"Count":    len(cfg.Services),
				"Controls": cfg.Docker.enabled() && directLAN(r, cfg.Docker.Hosts),
				"Docker":   cfg.Docker.enabled(),
			})
		}
		if err != nil {
			log.Print(err)
			http.Error(w, "config error, see server log", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		buf.WriteTo(w)
	}
}

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	addr := flag.String("addr", ":7070", "listen address")
	configPath := flag.String("config", "config.json", "path to config file")
	statePath := flag.String("state", "state.json", "where uptime history is kept")
	every := flag.Duration("interval", 30*time.Second, "time between up/down checks")
	showVersion := flag.Bool("version", false, "print the version and exit")
	testNotify := flag.Bool("test-notify", false, "send a test alert and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("homelab-screen", version)
		return
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatal(err)
	}
	if *testNotify {
		if cfg.Notify == "" {
			log.Fatal("set \"notify\" in the config first")
		}
		if err := notify(context.Background(), cfg.Notify, cfg.Title, "👋 Test alert: notifications work"); err != nil {
			log.Fatal(err)
		}
		log.Print("test alert sent")
		return
	}
	if *every < time.Second {
		log.Fatal("-interval must be at least 1s")
	}
	player := newPlayer()
	monitor := newMonitor(*statePath)
	go monitor.run(*configPath, *every)
	home := &atomic.Pointer[[]netip.Addr]{}
	go watchHome(home)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", handler(*configPath, home))
	mux.Handle("GET /static/", staticHandler())
	mux.HandleFunc("GET /status", statusHandler(monitor))
	mux.HandleFunc("GET /covers/{id}", coverHandler(*configPath))
	mux.HandleFunc("GET /widgets/{id}", widgetHandler(*configPath, monitor))
	containerRoutes(mux, *configPath)
	playerRoutes(mux, *configPath, player)
	server := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("homelab-screen %s listening on %s", version, *addr)
	log.Fatal(server.ListenAndServe())
}
