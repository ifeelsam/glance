package main

// Passkeys, with WebAuthn verified here rather than by a library. The browser
// hands over the credential's public key as SPKI (getPublicKey()), so no CBOR
// parsing is needed. Attestation is "none": Glance does not care which maker's
// authenticator it is, only that the same key signs later.

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"time"
)

// COSE algorithm numbers the browser may pick from.
const (
	algES256 = -7
	algEdDSA = -8
	algRS256 = -257
)

// Passkey is a credential that may confirm risky actions.
type Passkey struct {
	ID      string    `json:"id"` // credential ID, base64url
	Name    string    `json:"name"`
	RP      string    `json:"rp"` // the hostname it was made for
	Alg     int       `json:"alg"`
	Key     []byte    `json:"key"` // SPKI DER
	Count   uint32    `json:"count"`
	Device  string    `json:"device"` // name of the device that added it
	Created time.Time `json:"created"`
	Used    time.Time `json:"used,omitzero"`
}

// rpID is the hostname passkeys are bound to.
func rpID(r *http.Request) string { return hostOnly(r) }

// expectedOrigin is what the browser writes into clientDataJSON for this page.
func expectedOrigin(r *http.Request) string {
	if secure(r) {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

// passkeysRefused says why passkeys cannot work on this address, or "".
// Browsers allow WebAuthn only in a secure context and never for IP addresses.
func passkeysRefused(r *http.Request) string {
	host := rpID(r)
	if _, err := netip.ParseAddr(host); err == nil {
		return "Passkeys need Glance opened by a name, not an IP address."
	}
	if !secure(r) && host != "localhost" {
		return "Passkeys need Glance opened over HTTPS."
	}
	return ""
}

// newChallenge remembers a one-time challenge for a device.
func (k *keyring) newChallenge(device, purpose string) []byte {
	b := make([]byte, 32)
	rand.Read(b)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.challenges[device] = challenge{value: b, purpose: purpose, until: k.now().Add(2 * time.Minute)}
	return b
}

// takeChallenge returns the device's challenge for purpose and forgets it, so a
// signed answer cannot be replayed.
func (k *keyring) takeChallenge(device, purpose string) ([]byte, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	c, ok := k.challenges[device]
	delete(k.challenges, device)
	if !ok || c.purpose != purpose || k.now().After(c.until) {
		return nil, false
	}
	return c.value, true
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// checkClientData verifies what the browser says it signed for.
func checkClientData(raw []byte, kind string, want []byte, origin string) error {
	var c clientData
	if err := json.Unmarshal(raw, &c); err != nil {
		return errors.New("unreadable client data")
	}
	if c.Type != kind {
		return fmt.Errorf("client data is %q, not %q", c.Type, kind)
	}
	got, err := base64.RawURLEncoding.DecodeString(c.Challenge)
	if err != nil || subtle.ConstantTimeCompare(got, want) != 1 {
		return errors.New("the challenge does not match")
	}
	if c.Origin != origin {
		return fmt.Errorf("made on %s, expected %s", c.Origin, origin)
	}
	if c.CrossOrigin {
		return errors.New("made inside another site's frame")
	}
	return nil
}

// checkAuthData verifies the authenticator's data: made for this host, with the
// person present and verified (fingerprint, face or PIN). It returns the
// signature counter.
func checkAuthData(a []byte, rp string) (uint32, error) {
	if len(a) < 37 {
		return 0, errors.New("authenticator data too short")
	}
	h := sha256.Sum256([]byte(rp))
	if !bytes.Equal(a[:32], h[:]) {
		return 0, errors.New("the passkey belongs to another site")
	}
	flags := a[32]
	if flags&0x01 == 0 {
		return 0, errors.New("no one was present")
	}
	if flags&0x04 == 0 {
		return 0, errors.New("the person was not verified")
	}
	return binary.BigEndian.Uint32(a[33:37]), nil
}

// attestedID reads the credential ID from registration authenticator data.
func attestedID(a []byte) ([]byte, error) {
	if len(a) < 55 || a[32]&0x40 == 0 {
		return nil, errors.New("no credential in the authenticator data")
	}
	n := int(binary.BigEndian.Uint16(a[53:55]))
	if len(a) < 55+n {
		return nil, errors.New("credential ID cut short")
	}
	return a[55 : 55+n], nil
}

// parseKey checks that an SPKI public key is one Glance can verify with alg.
func parseKey(alg int, spki []byte) (crypto.PublicKey, error) {
	pub, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, errors.New("unreadable public key")
	}
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		if alg == algES256 && k.Curve == elliptic.P256() {
			return k, nil
		}
	case ed25519.PublicKey:
		if alg == algEdDSA {
			return k, nil
		}
	case *rsa.PublicKey:
		if alg == algRS256 && k.N.BitLen() >= 2048 {
			return k, nil
		}
	}
	return nil, fmt.Errorf("unsupported key for algorithm %d", alg)
}

// verify checks an assertion signature over authData || SHA-256(clientData).
func verify(alg int, spki, authData, clientDataJSON, sig []byte) error {
	pub, err := parseKey(alg, spki)
	if err != nil {
		return err
	}
	cd := sha256.Sum256(clientDataJSON)
	msg := append(slices.Clone(authData), cd[:]...)
	digest := sha256.Sum256(msg)
	ok := false
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		ok = ecdsa.VerifyASN1(k, digest[:], sig)
	case ed25519.PublicKey:
		ok = ed25519.Verify(k, msg, sig)
	case *rsa.PublicKey:
		ok = rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sig) == nil
	}
	if !ok {
		return errors.New("the signature does not match")
	}
	return nil
}

