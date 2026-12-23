package main

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testGate is a gate with an empty keyring in a temp folder.
func testGate(t *testing.T, config string) *gate {
	t.Helper()
	k, err := openKeyring(filepath.Join(t.TempDir(), "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	homes := &atomic.Pointer[[]netip.Addr]{}
	list := []netip.Addr{netip.MustParseAddr("198.51.100.10")} // home's public address
	homes.Store(&list)
	return &gate{config: config, keys: k, homes: homes}
}

// pairForTest adds a device directly and returns its cookie value.
func pairForTest(k *keyring, name string) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.addDevice(name, "test", "", true)
}

// logLines captures what the server logs, to read pairing codes like a person would.
type logLines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

var codeLine = regexp.MustCompile(`Code: (\d{3}) (\d{3})`)

func (l *logLines) lastCode(t *testing.T) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	m := codeLine.FindAllStringSubmatch(l.buf.String(), -1)
	if len(m) == 0 {
		t.Fatal("no pairing code in the log")
	}
	return m[len(m)-1][1] + m[len(m)-1][2]
}

func captureLog(t *testing.T) *logLines {
	l := &logLines{}
	log.SetOutput(l)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return l
}

// browser keeps cookies between requests to one mux, like a real one would.
type browser struct {
	t       *testing.T
	mux     *http.ServeMux
	base    string // scheme://host
	peer    string
	headers map[string]string
	jar     map[string]string
}

func newBrowser(t *testing.T, mux *http.ServeMux, base, peer string, headers map[string]string) *browser {
	return &browser{t: t, mux: mux, base: base, peer: peer, headers: headers, jar: map[string]string{}}
}

func (b *browser) do(method, path string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	r := httptest.NewRequest(method, b.base+path, &buf)
	r.RemoteAddr = b.peer
	for k, v := range b.headers {
		r.Header.Set(k, v)
	}
	for k, v := range b.jar {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(b.jar, c.Name)
		} else {
			b.jar[c.Name] = c.Value
		}
	}
	return w
}

func (b *browser) json(method, path string, body any, want int) map[string]any {
	b.t.Helper()
	w := b.do(method, path, body)
	if w.Code != want {
		b.t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, want, w.Body)
	}
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func writeConfig(t *testing.T, docker string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"title":"Home","services":[],"docker":`+docker+`}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// behindProxy is a browser reaching Glance over HTTPS through a proxy on the
// server, at home.
func behindProxy(t *testing.T, mux *http.ServeMux) *browser {
	return newBrowser(t, mux, "https://glance.example", "127.0.0.1:4000", map[string]string{"X-Forwarded-Proto": "https"})
}

