package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	slotSeconds = 30 * 60 // one bar of the 24 hour strip
	slotCount   = 48
	dayCount    = 30
	eventCount  = 100
)

// tally counts checks in one period; At is the unix time divided by its length.
type tally struct {
	At    int64 `json:"at"`
	Up    int   `json:"up"`
	Total int   `json:"total"`
}

func addTally(list []tally, at int64, up bool, keep int) []tally {
	if len(list) == 0 || list[len(list)-1].At != at {
		list = append(list, tally{At: at})
	}
	last := &list[len(list)-1]
	last.Total++
	if up {
		last.Up++
	}
	for len(list) > 0 && list[0].At <= at-int64(keep) {
		list = list[1:]
	}
	return list
}

// share is the percentage of good checks, or -1 with none.
func share(list []tally) float64 {
	up, total := 0, 0
	for _, t := range list {
		up, total = up+t.Up, total+t.Total
	}
	if total == 0 {
		return -1
	}
	return 100 * float64(up) / float64(total)
}

type record struct {
	Up    bool    `json:"up"`
	Since int64   `json:"since"` // when Up last changed
	Fails int     `json:"fails"`
	Slots []tally `json:"slots"`
	Days  []tally `json:"days"`

	// The public link, for services that also have a local one. It counts as
	// down only if it has worked before: some routers cannot reach their own
	// public address from inside, and that is not an outage.
	PublicSeen  bool `json:"publicSeen,omitempty"`
	PublicDown  bool `json:"publicDown,omitempty"`
	PublicFails int  `json:"publicFails,omitempty"`
}

// observePublic records one check of the public link and returns the state to
// show, plus a message if it changed. While the service itself is down the link
// says nothing new, so it is left alone.
func (r *record) observePublic(name, got string, up bool) (state, news string) {
	switch {
	case got == "":
		r.PublicSeen, r.PublicDown, r.PublicFails = false, false, 0
		return "", ""
	case got == "up":
		if r.PublicDown {
			news = fmt.Sprintf("✅ %s opens from outside again", name)
		}
		r.PublicSeen, r.PublicDown, r.PublicFails = true, false, 0
	case up && r.PublicSeen:
		r.PublicFails++
		if r.PublicFails >= 2 && !r.PublicDown {
			r.PublicDown = true
			news = fmt.Sprintf("🟠 %s works at home, but its public link is down", name)
		}
	}
	switch {
	case !r.PublicSeen:
		return "unseen", news
	case r.PublicDown:
		return "down", news
	}
	return "up", news
}

type Event struct {
	At    int64  `json:"at"`
	Name  string `json:"name"`
	Up    bool   `json:"up"`
	After int64  `json:"after"` // seconds the previous state lasted
}

type memory struct {
	Services map[string]*record `json:"services"`
	Events   []Event            `json:"events"`
	Alerts   map[string]bool    `json:"alerts"`
	// Ignored holds containers whose "isn't on this page" note was dismissed.
	Ignored map[string]bool `json:"ignored,omitempty"`
	// Added are services put on the page with "Add to page". loadConfig appends them
	// to the ones in the config file.
	Added []Service `json:"added,omitempty"`
}

// extra is a copy of memory.Added for loadConfig, which has no Monitor to ask.
// ponytail: a package variable, since the config is loaded in a dozen places.
var extra atomic.Pointer[[]Service]

// Monitor checks services in the background, remembers what happened and says
// when something changes.
type Monitor struct {
	mu     sync.Mutex
	path   string // state file, "" to keep nothing
	state  memory
	latest []Status
	ready  chan struct{} // closed after the first round
	once   sync.Once
	soon   chan struct{} // asks for an early look at what is down
}

func newMonitor(path string) *Monitor {
	m := &Monitor{path: path, ready: make(chan struct{}), soon: make(chan struct{}, 1)}
	if path != "" {
		b, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(b, &m.state)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("state %s unreadable, starting fresh: %v", path, err)
			os.Rename(path, path+".bad")
			m.state = memory{}
		}
	}
	if m.state.Services == nil {
		m.state.Services = map[string]*record{}
	}
	if m.state.Alerts == nil {
		m.state.Alerts = map[string]bool{}
	}
	m.publish()
	return m
}

func (m *Monitor) publish() {
	a := slices.Clone(m.state.Added)
	extra.Store(&a)
}

