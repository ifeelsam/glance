package main

// The HTTP side of pairing, devices and passkeys, and the gate every control
// route goes through.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
)

// gate decides who may reach a route. See keyring.judge for the rules.
type gate struct {
	config string
	keys   *keyring
	homes  *atomic.Pointer[[]netip.Addr]
}

func (g *gate) homeList() []netip.Addr {
	if g.homes == nil {
		return nil
	}
	if p := g.homes.Load(); p != nil {
		return *p
	}
	return nil
}

type byKey struct{}

// by names who made a request, for the log.
func by(r *http.Request) string {
	if d, ok := r.Context().Value(byKey{}).(*Device); ok && d != nil {
		return d.Name + " (" + visitor(r) + ")"
	}
	return visitor(r)
}

func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, message string) {
	jsonOut(w, status, map[string]string{"message": message})
}

// readJSON decodes a small JSON body.
func readJSON(r *http.Request, v any) bool {
	return json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(v) == nil
}

// with wraps a handler that needs Docker reads set up and the given level.
// docker says the start/stop proxy must be configured too.
func (g *gate) with(need level, docker bool, next func(http.ResponseWriter, *http.Request, Config)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(g.config)
		if err != nil {
			log.Print(err)
			http.Error(w, "config error", http.StatusInternalServerError)
			return
		}
		if cfg.Docker.Read == "" || (docker && !cfg.Docker.enabled()) {
			http.NotFound(w, r)
			return
		}
		v := g.keys.judge(r, cfg, g.homeList(), need)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		if !v.ok() {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				refuse(w, v)
			} else {
				message(w, v.status, "Not from this device", v.message, "/control")
			}
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), byKey{}, v.device)), cfg)
	}
}

// withDevice wraps a handler that only needs a paired device, wherever it is.
func (g *gate) withDevice(next func(http.ResponseWriter, *http.Request, Config, verdict)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(g.config)
		if err != nil {
			http.Error(w, "config error", http.StatusInternalServerError)
			return
		}
		v := g.keys.judge(r, cfg, g.homeList(), canLook)
		if v.device == nil {
			refuse(w, verdict{status: http.StatusUnauthorized, need: "pair", message: "Pair this device first."})
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), byKey{}, v.device)), cfg, v)
	}
}

// ---------- Who am I ----------

func (g *gate) me(w http.ResponseWriter, r *http.Request) {
	cfg, err := loadConfig(g.config)
	if err != nil {
		http.Error(w, "config error", http.StatusInternalServerError)
		return
	}
	k := g.keys
	v := k.judge(r, cfg, g.homeList(), canLook)
	out := map[string]any{
		"paired":         v.device != nil,
		"home":           v.home,
		"look":           v.ok(),
		"away":           cfg.Docker.Away,
		"passkeys":       k.passkeyCount(),
		"passkeysHere":   len(k.passkeyIDs(rpID(r))),
		"passkeyProblem": passkeysRefused(r),
		"pairProblem":    pairingRefused(r, cfg, v.home),
		"secure":         secure(r) || onThisMachine(r),
	}
	if d := v.device; d != nil {
		out["device"] = map[string]any{"id": d.ID, "name": d.Name, "created": d.Created.Unix()}
		if until, ok := k.isChecked(d.ID); ok {
			out["checkedUntil"] = until.Unix()
		}
		can, why := k.canAddPasskey(d)
		out["canAddPasskey"], out["addProblem"] = can, why
		k.mu.Lock()
		k.tidy()
		waiting := 0
		for _, q := range k.requests {
			if !q.OK {
				waiting++
			}
		}
		k.mu.Unlock()
		out["requests"] = waiting
	}
	if raw := readCookie(r, "glance-pair"); raw != "" {
		k.mu.Lock()
		k.tidy()
		if q := k.asking(raw); q != nil {
			out["asking"] = map[string]any{"name": q.Name, "match": q.Match, "until": q.Until.Unix()}
		}
		k.mu.Unlock()
	}
	jsonOut(w, http.StatusOK, out)
}

// ---------- Pairing ----------

func agentOf(r *http.Request) string {
	a := r.UserAgent()
	if len(a) > 200 {
		a = a[:200]
	}
	return a
}

