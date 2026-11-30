package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

const minPassword = 10

// Docker points at two socket proxies: one that can only read, one that can only
// start and stop. See docker-proxy.yml. The raw socket is never used here.
type Docker struct {
	Read     string `json:"read"`
	Control  string `json:"control"`
	Password string `json:"password"`
}

func (d Docker) enabled() bool { return d.Read != "" && d.Control != "" && d.Password != "" }

// directLAN reports whether the request came straight from the home network,
// not through the tunnel or another proxy. Requiring an IP (or localhost) as the
// Host also blocks DNS rebinding.
func directLAN(r *http.Request) bool {
	for _, h := range []string{"CF-Connecting-IP", "X-Forwarded-For", "Forwarded"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	private := func(a netip.Addr) bool {
		a = a.Unmap()
		return a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !private(peer.Addr()) {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && private(ip)
}

// ponytail: one global lock, so guessing is capped near 1/s across all clients.
// Someone on the LAN can stall logins; go per-client if that ever matters.
var loginLock sync.Mutex

func passwordOK(given, want string) bool {
	loginLock.Lock()
	defer loginLock.Unlock()
	g, w := sha256.Sum256([]byte(given)), sha256.Sum256([]byte(want))
	if subtle.ConstantTimeCompare(g[:], w[:]) == 1 {
		return true
	}
	time.Sleep(time.Second)
	return false
}

// guard lets a request through only with controls configured, from the LAN, and
// with the password (any username).
func guard(configPath string, next func(http.ResponseWriter, *http.Request, Config)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		if err != nil {
			log.Print(err)
			http.Error(w, "config error", http.StatusInternalServerError)
			return
		}
		if !cfg.Docker.enabled() {
			http.NotFound(w, r)
			return
		}
		if !directLAN(r) {
			message(w, http.StatusForbidden, "LAN only", "Container controls work only at home, when the dashboard is opened by the server's IP address.", "/")
			return
		}
		_, password, ok := r.BasicAuth()
		if !ok || !passwordOK(password, cfg.Docker.Password) {
			w.Header().Set("WWW-Authenticate", `Basic realm="containers", charset="UTF-8"`)
			http.Error(w, "password required", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		next(w, r, cfg)
	}
}

type Container struct {
	Name, Service, State, Status string
	look
}

// listContainers reports on the containers named in the config, and no others.
func listContainers(ctx context.Context, cfg Config) ([]Container, error) {
	var found []struct {
		Names         []string
		State, Status string
	}
	if err := (API{URL: cfg.Docker.Read}).get(ctx, "/containers/json?all=1", "", "", &found); err != nil {
		return nil, err
	}
	var out []Container
	for _, s := range cfg.Services {
		if s.Container == "" {
			continue
		}
		c := Container{Name: s.Container, Service: s.Name, State: "missing", Status: "Not found", look: lookFor(s)}
		for _, f := range found {
			for _, n := range f.Names {
				if n == "/"+s.Container {
					c.State, c.Status = f.State, f.Status
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

func containersPage(w http.ResponseWriter, r *http.Request, cfg Config) {
	list, err := listContainers(r.Context(), cfg)
	var buf bytes.Buffer
	if err == nil {
		running := 0
		for _, c := range list {
			if c.State == "running" {
				running++
			}
		}
		err = pages.ExecuteTemplate(&buf, "containers.html", map[string]any{"Title": cfg.Title, "Containers": list, "Running": running})
	}
	if err != nil {
		log.Printf("containers: %v", err)
		message(w, http.StatusBadGateway, "Cannot list containers", "Check that the Docker proxies are running, then see the server log.", "/")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

// Stopping can take a while, so this client waits longer than the widget one.
var dockerClient = &http.Client{Timeout: 90 * time.Second}

func containerAction(w http.ResponseWriter, r *http.Request, cfg Config) {
	name, action := r.PathValue("name"), r.PathValue("action")
	allowed := false
	for _, s := range cfg.Services {
		allowed = allowed || (name != "" && s.Container == name)
	}
	if !allowed || (action != "start" && action != "stop") {
		http.NotFound(w, r)
		return
	}
	target := strings.TrimRight(cfg.Docker.Control, "/") + "/containers/" + url.PathEscape(name) + "/" + action
	res, err := dockerClient.Post(target, "", nil)
	if err == nil {
		res.Body.Close()
		// 304 means it was already in that state.
		if res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusNotModified {
			err = fmt.Errorf("docker answered %s", res.Status)
		}
	}
	if err != nil {
		log.Printf("%s %s: %v", action, name, err)
		message(w, http.StatusBadGateway, "Could not "+action+" "+name, "Docker refused or did not answer. The server log has the reason.", "/containers")
		return
	}
	log.Printf("%s %s by %s", action, name, r.RemoteAddr)
	http.Redirect(w, r, "/containers", http.StatusSeeOther)
}

// message shows a styled error page with a way back.
func message(w http.ResponseWriter, status int, heading, text, back string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := pages.ExecuteTemplate(w, "message.html", map[string]string{"Heading": heading, "Text": text, "Back": back}); err != nil {
		log.Print(err)
	}
}

// containerRoutes registers the control pages. Cross-origin POSTs are refused so
// another site cannot use the browser's saved password.
func containerRoutes(mux *http.ServeMux, configPath string) {
	protect := http.NewCrossOriginProtection()
	mux.Handle("GET /containers", guard(configPath, containersPage))
	mux.Handle("POST /containers/{name}/{action}", protect.Handler(guard(configPath, containerAction)))
}
