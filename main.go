// homelab-screen: one page of links that picks LAN or public URLs per visitor.
package main

import (
	"bytes"
	"cmp"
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
	"path/filepath"
	"slices"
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
	// Added marks a service put on the page with "Add to page", not in the config.
	Added bool `json:"-"`
}

type Config struct {
	Title    string    `json:"title"`
	Services []Service `json:"services"`
	Widgets  struct {
		Audiobookshelf API      `json:"audiobookshelf"`
		Immich         API      `json:"immich"`
		Jellyfin       API      `json:"jellyfin"`
		Jellyseerr     API      `json:"jellyseerr"`
		Unsplash       Unsplash `json:"unsplash"`
	} `json:"widgets"`
	Docker Docker `json:"docker"`
	// Disks are mount points shown in the server room; "/" by default.
	Disks []string `json:"disks"`
	// Notify is an ntfy topic, Discord webhook or similar URL for alerts.
	Notify string `json:"notify"`
	// UpdateCheck asks GitHub, twice a day, whether a newer release exists, and says
	// so at the foot of the page. Off by default.
	UpdateCheck bool `json:"updateCheck"`
	// Files are folders the Files page may browse, read only. Absolute paths.
	Files []string `json:"files"`
	// FilesWritable are the folders, each also listed in files, where paired devices
	// may upload, rename and delete. Everything else stays read only.
	FilesWritable []string `json:"filesWritable"`
}

// Link is one tile on the page.
type Link struct {
	Name, URL, Group         string
	Local, Public, Container string
	// Live is the widget this tile shows, "" for a plain launcher tile.
	Live  string
	Added bool
	look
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
	for _, f := range c.Files {
		if !filepath.IsAbs(f) {
			return c, fmt.Errorf("%s: files must be absolute paths, such as \"/srv/media\" (got %q)", path, f)
		}
	}
	for _, f := range c.FilesWritable {
		if !slices.Contains(c.Files, f) {
			return c, fmt.Errorf("%s: filesWritable folder %q must also be listed in files", path, f)
		}
	}
	if a := extra.Load(); a != nil { // see Monitor.addService
		for _, s := range *a {
			if !slices.ContainsFunc(c.Services, func(x Service) bool { return x.Container == s.Container || x.Name == s.Name }) {
				s.Added = true
				c.Services = append(c.Services, s)
			}
		}
	}
	if a := c.Docker.Away; a != "" && a != "off" && a != "passkey" {
		return c, fmt.Errorf("%s: docker.away must be \"off\" or \"passkey\"", path)
	}
	return c, nil
}

// sameAPI names the apps that Jellyseerr's widget also serves.
var sameAPI = map[string]string{"seerr": "jellyseerr", "overseerr": "jellyseerr"}

// links keeps config order. At home a missing local URL falls back to public;
// away, a service with no public URL is listed without a link. live holds the
// widgets that are set up.
func links(services []Service, local bool, live map[string]bool) []Link {
	var out []Link
	for _, s := range services {
		url := s.Public
		if local && s.Local != "" {
			url = s.Local
		}
		l := Link{Name: s.Name, URL: url, Group: s.Group, Local: s.Local, Public: s.Public, Container: s.Container, Added: s.Added, look: lookFor(s)}
		kind := cmp.Or(sameAPI[l.App], l.App)
		if live[kind] {
			l.Live = kind
			live[kind] = false // a second copy of an app stays a plain tile
		}
		out = append(out, l)
	}
	return out
}

// rest is how many of a phone's four columns are left after the last app, for
// the server tile to fill. It needs at least two.
func rest(list []Link, files bool) int {
	cells := 0
	if files {
		cells++ // the Files tile
	}
	for _, l := range list {
		switch l.Live {
		case "":
			cells++
		case "audiobookshelf": // a whole row
		default:
			cells += 2
		}
	}
	if left := 4 - cells%4; left > 1 {
		return left
	}
	return 4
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

// where decides which links a visitor gets. mode is "local" or "public" when
// pinned by the cookie, else "auto"; detected is what auto would pick.
func where(r *http.Request, home *atomic.Pointer[[]netip.Addr]) (mode string, local, detected bool) {
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		var addrs []netip.Addr
		if p := home.Load(); p != nil {
			addrs = *p
		}
		detected = isLocal(peer.Addr(), r.Header.Get("CF-Connecting-IP"), addrs)
	}
	if c, err := r.Cookie("net"); err == nil && (c.Value == "local" || c.Value == "public") {
		return c.Value, c.Value == "local", detected
	}
	return "auto", detected, detected
}