func TestPairingWithTheLogCode(t *testing.T) {
	lines := captureLog(t)
	g := testGate(t, writeConfig(t, `{"read":"http://127.0.0.1:1","control":"http://127.0.0.1:1"}`))
	mux := http.NewServeMux()
	accessRoutes(mux, g)
	pc := behindProxy(t, mux)

	if me := pc.json("GET", "/api/me", nil, 200); me["paired"] != false || me["pairProblem"] != "" {
		t.Fatalf("before: %v", me)
	}
	got := pc.json("POST", "/api/pair", map[string]string{"name": "  Sam’s PC\x07 "}, 200)
	if got["name"] != "Sam’s PC" || len(got["match"].(string)) != 4 {
		t.Fatalf("start: %v", got)
	}
	if _, ok := pc.jar["__Host-glance-pair"]; !ok {
		t.Fatalf("over HTTPS the cookie must be __Host-: %v", pc.jar)
	}
	code := lines.lastCode(t)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	if r := pc.json("POST", "/api/pair/code", map[string]string{"code": wrong}, 400); r["left"] != float64(pairTries-1) {
		t.Fatalf("wrong code: %v", r)
	}
	// Another browser cannot use the code: it does not hold the request's cookie.
	other := behindProxy(t, mux)
	other.json("POST", "/api/pair/code", map[string]string{"code": code}, 410)

	pc.json("POST", "/api/pair/code", map[string]string{"code": code[:3] + " " + code[3:]}, 200)
	if _, ok := pc.jar["__Host-glance-pair"]; ok {
		t.Fatal("the pairing cookie must be cleared")
	}
	value := pc.jar["__Host-glance-device"]
	if !strings.Contains(value, ".") || len(value) < 50 {
		t.Fatalf("device cookie: %q", value)
	}
	me := pc.json("GET", "/api/me", nil, 200)
	if me["paired"] != true || me["device"].(map[string]any)["name"] != "Sam’s PC" || me["canAddPasskey"] != true {
		t.Fatalf("after: %v", me)
	}
	// The code is single-use.
	pc.json("POST", "/api/pair/code", map[string]string{"code": code}, 410)

	// Only a hash of the token is on disk, readable by the owner only.
	disk, _ := os.ReadFile(g.keys.path)
	_, token, _ := strings.Cut(value, ".")
	if bytes.Contains(disk, []byte(token)) || !bytes.Contains(disk, []byte("Sam’s PC")) {
		t.Fatal("the token itself must not be stored")
	}
	if fi, _ := os.Stat(g.keys.path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("devices.json mode %v", fi.Mode())
	}
	again, err := openKeyring(g.keys.path)
	if err != nil || len(again.v.Devices) != 1 || again.v.User != g.keys.v.User {
		t.Fatalf("reload: %v %+v", err, again.v)
	}

	// Pairing again replaces the device rather than adding a second one.
	pc.json("POST", "/api/pair", map[string]string{"name": "Sam’s PC"}, 200)
	pc.json("POST", "/api/pair/code", map[string]string{"code": lines.lastCode(t)}, 200)
	if n := len(g.keys.v.Devices); n != 1 {
		t.Fatalf("%d devices after pairing again", n)
	}
	if pc.jar["__Host-glance-device"] == value {
		t.Fatal("pairing again must issue a new token")
	}

	// Forgetting this device signs it out.
	id := pc.json("GET", "/api/me", nil, 200)["device"].(map[string]any)["id"].(string)
	if w := pc.do("DELETE", "/api/devices/"+id, nil); w.Code != 204 {
		t.Fatalf("forget: %d", w.Code)
	}
	if pc.json("GET", "/api/me", nil, 200)["paired"] != false {
		t.Fatal("forgotten device still paired")
	}
}

func TestPairingLimits(t *testing.T) {
	lines := captureLog(t)
	g := testGate(t, writeConfig(t, `{"read":"x","control":"x"}`))
	mux := http.NewServeMux()
	accessRoutes(mux, g)

	// Five wrong codes end a request.
	pc := behindProxy(t, mux)
	pc.json("POST", "/api/pair", map[string]string{"name": "pc"}, 200)
	code := lines.lastCode(t)
	bad := "123456"
	if bad == code {
		bad = "654321"
	}
	for i := 1; i < pairTries; i++ {
		pc.json("POST", "/api/pair/code", map[string]string{"code": bad}, 400)
	}
	pc.json("POST", "/api/pair/code", map[string]string{"code": bad}, 410)
	pc.json("POST", "/api/pair/code", map[string]string{"code": code}, 410)

	// Ten wrong codes across requests pause pairing.
	paused := false
	for i := 0; i < 3 && !paused; i++ {
		b := newBrowser(t, mux, "https://glance.example", "127.0.0.1:4000", map[string]string{"X-Forwarded-Proto": "https", "CF-Connecting-IP": "198.51.100.10"})
		b.json("POST", "/api/pair", map[string]string{"name": "x"}, 200)
		for j := 0; j < pairTries; j++ {
			w := b.do("POST", "/api/pair/code", map[string]string{"code": bad})
			if strings.Contains(w.Body.String(), "paused") {
				paused = true
				break
			}
		}
	}
	if !paused {
		t.Fatal("pairing must pause after many wrong codes")
	}
	if w := pc.do("POST", "/api/pair", map[string]string{"name": "pc"}); w.Code != 429 {
		t.Fatalf("while paused: %d", w.Code)
	}
	// After the pause it works again.
	g.keys.now = func() time.Time { return time.Now().Add(lockFor + time.Minute) }
	pc.json("POST", "/api/pair", map[string]string{"name": "pc"}, 200)

	// Requests expire.
	g.keys.now = func() time.Time { return time.Now().Add(lockFor + pairFor + 2*time.Minute) }
	pc.json("POST", "/api/pair/code", map[string]string{"code": lines.lastCode(t)}, 410)
}