// addService puts a service on the page. Adding one that is there is not an error.
func (m *Monitor) addService(s Service) error {
	m.mu.Lock()
	if slices.ContainsFunc(m.state.Added, func(x Service) bool { return x.Container == s.Container }) {
		m.mu.Unlock()
		return nil
	}
	if len(m.state.Added) >= 100 {
		m.mu.Unlock()
		return errors.New("too many added services")
	}
	m.state.Added = append(m.state.Added, s)
	m.publish()
	m.mu.Unlock()
	return m.save()
}

// removeService takes back one that was added. The config file is never touched.
func (m *Monitor) removeService(container string) error {
	m.mu.Lock()
	m.state.Added = slices.DeleteFunc(m.state.Added, func(x Service) bool { return x.Container == container })
	m.publish()
	m.mu.Unlock()
	return m.save()
}

// observe records one round of checks and returns messages worth sending. A
// service is called down only after two failures in a row, so one slow answer
// does not wake anyone.
func (m *Monitor) observe(results []Status, now time.Time) (news []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := now.Unix()
	seen := map[string]bool{}
	out := make([]Status, 0, len(results))
	for _, s := range results {
		seen[s.Name] = true
		r := m.state.Services[s.Name]
		if r == nil {
			r = &record{Up: s.Up, Since: t}
			m.state.Services[s.Name] = r
		}
		if s.Up {
			r.Fails = 0
		} else {
			r.Fails++
		}
		if r.Up != s.Up && (s.Up || r.Fails >= 2) {
			e := Event{At: t, Name: s.Name, Up: s.Up, After: t - r.Since}
			r.Up, r.Since = s.Up, t
			m.state.Events = append(m.state.Events, e)
			if len(m.state.Events) > eventCount {
				m.state.Events = m.state.Events[len(m.state.Events)-eventCount:]
			}
			if s.Up {
				news = append(news, fmt.Sprintf("✅ %s is back after %s", s.Name, span(e.After)))
			} else {
				news = append(news, fmt.Sprintf("🔴 %s is down", s.Name))
			}
		}
		r.Slots = addTally(r.Slots, t/slotSeconds, s.Up, slotCount)
		r.Days = addTally(r.Days, t/86400, s.Up, dayCount)

		public, told := r.observePublic(s.Name, s.Public, s.Up)
		if told != "" {
			news = append(news, told)
		}
		s.Public = public

		s.Up, s.Since = r.Up, r.Since
		if !s.Up {
			s.MS = 0
		}
		s.Day, s.Month = share(r.Slots), share(r.Days)
		s.Bars = make([]float64, slotCount)
		for i := range s.Bars {
			s.Bars[i] = -1
		}
		for _, slot := range r.Slots {
			if i := slotCount - 1 - int(t/slotSeconds-slot.At); i >= 0 && i < slotCount {
				s.Bars[i] = float64(slot.Up) / float64(slot.Total)
			}
		}
		out = append(out, s)
	}
	for name := range m.state.Services {
		if !seen[name] {
			delete(m.state.Services, name)
		}
	}
	m.latest = out
	return news
}

// limit raises an alert once when value reaches high, and re-arms below low.
func (m *Monitor) limit(key string, value, high, low float64, message string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case value >= high && !m.state.Alerts[key]:
		m.state.Alerts[key] = true
		return []string{message}
	case value < low:
		delete(m.state.Alerts, key)
	}
	return nil
}

func (m *Monitor) ignoring(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.Ignored[name]
}

// ignore remembers, or forgets, that a container needs no note on the page.
func (m *Monitor) ignore(name string, on bool) error {
	if !containerName.MatchString(name) {
		return errors.New("not a container name")
	}
	m.mu.Lock()
	if on {
		if len(m.state.Ignored) >= 300 {
			m.mu.Unlock()
			return errors.New("too many hidden notes")
		}
		if m.state.Ignored == nil {
			m.state.Ignored = map[string]bool{}
		}
		m.state.Ignored[name] = true
	} else {
		delete(m.state.Ignored, name)
	}
	m.mu.Unlock()
	return m.save()
}