// currentID is the paired device a browser already is, so pairing again
// replaces it rather than adding a second entry.
func (g *gate) currentID(r *http.Request) string {
	if d := g.keys.device(r, false); d != nil {
		return d.ID
	}
	return ""
}

func (g *gate) pairStart(w http.ResponseWriter, r *http.Request) {
	cfg, err := loadConfig(g.config)
	if err != nil {
		http.Error(w, "config error", http.StatusInternalServerError)
		return
	}
	v := g.keys.judge(r, cfg, g.homeList(), canLook)
	if why := pairingRefused(r, cfg, v.home); why != "" {
		problem(w, http.StatusForbidden, why)
		return
	}
	var body struct{ Name string }
	if !readJSON(r, &body) {
		problem(w, http.StatusBadRequest, "Give this device a name.")
		return
	}
	q, secret, err := g.keys.ask(body.Name, agentOf(r), visitor(r), v.home)
	if err != nil {
		problem(w, http.StatusTooManyRequests, err.Error())
		return
	}
	setCookie(w, r, "glance-pair", secret, pairFor)
	jsonOut(w, http.StatusOK, map[string]any{"name": q.Name, "match": q.Match, "until": q.Until.Unix()})
}

func (g *gate) paired(w http.ResponseWriter, r *http.Request, cookie, name string) {
	setCookie(w, r, "glance-pair", "", 0)
	setCookie(w, r, "glance-device", cookie, deviceCookie)
	jsonOut(w, http.StatusOK, map[string]any{"state": "approved", "name": name})
}

func (g *gate) pairCode(w http.ResponseWriter, r *http.Request) {
	var body struct{ Code string }
	if !readJSON(r, &body) {
		problem(w, http.StatusBadRequest, "Type the 6-digit code.")
		return
	}
	raw := readCookie(r, "glance-pair")
	g.keys.mu.Lock()
	q := g.keys.asking(raw)
	name := ""
	if q != nil {
		name = q.Name
	}
	g.keys.mu.Unlock()
	cookie, left, err := g.keys.enter(raw, body.Code, g.currentID(r))
	switch {
	case err == nil:
		g.paired(w, r, cookie, name)
	case left > 0:
		jsonOut(w, http.StatusBadRequest, map[string]any{"message": "That code doesn’t match.", "left": left})
	default:
		setCookie(w, r, "glance-pair", "", 0)
		problem(w, http.StatusGone, err.Error())
	}
}

// pairStatus is polled while waiting for approval from another device.
func (g *gate) pairStatus(w http.ResponseWriter, r *http.Request) {
	state, cookie, q := g.keys.claim(readCookie(r, "glance-pair"), g.currentID(r))
	switch state {
	case "approved":
		g.paired(w, r, cookie, q.Name)
	case "waiting":
		jsonOut(w, http.StatusOK, map[string]any{"state": state, "match": q.Match, "until": q.Until.Unix()})
	default:
		setCookie(w, r, "glance-pair", "", 0)
		jsonOut(w, http.StatusOK, map[string]any{"state": "gone"})
	}
}

func (g *gate) pairCancel(w http.ResponseWriter, r *http.Request) {
	g.keys.cancel(readCookie(r, "glance-pair"))
	setCookie(w, r, "glance-pair", "", 0)
	w.WriteHeader(http.StatusNoContent)
}

// ---------- Devices ----------

func (g *gate) devices(w http.ResponseWriter, r *http.Request, cfg Config, v verdict) {
	k := g.keys
	k.mu.Lock()
	k.tidy()
	type deviceOut struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Agent   string `json:"agent"`
		Created int64  `json:"created"`
		Seen    int64  `json:"seen"`
		Home    bool   `json:"home"`
		This    bool   `json:"this"`
	}
	type requestOut struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Match string `json:"match"`
		IP    string `json:"ip"`
		Home  bool   `json:"home"`
		At    int64  `json:"at"`
		Until int64  `json:"until"`
		OK    bool   `json:"approved"`
	}
	type passkeyOut struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		RP      string `json:"rp"`
		Device  string `json:"device"`
		Created int64  `json:"created"`
		Used    int64  `json:"used"`
	}
	devs, reqs, keys := []deviceOut{}, []requestOut{}, []passkeyOut{}
	for _, d := range k.v.Devices {
		devs = append(devs, deviceOut{d.ID, d.Name, d.Agent, d.Created.Unix(), d.Seen.Unix(), d.Home, d.ID == v.device.ID})
	}
	for _, q := range k.requests {
		reqs = append(reqs, requestOut{q.ID, q.Name, q.Match, q.IP, q.Home, q.At.Unix(), q.Until.Unix(), q.OK})
	}
	for _, p := range k.v.Passkeys {
		used := int64(0)
		if !p.Used.IsZero() {
			used = p.Used.Unix()
		}
		keys = append(keys, passkeyOut{p.ID, p.Name, p.RP, p.Device, p.Created.Unix(), used})
	}
	k.mu.Unlock()
	slices.SortFunc(devs, func(a, b deviceOut) int { return int(b.Seen - a.Seen) })
	slices.SortFunc(reqs, func(a, b requestOut) int { return int(b.At - a.At) })
	jsonOut(w, http.StatusOK, map[string]any{"devices": devs, "requests": reqs, "passkeys": keys})
}