func TestWhereDevicesMayPair(t *testing.T) {
	captureLog(t)
	cases := []struct {
		name, docker, base, peer string
		headers                  map[string]string
		want                     int
	}{
		{"plain HTTP on the LAN", `{"read":"x"}`, "http://192.168.1.5:7070", "192.168.1.20:1", nil, 403},
		{"plain HTTP when allowed", `{"read":"x","allowHTTP":true}`, "http://192.168.1.5:7070", "192.168.1.20:1", nil, 200},
		{"localhost on the server", `{"read":"x"}`, "http://localhost:7070", "127.0.0.1:1", nil, 200},
		{"a LAN device claiming HTTPS", `{"read":"x"}`, "http://192.168.1.5:7070", "192.168.1.20:1", map[string]string{"X-Forwarded-Proto": "https"}, 403},
		{"HTTPS proxy, home", `{"read":"x"}`, "https://glance.example", "127.0.0.1:1", map[string]string{"X-Forwarded-Proto": "https", "CF-Connecting-IP": "198.51.100.10"}, 200},
		{"HTTPS proxy, away", `{"read":"x"}`, "https://glance.example", "127.0.0.1:1", map[string]string{"X-Forwarded-Proto": "https", "CF-Connecting-IP": "203.0.113.9"}, 403},
		{"HTTPS proxy, away, allowed", `{"read":"x","away":"passkey"}`, "https://glance.example", "127.0.0.1:1", map[string]string{"X-Forwarded-Proto": "https", "CF-Connecting-IP": "203.0.113.9"}, 200},
	}
	for _, c := range cases {
		g := testGate(t, writeConfig(t, c.docker))
		mux := http.NewServeMux()
		accessRoutes(mux, g)
		b := newBrowser(t, mux, c.base, c.peer, c.headers)
		if w := b.do("POST", "/api/pair", map[string]string{"name": "x"}); w.Code != c.want {
			t.Errorf("%s: got %d, want %d: %s", c.name, w.Code, c.want, w.Body)
		}
	}
}

