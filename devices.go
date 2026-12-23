package main

// Paired devices. A browser becomes trusted once, by proving it can see the
// server: the server writes a 6-digit code to its own log, or a device that is
// already paired approves it. It then holds a long random token in a cookie that
// page scripts cannot read; Glance keeps only a hash of it. Passkeys (passkeys.go)
// guard the riskier actions on top of that.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	pairFor      = 5 * time.Minute  // how long a pairing request lasts
	pairTries    = 5                // wrong codes allowed per request
	pairPending  = 3                // requests waiting at once
	lockAfter    = 10               // wrong codes, across requests, before a pause
	lockFor      = 15 * time.Minute // the pause, and the window the wrong codes are counted in
	checkFor     = 10 * time.Minute // a passkey check covers this long
	firstKeyFor  = 15 * time.Minute // a new device may add the first passkey this long
	deviceCookie = 400 * 24 * time.Hour
	seenEvery    = 10 * time.Minute // how often last-seen times are written to disk
)

// Device is a browser that was paired. Only a hash of its token is stored.
type Device struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Hash    string    `json:"hash"` // hex SHA-256 of the token
	Agent   string    `json:"agent"`
	Created time.Time `json:"created"`
	Seen    time.Time `json:"seen"`
	Home    bool      `json:"home"` // whether it was last seen at home
}

// vault is what devices.json holds.
type vault struct {
	// User is the WebAuthn user handle for this Glance: random, not a name.
	User     string    `json:"user"`
	Devices  []Device  `json:"devices"`
	Passkeys []Passkey `json:"passkeys"`
}

// request is a browser asking to be paired. It lives in memory only.
type request struct {
	ID     string
	Name   string
	Agent  string
	Match  string   // shown on both screens, so the approver knows which one it is
	Code   string   // written to the server log
	Secret [32]byte // hash of the cookie the asking browser holds
	IP     string
	Home   bool
	Tries  int
	At     time.Time
	Until  time.Time
	OK     bool // approved from a paired device
}

type challenge struct {
	value   []byte
	purpose string
	until   time.Time
}

// keyring keeps paired devices and passkeys, and the state around pairing.
type keyring struct {
	mu         sync.Mutex
	path       string
	v          vault
	requests   map[string]*request
	checked    map[string]time.Time // device ID -> passkey check good until
	challenges map[string]challenge // device ID -> outstanding WebAuthn challenge
	wrong      []time.Time          // recent wrong codes
	pausedTill time.Time
	now        func() time.Time
}

// openKeyring reads devices.json, or starts empty when it does not exist yet.
func openKeyring(path string) (*keyring, error) {
	k := &keyring{path: path, requests: map[string]*request{}, checked: map[string]time.Time{}, challenges: map[string]challenge{}, now: time.Now}
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, &k.v); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if k.v.User == "" {
		k.v.User = randomID(16)
	}
	return k, nil
}

// save writes the vault atomically, readable by this user only. Callers hold mu.
func (k *keyring) save() error {
	if k.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(k.v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(k.path), ".devices-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), k.path)
}

func (k *keyring) store() {
	if err := k.save(); err != nil {
		log.Printf("devices: cannot save %s: %v", k.path, err)
	}
}

func randomID(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// sixDigits is a uniformly random code from 000000 to 999999.
func sixDigits() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// matchTag is four characters that are hard to mix up when read aloud.
func matchTag() string {
	const letters = "ACDEFHJKLMNPRTUVWXY3479"
	b := make([]byte, 4)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		b[i] = letters[n.Int64()]
	}
	return string(b)
}

// cleanName keeps a device name short and printable.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	for utf8.RuneCountInString(s) > 40 {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	if s == "" {
		return "A device"
	}
	return s
}

// ---------- Where a request comes from ----------