// pin handles ?net=local|public, which pins the choice in a cookie, and
// ?net=auto, which clears it. It redirects so that a reload or a bookmark does
// not pin it again.
func pin(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query().Get("net")
	if q == "" {
		return false
	}
	c := &http.Cookie{Name: "net", Value: q, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if q != "local" && q != "public" {
		c.Value, c.MaxAge = "", -1
	}
	http.SetCookie(w, c)
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return true
}

// render writes a page, or an error if the config or template is broken.
func render(w http.ResponseWriter, name string, data map[string]any, err error) {
	var buf bytes.Buffer
	if err == nil {
		err = pages.ExecuteTemplate(&buf, name, data)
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

func handler(configPath string, home *atomic.Pointer[[]netip.Addr], m *Monitor) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pin(w, r) {
			return
		}
		mode, local, detected := where(r, home)
		cfg, err := loadConfig(configPath)
		list := links(cfg.Services, local, cfg.live())
		render(w, "index.html", map[string]any{
			"Title":    cfg.Title,
			"Version":  version,
			"Newer":    newerRelease(cfg.UpdateCheck),
			"Welcome":  welcome(cfg),
			"Mode":     mode,
			"Local":    local,
			"Detected": detected,
			"Links":    list,
			"Rest":     rest(list, len(cfg.Files) > 0),
			"Files":    len(cfg.Files) > 0,
			"Memory":   cfg.Docker.Read != "",
			"Photos":   cfg.Widgets.Immich.set() && cfg.Widgets.Immich.Photos,
			"Backdrop": cfg.Widgets.Immich.set() && cfg.Widgets.Immich.Background,
			"Unsplash": cfg.Widgets.Unsplash.Key != "",
			"Status":   m.last(),
			"Control":  cfg.Docker.enabled(),
			"Docker":   cfg.Docker.Read != "",
		}, err)
	}
}

// listeningPage is the listening room, opened from the Audiobookshelf tile.
func listeningPage(configPath string, home *atomic.Pointer[[]netip.Addr]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, local, _ := where(r, home)
		cfg, err := loadConfig(configPath)
		if err == nil && !cfg.Widgets.Audiobookshelf.set() {
			message(w, http.StatusNotFound, "The listening room is not set up", "Add the url and key of your Audiobookshelf to widgets in the config file.", "/")
			return
		}
		app := ""
		for _, l := range links(cfg.Services, local, cfg.live()) {
			if l.Live == "audiobookshelf" {
				app = l.URL
			}
		}
		render(w, "listening.html", map[string]any{"Title": cfg.Title, "App": app}, err)
	}
}

// filesPage is the file browser's shell. The listing itself needs a paired device.
func filesPage(configPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		if err == nil && len(cfg.Files) == 0 {
			message(w, http.StatusNotFound, "Files are not set up", "List the folders to browse in the config file, for example \"files\": [\"/srv/media\"]. See SETUP.md.", "/")
			return
		}
		render(w, "files.html", map[string]any{"Title": cfg.Title}, err)
	}
}

// requestsPage is the request desk, opened from the Jellyseerr tile.
func requestsPage(configPath string, home *atomic.Pointer[[]netip.Addr]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, local, _ := where(r, home)
		cfg, err := loadConfig(configPath)
		if err == nil && !cfg.Widgets.Jellyseerr.set() {
			message(w, http.StatusNotFound, "The request desk is not set up", "Add the url and key of your Jellyseerr to widgets in the config file.", "/")
			return
		}
		app := ""
		for _, l := range links(cfg.Services, local, cfg.live()) {
			if l.Live == "jellyseerr" {
				app = l.URL
			}
		}
		render(w, "requests.html", map[string]any{"Title": cfg.Title, "App": app}, err)
	}
}

// netHandler tells an already open page which links it should be showing, so a
// phone that leaves the house does not keep the LAN ones.
func netHandler(home *atomic.Pointer[[]netip.Addr]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, local, _ := where(r, home)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(map[string]bool{"local": local})
	}
}

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	addr := flag.String("addr", ":7070", "listen address")
	configPath := flag.String("config", "config.json", "path to config file")
	statePath := flag.String("state", "state.json", "where uptime history is kept")
	devicesPath := flag.String("devices", "", "where paired devices and passkeys are kept (default: devices.json next to -state)")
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
	if cfg.Docker.Password != "" {
		log.Print("docker.password is no longer used: pair your devices from the control center instead (see README, \"Paired devices\"). You can delete it from the config.")
	}
	if *devicesPath == "" {
		*devicesPath = filepath.Join(filepath.Dir(*statePath), "devices.json")
	}
	keys, err := openKeyring(*devicesPath)
	if err != nil {
		log.Fatal(err)
	}
	player := newPlayer()
	monitor := newMonitor(*statePath)
	go monitor.run(*configPath, *every)
	go watchCPU(context.Background())
	home := &atomic.Pointer[[]netip.Addr]{}
	go watchHome(home)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", handler(*configPath, home, monitor))
	mux.HandleFunc("GET /listening", listeningPage(*configPath, home))
	mux.HandleFunc("GET /requests", requestsPage(*configPath, home))
	mux.HandleFunc("GET /net", netHandler(home))
	mux.Handle("GET /static/", staticHandler())
	mux.HandleFunc("GET /status", statusHandler(monitor))
	mux.HandleFunc("GET /covers/{id}", coverHandler(*configPath))
	mux.HandleFunc("GET /photos/{id}", photoHandler(*configPath))
	mux.HandleFunc("GET /bg/unsplash", unsplashHandler(*configPath))
	mux.HandleFunc("GET /bg/immich/albums", background(*configPath, bgAlbums))
	mux.HandleFunc("GET /bg/immich/list", background(*configPath, bgList))
	mux.HandleFunc("GET /bg/immich/{id}", bgImage(*configPath))
	mux.HandleFunc("GET /art/jellyfin/{id}", artHandler(*configPath))
	mux.HandleFunc("GET /tmdb/{size}/{file}", tmdbHandler(*configPath))
	mux.HandleFunc("GET /widgets/{id}", widgetHandler(*configPath, monitor))
	g := &gate{config: *configPath, keys: keys, homes: home}
	containerRoutes(mux, g, monitor.expect, monitor)
	fileRoutes(mux, g)
	mux.HandleFunc("GET /files", filesPage(*configPath))
	playerRoutes(mux, *configPath, player)
	server := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("homelab-screen %s listening on %s", version, *addr)
	log.Fatal(server.ListenAndServe())
}