func TestApprovingFromAPairedDevice(t *testing.T) {
	captureLog(t)
	g := testGate(t, writeConfig(t, `{"read":"x","control":"x"}`))
	mux := http.NewServeMux()
	accessRoutes(mux, g)
	pc := behindProxy(t, mux)
	pc.jar["__Host-glance-device"] = pairForTest(g.keys, "PC")

	phone := behindProxy(t, mux)
	match := phone.json("POST", "/api/pair", map[string]string{"name": "Phone"}, 200)["match"]
	if s := phone.json("GET", "/api/pair", nil, 200); s["state"] != "waiting" {
		t.Fatalf("status: %v", s)
	}
	list := pc.json("GET", "/api/devices", nil, 200)
	reqs := list["requests"].([]any)
	if len(reqs) != 1 || reqs[0].(map[string]any)["match"] != match {
		t.Fatalf("requests: %v", list)
	}
	// An unpaired browser cannot approve anything.
	stranger := behindProxy(t, mux)
	id := reqs[0].(map[string]any)["id"].(string)
	stranger.json("POST", "/api/devices/requests/"+id+"/approve", nil, 401)

	if w := pc.do("POST", "/api/devices/requests/"+id+"/approve", nil); w.Code != 204 {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if s := phone.json("GET", "/api/pair", nil, 200); s["state"] != "approved" {
		t.Fatalf("after approval: %v", s)
	}
	if phone.json("GET", "/api/me", nil, 200)["paired"] != true {
		t.Fatal("phone not paired")
	}
	if s := phone.json("GET", "/api/pair", nil, 200); s["state"] != "gone" {
		t.Fatalf("an approval is claimed once: %v", s)
	}

	// Denying ends the request.
	tablet := behindProxy(t, mux)
	tablet.json("POST", "/api/pair", map[string]string{"name": "Tablet"}, 200)
	for _, r := range pc.json("GET", "/api/devices", nil, 200)["requests"].([]any) {
		pc.do("POST", "/api/devices/requests/"+r.(map[string]any)["id"].(string)+"/deny", nil)
	}
	if s := tablet.json("GET", "/api/pair", nil, 200); s["state"] != "gone" {
		t.Fatalf("denied: %v", s)
	}

	// Removing a device cuts it off at once.
	var phoneID string
	for _, d := range pc.json("GET", "/api/devices", nil, 200)["devices"].([]any) {
		if d.(map[string]any)["name"] == "Phone" {
			phoneID = d.(map[string]any)["id"].(string)
		}
	}
	if w := pc.do("DELETE", "/api/devices/"+phoneID, nil); w.Code != 204 {
		t.Fatalf("remove: %d", w.Code)
	}
	phone.json("GET", "/api/devices", nil, 401)
}

// ---------- A software authenticator ----------

type softKey struct {
	id    []byte
	alg   int
	ec    *ecdsa.PrivateKey
	ed    ed25519.PrivateKey
	count uint32
	flags byte
}

func newSoftKey(t *testing.T, alg int) *softKey {
	s := &softKey{id: make([]byte, 16), alg: alg, flags: 0x01 | 0x04}
	rand.Read(s.id)
	var err error
	switch alg {
	case algES256:
		s.ec, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case algEdDSA:
		_, s.ed, err = ed25519.GenerateKey(rand.Reader)
	}
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *softKey) spki() []byte {
	var pub crypto.PublicKey
	if s.ec != nil {
		pub = &s.ec.PublicKey
	} else {
		pub = s.ed.Public()
	}
	b, _ := x509.MarshalPKIXPublicKey(pub)
	return b
}

func (s *softKey) authData(rp string, attested bool) []byte {
	h := sha256.Sum256([]byte(rp))
	a := append(h[:], s.flags)
	a = binary.BigEndian.AppendUint32(a, s.count)
	if attested {
		a[32] |= 0x40
		a = append(a, make([]byte, 16)...) // AAGUID
		a = binary.BigEndian.AppendUint16(a, uint16(len(s.id)))
		a = append(a, s.id...)
		a = append(a, 0xa0) // stands in for the COSE key, which Glance does not read
	}
	return a
}

func clientJSON(kind string, challenge []byte, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": kind, "challenge": base64.RawURLEncoding.EncodeToString(challenge), "origin": origin, "crossOrigin": false})
	return b
}

func (s *softKey) sign(authData, cdj []byte) []byte {
	h := sha256.Sum256(cdj)
	msg := append(append([]byte{}, authData...), h[:]...)
	if s.ed != nil {
		return ed25519.Sign(s.ed, msg)
	}
	d := sha256.Sum256(msg)
	sig, _ := ecdsa.SignASN1(rand.Reader, s.ec, d[:])
	return sig
}

func enc(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// create answers an "add" options request the way navigator.credentials.create would.
func (s *softKey) create(opts map[string]any, origin string) Registration {
	ch, _ := base64.RawURLEncoding.DecodeString(opts["challenge"].(string))
	rp := opts["rp"].(map[string]any)["id"].(string)
	return Registration{ID: enc(s.id), ClientData: enc(clientJSON("webauthn.create", ch, origin)), AuthData: enc(s.authData(rp, true)), PublicKey: enc(s.spki()), Alg: s.alg, Name: "Test key"}
}

// get answers a "check" options request the way navigator.credentials.get would.
func (s *softKey) get(opts map[string]any, origin string) Assertion {
	ch, _ := base64.RawURLEncoding.DecodeString(opts["challenge"].(string))
	s.count++
	ad := s.authData(opts["rpId"].(string), false)
	cdj := clientJSON("webauthn.get", ch, origin)
	return Assertion{ID: enc(s.id), ClientData: enc(cdj), AuthData: enc(ad), Signature: enc(s.sign(ad, cdj))}
}

func TestPasskeys(t *testing.T) {
	captureLog(t)
	for _, alg := range []int{algES256, algEdDSA} {
		g := testGate(t, writeConfig(t, `{"read":"x","control":"x"}`))
		mux := http.NewServeMux()
		accessRoutes(mux, g)
		pc := behindProxy(t, mux)
		pc.jar["__Host-glance-device"] = pairForTest(g.keys, "PC")
		const origin = "https://glance.example"
		key := newSoftKey(t, alg)

		opts := pc.json("POST", "/api/passkeys/options", map[string]string{"purpose": "add"}, 200)
		if opts["rp"].(map[string]any)["id"] != "glance.example" {
			t.Fatalf("rp: %v", opts)
		}
		// A passkey made on another site is refused.
		pc.json("POST", "/api/passkeys", key.create(opts, "https://evil.example"), 400)
		// The challenge was used up by that attempt.
		pc.json("POST", "/api/passkeys", key.create(opts, origin), 400)

		opts = pc.json("POST", "/api/passkeys/options", map[string]string{"purpose": "add"}, 200)
		pc.json("POST", "/api/passkeys", key.create(opts, origin), 200)
		if len(g.keys.v.Passkeys) != 1 || g.keys.v.Passkeys[0].RP != "glance.example" {
			t.Fatalf("stored: %+v", g.keys.v.Passkeys)
		}
		g.keys.mu.Lock()
		g.keys.checked = map[string]time.Time{}
		g.keys.mu.Unlock()

		check := func(want int, tweak func(*Assertion)) {
			t.Helper()
			o := pc.json("POST", "/api/passkeys/options", map[string]string{"purpose": "check"}, 200)
			a := key.get(o, origin)
			if tweak != nil {
				tweak(&a)
			}
			pc.json("POST", "/api/passkeys/check", a, want)
		}
		check(403, func(a *Assertion) { // tampered signature
			sig, _ := base64.RawURLEncoding.DecodeString(a.Signature)
			sig[len(sig)-1] ^= 1
			a.Signature = enc(sig)
		})
		check(403, func(a *Assertion) { // signed by someone else
			other := newSoftKey(t, alg)
			ad, _ := base64.RawURLEncoding.DecodeString(a.AuthData)
			cd, _ := base64.RawURLEncoding.DecodeString(a.ClientData)
			a.Signature = enc(other.sign(ad, cd))
		})
		key.flags = 0x01 // no fingerprint, face or PIN
		check(403, nil)
		key.flags = 0x01 | 0x04
		check(200, nil)
		if _, ok := g.keys.isChecked(g.keys.v.Devices[0].ID); !ok {
			t.Fatal("not checked after a good passkey")
		}
		// A replayed answer is refused: its challenge is gone.
		o := pc.json("POST", "/api/passkeys/options", map[string]string{"purpose": "check"}, 200)
		a := key.get(o, origin)
		pc.json("POST", "/api/passkeys/check", a, 200)
		pc.json("POST", "/api/passkeys/check", a, 403)
		// A counter that goes backwards means a cloned key.
		key.count = 0
		check(403, nil)
	}
}

func TestPasskeyRules(t *testing.T) {
	captureLog(t)
	g := testGate(t, writeConfig(t, `{"read":"x","control":"x","away":"passkey"}`))
	mux := http.NewServeMux()
	accessRoutes(mux, g)
	pc := behindProxy(t, mux)
	pc.jar["__Host-glance-device"] = pairForTest(g.keys, "PC")
	cfg, _ := loadConfig(g.config)
	req := func(home bool) *http.Request {
		r := httptest.NewRequest("POST", "https://glance.example/x", nil)
		r.RemoteAddr = "127.0.0.1:1"
		r.Header.Set("X-Forwarded-Proto", "https")
		if !home {
			r.Header.Set("CF-Connecting-IP", "203.0.113.9")
		}
		r.AddCookie(&http.Cookie{Name: "__Host-glance-device", Value: pc.jar["__Host-glance-device"]})
		return r
	}
	judge := func(home bool, need level) verdict { return g.keys.judge(req(home), cfg, g.homeList(), need) }

	// No passkey yet: everything at home, nothing away.
	if !judge(true, canRisk).ok() || judge(false, canAct).ok() {
		t.Fatal("without passkeys: risky at home, nothing away")
	}
	// The first passkey only shortly after pairing.
	later := func() time.Time { return time.Now().Add(firstKeyFor + time.Minute) }
	g.keys.now = later
	pc.json("POST", "/api/passkeys/options", map[string]string{"purpose": "add"}, 403)
	g.keys.now = time.Now

	key := newSoftKey(t, algES256)
	opts := pc.json("POST", "/api/passkeys/options", map[string]string{"purpose": "add"}, 200)
	pc.json("POST", "/api/passkeys", key.create(opts, "https://glance.example"), 200)
	// Adding a passkey counts as a check; let it lapse.
	g.keys.now = later
	if v := judge(true, canAct); !v.ok() {
		t.Fatalf("start and stop at home need no passkey: %v", v.message)
	}
	if v := judge(true, canRisk); v.need != "passkey" {
		t.Fatalf("updates need the passkey: %+v", v)
	}
	if v := judge(false, canAct); v.need != "passkey" {
		t.Fatalf("away needs the passkey: %+v", v)
	}
	o := pc.json("POST", "/api/passkeys/options", map[string]string{"purpose": "check"}, 200)
	pc.json("POST", "/api/passkeys/check", key.get(o, "https://glance.example"), 200)
	if !judge(true, canRisk).ok() || !judge(false, canAct).ok() {
		t.Fatal("after the check, risky and away work")
	}
	// The check wears off.
	g.keys.now = func() time.Time { return later().Add(checkFor + time.Minute) }
	if judge(false, canAct).ok() {
		t.Fatal("the check must wear off")
	}
	// A second passkey needs the first one.
	pc.json("POST", "/api/passkeys/options", map[string]string{"purpose": "add"}, 403)

	// Away mode off: a paired device only looks from away, passkey or not.
	off := testGate(t, writeConfig(t, `{"read":"x","control":"x"}`))
	off.keys = g.keys
	cfgOff, _ := loadConfig(off.config)
	if v := off.keys.judge(req(false), cfgOff, g.homeList(), canAct); v.status != http.StatusForbidden {
		t.Fatalf("away off: %+v", v)
	}
	if !off.keys.judge(req(false), cfgOff, g.homeList(), canLook).ok() {
		t.Fatal("a paired device may look from away")
	}
}

func TestPasskeysNeedANameAndHTTPS(t *testing.T) {
	for host, want := range map[string]string{
		"http://192.168.1.5:7070": "name",
		"http://myserver:7070":    "HTTPS",
		"http://localhost:7070":   "",
	} {
		r := httptest.NewRequest("GET", host+"/", nil)
		if got := passkeysRefused(r); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", host, got)
		}
	}
}

func TestOldPasswordConfigsStillLoad(t *testing.T) {
	if _, err := loadConfig(writeConfig(t, `{"read":"x","password":"short"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfig(writeConfig(t, `{"read":"x","away":"always"}`)); err == nil {
		t.Fatal("an unknown away mode must be refused")
	}
}