// loopbackPeer reports whether the TCP peer is this machine, the only place a
// proxy such as cloudflared is trusted to speak for the visitor.
func loopbackPeer(r *http.Request) bool {
	p, err := netip.ParseAddrPort(r.RemoteAddr)
	return err == nil && p.Addr().Unmap().IsLoopback()
}

// secure reports whether the browser reached Glance over HTTPS: directly, or
// through a proxy on this machine that says so.
func secure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !loopbackPeer(r) {
		return false
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") || strings.Contains(r.Header.Get("CF-Visitor"), `"https"`)
}

func hostOnly(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

// onThisMachine is a browser on the server itself, opened at localhost.
func onThisMachine(r *http.Request) bool {
	if !loopbackPeer(r) || r.Header.Get("CF-Connecting-IP") != "" || r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	h := hostOnly(r)
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// visitor is the address to show for a request.
func visitor(r *http.Request) string {
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" && loopbackPeer(r) {
		return ip
	}
	if p, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return p.Addr().Unmap().String()
	}
	return r.RemoteAddr
}

// pairingRefused says why this connection may not pair, or "" when it may.
// Over plain HTTP anyone on the same Wi-Fi could read the device's token.
func pairingRefused(r *http.Request, cfg Config, home bool) string {
	switch {
	case !secure(r) && !onThisMachine(r) && !cfg.Docker.AllowHTTP:
		return "Pairing needs HTTPS, so others on your network cannot copy this device’s key. Open Glance at its https:// address, or set docker.allowHTTP in the config if you accept that risk."
	case !home && cfg.Docker.Away != "passkey":
		return "Pair this device at home. To pair and control from anywhere, set docker.away to \"passkey\" in the config."
	}
	return ""
}

// ---------- Cookies ----------

func cookieName(r *http.Request, base string) string {
	if secure(r) {
		return "__Host-" + base // only ever sent over HTTPS, for this host
	}
	return base
}

func setCookie(w http.ResponseWriter, r *http.Request, base, value string, age time.Duration) {
	c := &http.Cookie{Name: cookieName(r, base), Value: value, Path: "/", HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteStrictMode, MaxAge: int(age.Seconds())}
	if age <= 0 {
		c.Value, c.MaxAge = "", -1
	}
	http.SetCookie(w, c)
}

func readCookie(r *http.Request, base string) string {
	if c, err := r.Cookie(cookieName(r, base)); err == nil {
		return c.Value
	}
	return ""
}

func hashOf(s string) [32]byte { return sha256.Sum256([]byte(s)) }

// ---------- Devices ----------

// device returns the paired device a request comes from, or nil. home records
// where it was seen.
func (k *keyring) device(r *http.Request, home bool) *Device {
	raw := readCookie(r, "glance-device")
	id, token, ok := strings.Cut(raw, ".")
	if !ok || id == "" || token == "" {
		return nil
	}
	want := hashOf(token)
	k.mu.Lock()
	defer k.mu.Unlock()
	for i := range k.v.Devices {
		d := &k.v.Devices[i]
		if d.ID != id {
			continue
		}
		have, err := hex.DecodeString(d.Hash)
		if err != nil || subtle.ConstantTimeCompare(have, want[:]) != 1 {
			return nil
		}
		now := k.now()
		if now.Sub(d.Seen) > seenEvery || d.Home != home {
			d.Seen, d.Home = now, home
			k.store()
		}
		found := *d
		return &found
	}
	return nil
}

// addDevice stores a new device and returns its cookie value. replace is the ID
// of a device this one takes over from, when a paired browser pairs again.
func (k *keyring) addDevice(name, agent, replace string, home bool) string {
	id, token := randomID(9), randomID(32)
	h := hashOf(token)
	now := k.now()
	k.v.Devices = slices.DeleteFunc(k.v.Devices, func(d Device) bool { return d.ID == replace })
	k.v.Devices = append(k.v.Devices, Device{ID: id, Name: cleanName(name), Hash: hex.EncodeToString(h[:]), Agent: agent, Created: now, Seen: now, Home: home})
	delete(k.checked, replace)
	k.store()
	return id + "." + token
}

