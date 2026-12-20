package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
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
	// Hosts are extra names, such as the server's hostname, that controls accept
	// besides IP addresses and localhost.
	Hosts []string `json:"hosts"`
}

func (d Docker) enabled() bool { return d.Read != "" && d.Control != "" && d.Password != "" }

// directLAN reports whether the request came straight from the home network,
// not through the tunnel or another proxy. Requiring an IP, localhost or a listed
// name as the Host also blocks DNS rebinding.
func directLAN(r *http.Request, hosts []string) bool {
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
	if host == "localhost" || slices.ContainsFunc(hosts, func(h string) bool { return h != "" && strings.EqualFold(h, host) }) {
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
		if !directLAN(r, cfg.Docker.Hosts) {
			message(w, http.StatusForbidden, "LAN only", "Container controls work only at home, opened by the server's IP address or a name listed in docker.hosts.", "/")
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

// allowed reports whether the config names this container.
func allowed(cfg Config, name string) bool {
	return name != "" && slices.ContainsFunc(cfg.Services, func(s Service) bool { return s.Container == name })
}

// control asks Docker to start or stop a container. Restart is a stop followed by
// a start, so the control proxy needs no further permission.
func control(cfg Config, name, action string) error {
	steps := map[string][]string{"start": {"start"}, "stop": {"stop"}, "restart": {"stop", "start"}}[action]
	for _, step := range steps {
		target := strings.TrimRight(cfg.Docker.Control, "/") + "/containers/" + url.PathEscape(name) + "/" + step
		res, err := dockerClient.Post(target, "", nil)
		if err != nil {
			return err
		}
		res.Body.Close()
		// 304 means it was already in that state.
		if res.StatusCode != http.StatusNoContent && res.StatusCode != http.StatusNotModified {
			return fmt.Errorf("docker answered %s to %s", res.Status, step)
		}
	}
	return nil
}

func containerAction(w http.ResponseWriter, r *http.Request, cfg Config, started func()) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if !allowed(cfg, name) || (action != "start" && action != "stop" && action != "restart") {
		http.NotFound(w, r)
		return
	}
	api := strings.HasPrefix(r.URL.Path, "/api/")
	if err := control(cfg, name, action); err != nil {
		log.Printf("%s %s: %v", action, name, err)
		if api {
			http.Error(w, "Docker refused or did not answer. See the server log.", http.StatusBadGateway)
		} else {
			message(w, http.StatusBadGateway, "Could not "+action+" "+name, "Docker refused or did not answer. The server log has the reason.", "/containers")
		}
		return
	}
	log.Printf("%s %s by %s", action, name, r.RemoteAddr)
	if action != "stop" {
		started()
	}
	if api {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/containers", http.StatusSeeOther)
}

func containerInfo(w http.ResponseWriter, r *http.Request, cfg Config) {
	name := r.PathValue("name")
	if !allowed(cfg, name) {
		http.NotFound(w, r)
		return
	}
	list, err := listContainers(r.Context(), cfg)
	if err != nil {
		log.Printf("containers: %v", err)
		http.Error(w, "Cannot reach the Docker proxy.", http.StatusBadGateway)
		return
	}
	for _, c := range list {
		if c.Name == name {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"state": c.State, "status": c.Status})
			return
		}
	}
	http.NotFound(w, r)
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// plainLogs removes Docker's 8-byte stream headers (absent for TTY containers)
// and terminal colour codes.
func plainLogs(raw []byte) string {
	framed := func(b []byte) bool { return len(b) >= 8 && b[0] <= 2 && b[1] == 0 && b[2] == 0 && b[3] == 0 }
	if framed(raw) {
		var out []byte
		for framed(raw) {
			n := min(int(binary.BigEndian.Uint32(raw[4:8])), len(raw)-8)
			out = append(out, raw[8:8+n]...)
			raw = raw[8+n:]
		}
		raw = out
	}
	return ansi.ReplaceAllString(strings.ToValidUTF8(string(raw), "?"), "")
}

// containerLogs returns the last lines a container printed. Logs can hold
// secrets, so this sits behind the same guard as the controls.
func containerLogs(w http.ResponseWriter, r *http.Request, cfg Config) {
	name := r.PathValue("name")
	if !allowed(cfg, name) {
		http.NotFound(w, r)
		return
	}
	target := strings.TrimRight(cfg.Docker.Read, "/") + "/containers/" + url.PathEscape(name) + "/logs?stdout=1&stderr=1&timestamps=0&tail=200"
	req, err := http.NewRequestWithContext(r.Context(), "GET", target, nil)
	var raw []byte
	if err == nil {
		var res *http.Response
		if res, err = apiClient.Do(req); err == nil {
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				err = fmt.Errorf("docker answered %s", res.Status)
			} else {
				raw, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
			}
		}
	}
	if err != nil {
		log.Printf("logs %s: %v", name, err)
		http.Error(w, "Cannot read logs. See the server log.", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	io.WriteString(w, plainLogs(raw))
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
// another site cannot use the browser's saved password. started is called after a
// container was started or restarted.
func containerRoutes(mux *http.ServeMux, configPath string, started func()) {
	protect := http.NewCrossOriginProtection()
	act := protect.Handler(guard(configPath, func(w http.ResponseWriter, r *http.Request, cfg Config) {
		containerAction(w, r, cfg, started)
	}))
	mux.Handle("GET /containers", guard(configPath, containersPage))
	mux.Handle("POST /containers/{name}/{action}", act)
	mux.Handle("GET /api/containers/{name}", guard(configPath, containerInfo))
	mux.Handle("GET /api/containers/{name}/logs", guard(configPath, containerLogs))
	mux.Handle("POST /api/containers/{name}/{action}", act)
}
