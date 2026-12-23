package main

import (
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
	Read    string `json:"read"`
	Control string `json:"control"`
	// Update is a third proxy that may create containers, used to update them.
	// Leave it empty to keep updates off.
	Update   string `json:"update"`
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
			// The page asks for the password itself; a challenge on API calls
			// would make the browser open its own login box over it.
			if !strings.HasPrefix(r.URL.Path, "/api/") {
				w.Header().Set("WWW-Authenticate", `Basic realm="containers", charset="UTF-8"`)
			}
			http.Error(w, "password required", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		next(w, r, cfg)
	}
}

// Stopping can take a while, so this client waits longer than the widget one.
var dockerClient = &http.Client{Timeout: 90 * time.Second}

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
	if (action != "start" && action != "stop" && action != "restart") || !exists(r.Context(), cfg, name) {
		http.NotFound(w, r)
		return
	}
	api := strings.HasPrefix(r.URL.Path, "/api/")
	err := control(cfg, name, action)
	logAction(name, action, err)
	if err != nil {
		log.Printf("%s %s: %v", action, name, err)
		if api {
			http.Error(w, "Docker refused or did not answer. See the server log.", http.StatusBadGateway)
		} else {
			message(w, http.StatusBadGateway, "Could not "+action+" "+name, "Docker refused or did not answer. The server log has the reason.", "/control")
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
	http.Redirect(w, r, "/control", http.StatusSeeOther)
}

func containerInfo(w http.ResponseWriter, r *http.Request, cfg Config) {
	name := r.PathValue("name")
	var c struct {
		State struct{ Status string }
	}
	if !exists(r.Context(), cfg, name) || (API{URL: cfg.Docker.Read}).get(r.Context(), "/containers/"+url.PathEscape(name)+"/json", "", "", &c) != nil {
		http.NotFound(w, r)
		return
	}
	var all []struct {
		Names  []string
		Status string
	}
	status := c.State.Status
	if (API{URL: cfg.Docker.Read}).get(r.Context(), "/containers/json?all=1", "", "", &all) == nil {
		for _, b := range all {
			if len(b.Names) > 0 && b.Names[0] == "/"+name {
				status = b.Status
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"state": c.State.Status, "status": status})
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
	if !exists(r.Context(), cfg, name) {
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

// ignoreHandler is the "don't show this again" button on a setup note. Only the
// home network may press it, and all it does is hide a note.
func ignoreHandler(m *Monitor) func(http.ResponseWriter, *http.Request, Config) {
	return func(w http.ResponseWriter, r *http.Request, _ Config) {
		name, on := r.FormValue("name"), r.FormValue("ignore") != "0"
		if err := m.ignore(name, on); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// containerRoutes registers the control pages. Cross-origin POSTs are refused so
// another site cannot use the browser's saved password. started is called after a
// container was started or restarted.
func containerRoutes(mux *http.ServeMux, configPath string, started func(), m *Monitor) {
	protect := http.NewCrossOriginProtection()
	act := protect.Handler(guard(configPath, func(w http.ResponseWriter, r *http.Request, cfg Config) {
		containerAction(w, r, cfg, started)
	}))
	mux.Handle("GET /containers", http.RedirectHandler("/control", http.StatusMovedPermanently))
	mux.Handle("GET /control", controlPage(configPath))
	mux.Handle("GET /api/control", lanOnly(configPath, controlList))
	mux.Handle("GET /api/control/summary", lanOnly(configPath, controlSummary))
	mux.Handle("POST /api/setup/ignore", protect.Handler(lanOnly(configPath, ignoreHandler(m))))
	mux.Handle("POST /api/control/check", protect.Handler(lanOnly(configPath, controlCheck)))
	mux.Handle("POST /api/containers/{name}/update", protect.Handler(guard(configPath, controlUpdate)))
	mux.Handle("POST /containers/{name}/{action}", act)
	mux.Handle("GET /api/containers/{name}", guard(configPath, containerInfo))
	mux.Handle("GET /api/containers/{name}/logs", guard(configPath, containerLogs))
	mux.Handle("POST /api/containers/{name}/{action}", act)
}