// allowed lets a device do something risky: at home with a passkey check once
// any passkey exists, away only as judge allows.
func (g *gate) allowed(w http.ResponseWriter, r *http.Request, cfg Config) (*Device, bool) {
	v := g.keys.judge(r, cfg, g.homeList(), canRisk)
	if !v.ok() {
		refuse(w, v)
		return nil, false
	}
	return v.device, true
}

func (g *gate) decide(approve bool) func(http.ResponseWriter, *http.Request, Config, verdict) {
	return func(w http.ResponseWriter, r *http.Request, cfg Config, _ verdict) {
		d, ok := g.allowed(w, r, cfg)
		if !ok {
			return
		}
		if !g.keys.decide(r.PathValue("id"), approve, d.Name) {
			problem(w, http.StatusNotFound, "That request has ended.")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// removeDevice forgets a device. Forgetting this one needs no passkey: signing
// out should always be possible.
func (g *gate) removeDevice(w http.ResponseWriter, r *http.Request, cfg Config, v verdict) {
	id := r.PathValue("id")
	if id != v.device.ID {
		if _, ok := g.allowed(w, r, cfg); !ok {
			return
		}
	}
	d, ok := g.keys.removeDevice(id)
	if !ok {
		problem(w, http.StatusNotFound, "No such device.")
		return
	}
	if id == v.device.ID {
		setCookie(w, r, "glance-device", "", 0)
	}
	log.Printf("DEVICES: %q removed by %s", d.Name, by(r))
	logAction(d.Name, "forgotten", nil)
	w.WriteHeader(http.StatusNoContent)
}

// renameDevice renames this device, or another one with a passkey check.
func (g *gate) renameDevice(w http.ResponseWriter, r *http.Request, cfg Config, v verdict) {
	id := r.PathValue("id")
	if id != v.device.ID {
		if _, ok := g.allowed(w, r, cfg); !ok {
			return
		}
	}
	var body struct{ Name string }
	if !readJSON(r, &body) {
		problem(w, http.StatusBadRequest, "Give it a name.")
		return
	}
	k := g.keys
	k.mu.Lock()
	defer k.mu.Unlock()
	for i := range k.v.Devices {
		if k.v.Devices[i].ID == id {
			k.v.Devices[i].Name = cleanName(body.Name)
			k.store()
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	problem(w, http.StatusNotFound, "No such device.")
}

// ---------- Passkeys ----------

func (g *gate) passkeyOptions(w http.ResponseWriter, r *http.Request, cfg Config, v verdict) {
	if why := passkeysRefused(r); why != "" {
		problem(w, http.StatusBadRequest, why)
		return
	}
	var body struct{ Purpose string }
	if !readJSON(r, &body) || (body.Purpose != "add" && body.Purpose != "check") {
		problem(w, http.StatusBadRequest, "add or check?")
		return
	}
	k, d := g.keys, v.device
	ids := k.passkeyIDs(rpID(r))
	if body.Purpose == "add" {
		if ok, why := k.canAddPasskey(d); !ok {
			problem(w, http.StatusForbidden, why)
			return
		}
		title := cfg.Title
		if title == "" {
			title = "Glance"
		}
		k.mu.Lock()
		user := k.v.User
		k.mu.Unlock()
		jsonOut(w, http.StatusOK, map[string]any{
			"challenge": b64(k.newChallenge(d.ID, "add")),
			"rp":        map[string]string{"id": rpID(r), "name": title},
			"user":      map[string]string{"id": user, "name": "glance@" + rpID(r), "displayName": title},
			"exclude":   ids,
		})
		return
	}
	if len(ids) == 0 {
		if k.passkeyCount() > 0 {
			problem(w, http.StatusBadRequest, "Your passkeys were made for another address of Glance. Open it there, or add a passkey for this one.")
		} else {
			problem(w, http.StatusBadRequest, "There is no passkey yet.")
		}
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"challenge": b64(k.newChallenge(d.ID, "check")), "rpId": rpID(r), "allow": ids})
}

func (g *gate) passkeyAdd(w http.ResponseWriter, r *http.Request, cfg Config, v verdict) {
	var reg Registration
	if !readJSON(r, &reg) {
		problem(w, http.StatusBadRequest, "Malformed passkey.")
		return
	}
	if reg.Name == "" {
		reg.Name = "Passkey on " + v.device.Name
	}
	p, err := g.keys.register(r, v.device, reg)
	if err != nil {
		log.Printf("PASSKEYS: refused a new passkey from %s: %v", by(r), err)
		problem(w, http.StatusBadRequest, "Could not add the passkey: "+err.Error()+".")
		return
	}
	log.Printf("PASSKEYS: %q added by %s", p.Name, by(r))
	logAction(p.Name, "passkey added", nil)
	jsonOut(w, http.StatusOK, map[string]any{"id": p.ID, "name": p.Name})
}

func (g *gate) passkeyCheck(w http.ResponseWriter, r *http.Request, cfg Config, v verdict) {
	var a Assertion
	if !readJSON(r, &a) {
		problem(w, http.StatusBadRequest, "Malformed answer.")
		return
	}
	until, err := g.keys.check(r, v.device, a)
	if err != nil {
		log.Printf("PASSKEYS: failed check from %s: %v", by(r), err)
		problem(w, http.StatusForbidden, "The passkey check failed: "+err.Error()+".")
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"until": until.Unix()})
}

// passkeyDone ends a passkey check early, like locking a door behind you.
func (g *gate) passkeyDone(w http.ResponseWriter, r *http.Request, cfg Config, v verdict) {
	g.keys.mu.Lock()
	delete(g.keys.checked, v.device.ID)
	g.keys.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (g *gate) passkeyRemove(w http.ResponseWriter, r *http.Request, cfg Config, _ verdict) {
	if _, ok := g.allowed(w, r, cfg); !ok {
		return
	}
	p, ok := g.keys.removePasskey(r.PathValue("id"))
	if !ok {
		problem(w, http.StatusNotFound, "No such passkey.")
		return
	}
	log.Printf("PASSKEYS: %q removed by %s", p.Name, by(r))
	logAction(p.Name, "passkey removed", nil)
	w.WriteHeader(http.StatusNoContent)
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// accessRoutes registers pairing, devices and passkeys. Every change is a
// same-origin POST or DELETE.
func accessRoutes(mux *http.ServeMux, g *gate) {
	same := http.NewCrossOriginProtection()
	post := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, same.Handler(h)) }
	mux.HandleFunc("GET /api/me", g.me)
	post("POST /api/pair", g.pairStart)
	post("POST /api/pair/code", g.pairCode)
	mux.HandleFunc("GET /api/pair", g.pairStatus)
	post("DELETE /api/pair", g.pairCancel)
	mux.Handle("GET /api/devices", g.withDevice(g.devices))
	post("POST /api/devices/requests/{id}/approve", g.withDevice(g.decide(true)))
	post("POST /api/devices/requests/{id}/deny", g.withDevice(g.decide(false)))
	post("DELETE /api/devices/{id}", g.withDevice(g.removeDevice))
	post("POST /api/devices/{id}/name", g.withDevice(g.renameDevice))
	post("POST /api/passkeys/options", g.withDevice(g.passkeyOptions))
	post("POST /api/passkeys", g.withDevice(g.passkeyAdd))
	post("POST /api/passkeys/check", g.withDevice(g.passkeyCheck))
	post("POST /api/passkeys/done", g.withDevice(g.passkeyDone))
	post("DELETE /api/passkeys/{id}", g.withDevice(g.passkeyRemove))
}