// removeDevice forgets a device; its cookie stops working at once.
func (k *keyring) removeDevice(id string) (Device, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	i := slices.IndexFunc(k.v.Devices, func(d Device) bool { return d.ID == id })
	if i < 0 {
		return Device{}, false
	}
	d := k.v.Devices[i]
	k.v.Devices = slices.Delete(k.v.Devices, i, i+1)
	delete(k.checked, id)
	delete(k.challenges, id)
	k.store()
	return d, true
}

// ---------- Pairing ----------

var errPaused = errors.New("Too many wrong codes. Pairing is paused for a few minutes.")

// tidy drops expired requests and old wrong codes. Callers hold mu.
func (k *keyring) tidy() {
	now := k.now()
	for id, q := range k.requests {
		if now.After(q.Until) {
			delete(k.requests, id)
		}
	}
	k.wrong = slices.DeleteFunc(k.wrong, func(t time.Time) bool { return now.Sub(t) > lockFor })
	for id, c := range k.challenges {
		if now.After(c.until) {
			delete(k.challenges, id)
		}
	}
}

// ask starts a pairing request and returns it with the secret for the asking
// browser's cookie. A new request from the same address replaces its old one.
func (k *keyring) ask(name, agent, ip string, home bool) (*request, string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tidy()
	now := k.now()
	if now.Before(k.pausedTill) {
		return nil, "", errPaused
	}
	for id, q := range k.requests {
		if q.IP == ip {
			delete(k.requests, id)
		}
	}
	if len(k.requests) >= pairPending {
		return nil, "", errors.New("Other devices are waiting to pair. Try again in a few minutes.")
	}
	secret := randomID(32)
	q := &request{ID: randomID(9), Name: cleanName(name), Agent: agent, Match: matchTag(), Code: sixDigits(), Secret: hashOf(secret), IP: ip, Home: home, At: now, Until: now.Add(pairFor)}
	k.requests[q.ID] = q
	where := "at home"
	if !home {
		where = "away from home"
	}
	// This line is the point: only someone who can read the server's log sees it.
	log.Printf("PAIRING: %q (%s, %s) asks to pair. Code: %s %s, good for %d minutes. If that was not you, ignore it.", q.Name, ip, where, q.Code[:3], q.Code[3:], int(pairFor.Minutes()))
	return q, q.ID + "." + secret, nil
}

// asking finds the request a browser's pairing cookie belongs to. Callers hold mu.
func (k *keyring) asking(raw string) *request {
	id, secret, ok := strings.Cut(raw, ".")
	if !ok {
		return nil
	}
	q := k.requests[id]
	if q == nil {
		return nil
	}
	h := hashOf(secret)
	if subtle.ConstantTimeCompare(h[:], q.Secret[:]) != 1 {
		return nil
	}
	return q
}

// enter checks a code typed by the asking browser. On success it returns the new
// device's cookie value.
func (k *keyring) enter(raw, code, replace string) (cookie string, left int, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tidy()
	q := k.asking(raw)
	if q == nil {
		return "", 0, errors.New("That request has ended. Start again.")
	}
	if k.now().Before(k.pausedTill) {
		return "", 0, errPaused
	}
	code = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, code)
	if subtle.ConstantTimeCompare([]byte(code), []byte(q.Code)) != 1 {
		q.Tries++
		k.wrong = append(k.wrong, k.now())
		if len(k.wrong) >= lockAfter {
			k.pausedTill = k.now().Add(lockFor)
			k.requests = map[string]*request{}
			log.Printf("PAIRING: %d wrong codes, pausing pairing for %d minutes", len(k.wrong), int(lockFor.Minutes()))
			return "", 0, errPaused
		}
		if q.Tries >= pairTries {
			delete(k.requests, q.ID)
			return "", 0, errors.New("Too many wrong codes for this request. Start again.")
		}
		return "", pairTries - q.Tries, errors.New("wrong code")
	}
	delete(k.requests, q.ID)
	log.Printf("PAIRING: %q is paired (code from the log)", q.Name)
	logAction(q.Name, "paired", nil)
	return k.addDevice(q.Name, q.Agent, replace, q.Home), 0, nil
}