// Registration is what the page sends after navigator.credentials.create().
type Registration struct {
	ID         string `json:"id"` // base64url
	ClientData string `json:"clientData"`
	AuthData   string `json:"authData"`
	PublicKey  string `json:"publicKey"` // SPKI from getPublicKey()
	Alg        int    `json:"alg"`
	Name       string `json:"name"`
}

// Assertion is what the page sends after navigator.credentials.get().
type Assertion struct {
	ID         string `json:"id"`
	ClientData string `json:"clientData"`
	AuthData   string `json:"authData"`
	Signature  string `json:"signature"`
}

func unb64(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// canAddPasskey says whether this device may add a passkey now. The first one
// only shortly after pairing: someone who stole a device's cookie later must not
// be able to add their own passkey and get past every check.
func (k *keyring) canAddPasskey(d *Device) (bool, string) {
	if k.passkeyCount() > 0 {
		if _, ok := k.isChecked(d.ID); ok {
			return true, ""
		}
		return false, "Confirm with an existing passkey first."
	}
	if k.now().Sub(d.Created) <= firstKeyFor {
		return true, ""
	}
	return false, "The first passkey can be added only in the first 15 minutes after pairing. Pair this device again to add one."
}

// register verifies a new passkey and stores it.
func (k *keyring) register(r *http.Request, d *Device, reg Registration) (Passkey, error) {
	want, ok := k.takeChallenge(d.ID, "add")
	if !ok {
		return Passkey{}, errors.New("the request expired, try again")
	}
	if allowed, why := k.canAddPasskey(d); !allowed {
		return Passkey{}, errors.New(why)
	}
	id, err1 := unb64(reg.ID)
	cdj, err2 := unb64(reg.ClientData)
	ad, err3 := unb64(reg.AuthData)
	spki, err4 := unb64(reg.PublicKey)
	if err := errors.Join(err1, err2, err3, err4); err != nil || len(id) == 0 || len(id) > 1023 {
		return Passkey{}, errors.New("malformed passkey")
	}
	if err := checkClientData(cdj, "webauthn.create", want, expectedOrigin(r)); err != nil {
		return Passkey{}, err
	}
	count, err := checkAuthData(ad, rpID(r))
	if err != nil {
		return Passkey{}, err
	}
	if inner, err := attestedID(ad); err != nil || !bytes.Equal(inner, id) {
		return Passkey{}, errors.New("the credential ID does not match")
	}
	if _, err := parseKey(reg.Alg, spki); err != nil {
		return Passkey{}, err
	}
	p := Passkey{ID: reg.ID, Name: cleanName(reg.Name), RP: rpID(r), Alg: reg.Alg, Key: spki, Count: count, Device: d.Name, Created: k.now()}
	k.mu.Lock()
	defer k.mu.Unlock()
	if slices.ContainsFunc(k.v.Passkeys, func(q Passkey) bool { return q.ID == p.ID }) {
		return Passkey{}, errors.New("that passkey is already added")
	}
	k.v.Passkeys = append(k.v.Passkeys, p)
	k.checked[d.ID] = k.now().Add(checkFor) // just proved it
	k.store()
	return p, nil
}

// check verifies a passkey assertion and marks the device as checked.
func (k *keyring) check(r *http.Request, d *Device, a Assertion) (time.Time, error) {
	want, ok := k.takeChallenge(d.ID, "check")
	if !ok {
		return time.Time{}, errors.New("the request expired, try again")
	}
	cdj, err1 := unb64(a.ClientData)
	ad, err2 := unb64(a.AuthData)
	sig, err3 := unb64(a.Signature)
	if errors.Join(err1, err2, err3) != nil {
		return time.Time{}, errors.New("malformed answer")
	}
	k.mu.Lock()
	i := slices.IndexFunc(k.v.Passkeys, func(p Passkey) bool { return p.ID == a.ID })
	var p Passkey
	if i >= 0 {
		p = k.v.Passkeys[i]
	}
	k.mu.Unlock()
	if i < 0 {
		return time.Time{}, errors.New("that passkey is not added here")
	}
	if p.RP != rpID(r) {
		return time.Time{}, fmt.Errorf("that passkey was made for %s", p.RP)
	}
	if err := checkClientData(cdj, "webauthn.get", want, expectedOrigin(r)); err != nil {
		return time.Time{}, err
	}
	count, err := checkAuthData(ad, p.RP)
	if err != nil {
		return time.Time{}, err
	}
	if err := verify(p.Alg, p.Key, ad, cdj, sig); err != nil {
		return time.Time{}, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	i = slices.IndexFunc(k.v.Passkeys, func(q Passkey) bool { return q.ID == a.ID })
	if i < 0 {
		return time.Time{}, errors.New("that passkey was just removed")
	}
	// A counter that goes backwards means the key was copied. Many passkeys
	// always report 0, which is allowed.
	if (count != 0 || k.v.Passkeys[i].Count != 0) && count <= k.v.Passkeys[i].Count {
		return time.Time{}, errors.New("the passkey's counter went backwards; it may have been cloned")
	}
	k.v.Passkeys[i].Count, k.v.Passkeys[i].Used = count, k.now()
	until := k.now().Add(checkFor)
	k.checked[d.ID] = until
	k.store()
	return until, nil
}

func (k *keyring) removePasskey(id string) (Passkey, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	i := slices.IndexFunc(k.v.Passkeys, func(p Passkey) bool { return p.ID == id })
	if i < 0 {
		return Passkey{}, false
	}
	p := k.v.Passkeys[i]
	k.v.Passkeys = slices.Delete(k.v.Passkeys, i, i+1)
	k.store()
	return p, true
}

// passkeyIDs lists the credential IDs made for a hostname.
func (k *keyring) passkeyIDs(rp string) []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	ids := []string{}
	for _, p := range k.v.Passkeys {
		if rp == "" || p.RP == rp {
			ids = append(ids, p.ID)
		}
	}
	return ids
}
