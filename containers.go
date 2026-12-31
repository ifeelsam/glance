package main

import (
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
	"time"
)

// Docker points at socket proxies: one that can only read, one that can only
// start and stop, and optionally one that may update. See docker-proxy.yml. The
// raw socket is never used here.
type Docker struct {
	Read    string `json:"read"`
	Control string `json:"control"`
	// Update is a third proxy that may create containers, used to update them.
	// Leave it empty to keep updates off.
	Update string `json:"update"`
	// Away is what a paired device may do away from home: "" or "off" to only
	// look, "passkey" to act after a passkey check.
	Away string `json:"away"`
	// AllowHTTP lets devices pair over plain HTTP on the LAN. Off by default,
	// since anyone on the network could then copy a device's key.
	AllowHTTP bool `json:"allowHTTP"`
	// Password is no longer used: devices are paired instead. It is still
	// accepted so older configs load.
	Password string `json:"password"`
	// Hosts are extra names, such as the server's hostname, at which containers
	// are listed for unpaired browsers at home, besides IP addresses and localhost.
	Hosts []string `json:"hosts"`
}

func (d Docker) enabled() bool { return d.Read != "" && d.Control != "" }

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
	log.Printf("%s %s by %s", action, name, by(r))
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

// addHandler is "Add to page" on a setup note. The server works out the address
// itself from what Docker says, so nothing a browser sends can point it elsewhere.
func addHandler(m *Monitor) func(http.ResponseWriter, *http.Request, Config) {
	return func(w http.ResponseWriter, r *http.Request, cfg Config) {
		name := r.FormValue("container")
		out, err := setupCheck(cfg, m)(r.Context())
		if err != nil {
			problem(w, http.StatusBadGateway, "Docker did not answer.")
			return
		}
		for _, f := range out.(Setup).Found {
			if f.Container != name {
				continue
			}
			s := suggestion(cfg, f)
			s.Name = pretty(name)
			if err := m.addService(s); err != nil {
				problem(w, http.StatusBadRequest, err.Error())
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		problem(w, http.StatusNotFound, "That container is already on the page, or is not running with a port open.")
	}
}

// pretty turns "open-webui" into "Open Webui".
func pretty(container string) string {
	words := strings.FieldsFunc(container, func(r rune) bool { return r == '-' || r == '_' })
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

func removeHandler(m *Monitor) func(http.ResponseWriter, *http.Request, Config) {
	return func(w http.ResponseWriter, r *http.Request, _ Config) {
		if err := m.removeService(r.FormValue("container")); err != nil {
			problem(w, http.StatusInternalServerError, "Could not save that.")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// containerRoutes registers the control center. Cross-origin POSTs are refused,
// so another site cannot use the device's cookie. started is called after a
// container was started or restarted.
func containerRoutes(mux *http.ServeMux, g *gate, started func(), m *Monitor) {
	same := http.NewCrossOriginProtection()
	actions := same.Handler(g.with(canAct, true, func(w http.ResponseWriter, r *http.Request, cfg Config) {
		containerAction(w, r, cfg, started)
	}))
	mux.Handle("GET /containers", http.RedirectHandler("/control", http.StatusMovedPermanently))
	mux.Handle("GET /control", controlPage(g))
	mux.Handle("GET /api/control", g.with(canLook, false, controlList))
	mux.Handle("GET /api/control/summary", g.with(canLook, false, controlSummary))
	// Hiding a note changes nothing but what the page says, so anyone at home may.
	mux.Handle("POST /api/setup/ignore", same.Handler(g.with(canLook, false, ignoreHandler(m))))
	// Adding or removing a tile changes the page for everyone, so it needs a paired device.
	mux.Handle("POST /api/setup/add", same.Handler(g.with(canAct, false, addHandler(m))))
	mux.Handle("POST /api/setup/remove", same.Handler(g.with(canAct, false, removeHandler(m))))
	mux.Handle("POST /api/control/check", same.Handler(g.with(canAct, false, controlCheck)))
	mux.Handle("POST /api/containers/{name}/update", same.Handler(g.with(canRisk, true, controlUpdate)))
	mux.Handle("POST /containers/{name}/{action}", actions)
	mux.Handle("GET /api/containers/{name}", g.with(canAct, false, containerInfo))
	mux.Handle("GET /api/containers/{name}/logs", g.with(canAct, false, containerLogs))
	mux.Handle("POST /api/containers/{name}/{action}", actions)
	accessRoutes(mux, g)
}