func (m *Monitor) save() error {
	if m.path == "" {
		return nil
	}
	m.mu.Lock()
	b, err := json.Marshal(m.state)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	// Write beside, then rename, so a crash never leaves half a file.
	if err := os.WriteFile(m.path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(m.path+".tmp", m.path)
}

func (m *Monitor) round(ctx context.Context, cfg Config) {
	news := m.observe(checkAll(ctx, cfg.Services), time.Now())
	disks := cfg.Disks
	if len(disks) == 0 {
		disks = []string{"/"}
	}
	for _, path := range disks {
		if d, err := diskUsage(path); err == nil && d.Total > 0 {
			full := 100 * float64(d.Used) / float64(d.Total)
			news = append(news, m.limit("disk:"+path, full, 90, 85, fmt.Sprintf("💾 Disk %s is %.0f%% full", path, full))...)
		}
	}
	if t := hottest(); t > 0 {
		news = append(news, m.limit("temp", t, 85, 75, fmt.Sprintf("🌡️ Server sensor at %.0f°C", t))...)
	}
	m.once.Do(func() { close(m.ready) })
	if err := m.save(); err != nil {
		log.Printf("save state: %v", err)
	}
	if len(news) > 0 && cfg.Notify != "" {
		// ponytail: one attempt, failures only logged. Queue if alerts get lost.
		if err := notify(ctx, cfg.Notify, cfg.Title, strings.Join(news, "\n")); err != nil {
			log.Printf("notify: %v", err)
		}
	}
}

// run checks forever. The config is reread each round.
func (m *Monitor) run(configPath string, every time.Duration) {
	for {
		if cfg, err := loadConfig(configPath); err != nil {
			log.Print(err)
		} else {
			m.round(context.Background(), cfg)
		}
		m.wait(configPath, every)
	}
}

// wait returns when the next round is due. After a container was started, it
// looks every two seconds for a minute and returns as soon as something that was
// down answers, so the page does not call a running app dead. Failures here count
// for nothing: an app that is still starting is not news.
func (m *Monitor) wait(configPath string, every time.Duration) {
	next := time.After(every)
	var look <-chan time.Time
	var until time.Time
	for {
		select {
		case <-next:
			return
		case <-m.soon:
			until = time.Now().Add(time.Minute)
			look = time.After(time.Second)
		case <-look:
			look = nil
			if cfg, err := loadConfig(configPath); err == nil && m.recovered(context.Background(), cfg.Services) {
				return
			}
			if time.Now().Before(until) {
				look = time.After(2 * time.Second)
			}
		}
	}
}

// expect says a container was just started. It never blocks.
func (m *Monitor) expect() {
	select {
	case m.soon <- struct{}{}:
	default:
	}
}

// recovered reports whether any service last seen down answers now.
func (m *Monitor) recovered(ctx context.Context, services []Service) bool {
	down := map[string]bool{}
	for _, s := range m.last() {
		down[s.Name] = !s.Up
	}
	var ask []Service
	for _, s := range services {
		if down[s.Name] {
			ask = append(ask, s)
		}
	}
	for _, s := range checkAll(ctx, ask) {
		if s.Up {
			return true
		}
	}
	return false
}

// statuses waits for the first round, then returns the latest.
func (m *Monitor) statuses(ctx context.Context) []Status {
	select {
	case <-m.ready:
	case <-ctx.Done():
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Status{}, m.latest...)
}

// last returns what is known now, without waiting for the first round.
func (m *Monitor) last() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Status{}, m.latest...)
}

// events returns what changed, newest first.
func (m *Monitor) events() []Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Event{}
	for i := len(m.state.Events) - 1; i >= 0; i-- {
		out = append(out, m.state.Events[i])
	}
	return out
}

func span(seconds int64) string {
	d := time.Duration(seconds) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", seconds)
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd", int(d.Hours())/24)
}

// notify sends a message. Discord webhooks want JSON; ntfy and most others take
// the text as the body.
func notify(ctx context.Context, target, title, text string) error {
	u, err := url.Parse(target)
	if err != nil {
		return errors.New("notify URL is invalid")
	}
	body, kind := text, "text/plain; charset=utf-8"
	if h := u.Hostname(); (h == "discord.com" || h == "discordapp.com") && strings.HasPrefix(u.Path, "/api/webhooks/") {
		b, err := json.Marshal(map[string]string{"content": "**" + title + "**\n" + text})
		if err != nil {
			return err
		}
		body, kind = string(b), "application/json"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", target, strings.NewReader(body))
	if err != nil {
		return errors.New("notify URL is invalid")
	}
	req.Header.Set("Content-Type", kind)
	req.Header.Set("Title", title)
	res, err := apiClient.Do(req)
	if err != nil {
		// The URL is a secret, so leave it out of the log.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode >= 300 {
		return fmt.Errorf("answered %s", res.Status)
	}
	return nil
}

func statusHandler(m *Monitor) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(m.statuses(r.Context()))
	}
}