// claim is polled by the asking browser; once a paired device approved the
// request it returns the new device's cookie value. state is "waiting",
// "approved" or "gone".
func (k *keyring) claim(raw, replace string) (state, cookie string, q request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tidy()
	found := k.asking(raw)
	if found == nil {
		return "gone", "", request{}
	}
	if !found.OK {
		return "waiting", "", *found
	}
	delete(k.requests, found.ID)
	return "approved", k.addDevice(found.Name, found.Agent, replace, found.Home), *found
}

// decide approves or denies a request from a paired device.
func (k *keyring) decide(id string, approve bool, by string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tidy()
	q := k.requests[id]
	if q == nil {
		return false
	}
	if approve {
		q.OK = true
		log.Printf("PAIRING: %q approved by %q", q.Name, by)
		logAction(q.Name, "paired", nil)
	} else {
		delete(k.requests, id)
		log.Printf("PAIRING: %q denied by %q", q.Name, by)
	}
	return true
}

func (k *keyring) cancel(raw string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if q := k.asking(raw); q != nil {
		delete(k.requests, q.ID)
	}
}

// ---------- Passkey checks ----------

func (k *keyring) isChecked(id string) (time.Time, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	until, ok := k.checked[id]
	return until, ok && k.now().Before(until)
}

func (k *keyring) passkeyCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.v.Passkeys)
}

// ---------- Who may do what ----------

type level int

const (
	canLook level = iota // see the containers
	canAct               // start, stop, restart, logs, look for updates
	canRisk              // update, and manage devices and passkeys
)

// verdict says whether a request may go ahead. need is "pair" or "passkey" when
// the browser can fix the refusal itself.
type verdict struct {
	device  *Device
	home    bool
	status  int
	need    string
	message string
}

func (v verdict) ok() bool { return v.status == 0 }

// judge applies the rules:
//   - At home, anyone may look, as before; a paired device may look from anywhere.
//   - Acting needs a paired device. Away from home it also needs docker.away set
//     to "passkey" and a passkey check in the last few minutes.
//   - Risky things need a recent passkey check, once any passkey exists.
func (k *keyring) judge(r *http.Request, cfg Config, homes []netip.Addr, need level) verdict {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	home := isLocal(peer.Addr(), r.Header.Get("CF-Connecting-IP"), homes)
	v := verdict{device: k.device(r, home), home: home}
	if need == canLook {
		if v.device == nil && !directLAN(r, cfg.Docker.Hosts) {
			v.status, v.need, v.message = http.StatusUnauthorized, "pair", "Containers are shown at home, or on a paired device."
		}
		return v
	}
	if v.device == nil {
		v.status, v.need, v.message = http.StatusUnauthorized, "pair", "Pair this device to control containers."
		return v
	}
	_, checked := k.isChecked(v.device.ID)
	keys := k.passkeyCount()
	switch {
	case !home && cfg.Docker.Away != "passkey":
		v.status, v.message = http.StatusForbidden, "Away from home this device can only look. To act from anywhere, set docker.away to \"passkey\" in the config and add a passkey."
	case !home && keys == 0:
		v.status, v.message = http.StatusForbidden, "Add a passkey at home first. Away from home, every action needs one."
	case (!home || need == canRisk) && keys > 0 && !checked:
		v.status, v.need, v.message = http.StatusUnauthorized, "passkey", "Confirm it’s you with your passkey."
	}
	return v
}

func refuse(w http.ResponseWriter, v verdict) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(v.status)
	json.NewEncoder(w).Encode(map[string]string{"need": v.need, "message": v.message})
}
