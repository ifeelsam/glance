package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// The control center: every container Docker runs, with live CPU and memory,
// start, stop, restart, logs, and updates.
//
// Reading uses docker.read. Start and stop use docker.control. Updating has to
// create containers, which is as good as root on the host, so it needs its own
// proxy, docker.update, and is off until that is set.

// Box is one container as the control center shows it.
type Box struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Title   string  `json:"title"`
	Image   string  `json:"image"`
	Project string  `json:"project"`
	State   string  `json:"state"`
	Status  string  `json:"status"`
	CPU     float64 `json:"cpu"` // percent of one core, or -1 until there are two samples
	Memory  uint64  `json:"memory"`
	Icon    string  `json:"icon"`
	Initial string  `json:"initial"`
	Brand   string  `json:"brand"`
	Open    string  `json:"open,omitempty"` // the app's page, when the config lists it
	Update  string  `json:"update"`         // "", "ready", "current", "local" or "failed"
	Locked  string  `json:"locked,omitempty"`
	Job     *Job    `json:"job,omitempty"`
	Ports   []int   `json:"ports,omitempty"` // published on the LAN, for a link to each
}

// Done is something someone did from the control center.
type Done struct {
	At    int64  `json:"at"`
	Name  string `json:"name"`
	What  string `json:"what"` // "start", "stop", "restart", "update"
	Error string `json:"error,omitempty"`
}

var done = struct {
	sync.Mutex
	list []Done
}{}

func logAction(name, what string, err error) {
	d := Done{At: time.Now().Unix(), Name: name, What: what}
	if err != nil {
		d.Error = err.Error()
	}
	done.Lock()
	defer done.Unlock()
	done.list = append(done.list, d)
	if len(done.list) > 40 {
		done.list = done.list[len(done.list)-40:]
	}
}

func recent() []Done {
	done.Lock()
	defer done.Unlock()
	out := make([]Done, 0, len(done.list))
	for i := len(done.list) - 1; i >= 0; i-- {
		out = append(out, done.list[i])
	}
	return out
}

// Job is an update in progress, or one that just ended.
type Job struct {
	Phase   string  `json:"phase"`
	Percent float64 `json:"percent"`
	Error   string  `json:"error,omitempty"`
	Done    bool    `json:"done"`
	ended   time.Time
}

var jobs = struct {
	sync.Mutex
	m map[string]*Job
}{m: map[string]*Job{}}

func setJob(name string, j Job) {
	jobs.Lock()
	defer jobs.Unlock()
	if j.Done {
		j.ended = time.Now()
	}
	jobs.m[name] = &j
}

func jobFor(name string) *Job {
	jobs.Lock()
	defer jobs.Unlock()
	j := jobs.m[name]
	if j != nil && j.Done && time.Since(j.ended) > 2*time.Minute {
		delete(jobs.m, name)
		return nil
	}
	if j == nil {
		return nil
	}
	c := *j
	return &c
}

func jobBusy(name string) bool {
	j := jobFor(name)
	return j != nil && !j.Done
}

// What the last update check found, by image reference.
var checked = struct {
	sync.Mutex
	at      time.Time
	result  map[string]string
	busy    bool
	updated map[string]time.Time // when Glance last updated an image itself
}{updated: map[string]time.Time{}, result: map[string]string{}}

var (
	containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	imageRef      = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*(:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?$`)
)

// Glance's own way into Docker: stopping or replacing it would cut the branch it
// sits on.
func ownProxy(name, image string) bool {
	return strings.Contains(image, "docker-socket-proxy") || strings.HasPrefix(name, "homelab-docker-")
}

// dockerLook finds a logo for a container: from the config if it is listed,
// else from its image or name.
func dockerLook(cfg Config, name, image string) (look, string, string) {
	title, open := name, ""
	for _, s := range cfg.Services {
		if s.Container == name {
			title, open = s.Name, s.Local
			if open == "" {
				open = s.Public
			}
			if l := lookFor(s); l.Icon != "" {
				return l, title, open
			}
		}
	}
	repo := image
	if i := strings.LastIndex(repo, "@"); i >= 0 {
		repo = repo[:i]
	}
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	last := repo[strings.LastIndex(repo, "/")+1:]
	aliases := map[string]string{
		"cloudflared": "cloudflare", "pgvecto-rs": "postgres", "postgresql": "postgres", "valkey": "redis",
		"docker-socket-proxy": "docker", "socket-proxy": "docker", "adguardhome": "adguard-home", "pihole": "pi-hole",
		"homeassistant": "home-assistant", "home-assistant-core": "home-assistant", "paperless": "paperless-ngx",
		"vaultwarden-server": "vaultwarden", "server": "", "app": "",
	}
	var tries []string
	for _, n := range []string{last, slug(name)} {
		n = strings.TrimPrefix(n, "docker-")
		tries = append(tries, n)
		for _, cut := range []string{"-server", "-machine-learning", "-web", "-app", "-ce", "-ee", "-core", "-postgres", "-redis", "-db"} {
			tries = append(tries, strings.TrimSuffix(n, cut))
		}
		if p := strings.Split(n, "-"); len(p) > 1 {
			tries = append(tries, p[0])
		}
	}
	for _, t := range tries {
		if a, ok := aliases[t]; ok {
			t = a
		}
		if t == "" {
			continue
		}
		if iconURL(t) != "" {
			return lookFor(Service{Name: title, Icon: t}), title, open
		}
	}
	return lookFor(Service{Name: title, Icon: "-"}), title, open
}

// sample is one CPU reading of a container, kept to compare the next one with.
type sample struct {
	total, system uint64
	percent       float64
}

var samples = struct {
	sync.Mutex
	last map[string]sample // by container ID
}{last: map[string]sample{}}

// cpuSince turns Docker's running totals into percent of one core since the last
// reading, or -1 when there is no recent one. Two readings under a second apart (two open tabs)
// are too close to compare, so the second repeats the first's answer.
func cpuSince(id string, total, system uint64, cores int) float64 {
	samples.Lock()
	defer samples.Unlock()
	was, ok := samples.last[id]
	n := uint64(max(1, cores))
	switch {
	case !ok || total < was.total || system < was.system, // new, or restarted
		system-was.system > n*uint64(time.Minute): // nobody looked for a while, so it would be an old average
		samples.last[id] = sample{total, system, -1}
		return -1
	case system-was.system < n*uint64(time.Second): // system time adds up over the cores
		return was.percent
	}
	percent := float64(total-was.total) / float64(system-was.system) * float64(n) * 100
	samples.last[id] = sample{total, system, percent}
	return percent
}

// keepSamples forgets containers that are gone or stopped.
func keepSamples(boxes []Box) {
	running := map[string]bool{}
	for _, b := range boxes {
		running[b.ID] = b.State == "running"
	}
	samples.Lock()
	defer samples.Unlock()
	for id := range samples.last {
		if !running[id] {
			delete(samples.last, id)
		}
	}
}

// listBoxes asks Docker for every container and, for running ones, a CPU and
// memory sample. Samples come in parallel, eight at a time.
func listBoxes(ctx context.Context, cfg Config) ([]Box, error) {
	api := API{URL: cfg.Docker.Read}
	var found []struct {
		ID      string `json:"Id"`
		Names   []string
		Image   string
		State   string
		Status  string
		Labels  map[string]string
		Created int64
		Ports   []struct {
			IP         string
			PublicPort int
			Type       string
		}
	}
	if err := api.get(ctx, "/containers/json?all=1", "", "", &found); err != nil {
		return nil, err
	}
	boxes := make([]Box, 0, len(found))
	for _, f := range found {
		if len(f.Names) == 0 {
			continue
		}
		name := strings.TrimPrefix(f.Names[0], "/")
		if base, ok := strings.CutSuffix(name, "-glance-old"); ok && jobBusy(base) {
			continue // the old copy, for the few seconds of a swap
		}
		l, title, open := dockerLook(cfg, name, f.Image)
		b := Box{ID: f.ID, Name: name, Title: title, Image: f.Image, Project: f.Labels["com.docker.compose.project"],
			State: f.State, Status: f.Status, Icon: l.Icon, Initial: l.Initial, Brand: string(l.Brand), Open: open, Job: jobFor(name)}
		if ownProxy(name, f.Image) {
			b.Locked = "Glance uses this to reach Docker"
		}
		b.Ports = dockerContainer{Ports: f.Ports}.published()
		checked.Lock()
		b.Update = checked.result[f.Image]
		checked.Unlock()
		boxes = append(boxes, b)
	}

	var wg sync.WaitGroup
	limit := make(chan struct{}, 8)
	for i := range boxes {
		if boxes[i].State != "running" {
			continue
		}
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			var s struct {
				CPU struct {
					Usage struct {
						Total uint64 `json:"total_usage"`
					} `json:"cpu_usage"`
					System uint64 `json:"system_cpu_usage"`
					Online int    `json:"online_cpus"`
				} `json:"cpu_stats"`
				Memory struct {
					Usage uint64            `json:"usage"`
					Stats map[string]uint64 `json:"stats"`
				} `json:"memory_stats"`
			}
			boxes[i].CPU = -1
			// one-shot: otherwise Docker holds each answer for a second or two to
			// take a second sample. Glance keeps the last one itself.
			if api.get(ctx, "/containers/"+boxes[i].ID+"/stats?stream=false&one-shot=true", "", "", &s) != nil {
				return
			}
			boxes[i].CPU = cpuSince(boxes[i].ID, s.CPU.Usage.Total, s.CPU.System, s.CPU.Online)
			used := s.Memory.Usage
			if cache := s.Memory.Stats["inactive_file"]; cache < used {
				used -= cache
			}
			boxes[i].Memory = used
		})
	}
	wg.Wait()
	keepSamples(boxes)
	sort.SliceStable(boxes, func(i, j int) bool {
		a, b := boxes[i], boxes[j]
		if (a.Project == "") != (b.Project == "") {
			return a.Project != ""
		}
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		return a.Title < b.Title
	})
	return boxes, nil
}

// ---------- Updates ----------

// imageState says whether a newer image exists for a container: "ready" if the
// registry or the local store has one, "current", "local" for images built here
// or pinned by digest. The registry is asked through Docker itself.
func imageState(ctx context.Context, read, containerID string) (string, string, error) {
	api := API{URL: read}
	var c struct {
		Image  string
		Config struct{ Image string }
	}
	if err := api.get(ctx, "/containers/"+containerID+"/json", "", "", &c); err != nil {
		return "", "", err
	}
	ref := c.Config.Image
	if !imageRef.MatchString(ref) {
		return ref, "local", nil
	}
	var img struct {
		ID          string `json:"Id"`
		RepoDigests []string
	}
	if err := api.get(ctx, "/images/"+ref+"/json", "", "", &img); err != nil {
		return ref, "", err
	}
	if img.ID != c.Image {
		return ref, "ready", nil // a newer image was pulled but the container still runs the old one
	}
	if len(img.RepoDigests) == 0 {
		return ref, "local", nil
	}
	var remote struct{ Descriptor struct{ Digest string } }
	if err := api.get(ctx, "/distribution/"+ref+"/json", "", "", &remote); err != nil {
		return ref, "", err
	}
	for _, d := range img.RepoDigests {
		if strings.HasSuffix(d, "@"+remote.Descriptor.Digest) {
			return ref, "current", nil
		}
	}
	return ref, "ready", nil
}

// checkUpdates asks about every image once. Docker Hub limits anonymous lookups,
// so this runs when asked, or at most once a day.
func checkUpdates(cfg Config) {
	checked.Lock()
	if checked.busy {
		checked.Unlock()
		return
	}
	checked.busy = true
	checked.Unlock()
	began := time.Now()
	defer func() {
		checked.Lock()
		checked.busy = false
		checked.at = time.Now()
		checked.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var found []struct {
		ID    string `json:"Id"`
		Image string
	}
	if err := (API{URL: cfg.Docker.Read}).get(ctx, "/containers/json?all=1", "", "", &found); err != nil {
		log.Printf("update check: %v", err)
		return
	}
	result := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	seen := map[string]bool{}
	for _, f := range found {
		if seen[f.Image] {
			continue
		}
		seen[f.Image] = true
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			_, state, err := imageState(ctx, cfg.Docker.Read, f.ID)
			if err != nil {
				log.Printf("update check %s: %v", f.Image, err)
				state = "failed"
			}
			mu.Lock()
			result[f.Image] = state
			mu.Unlock()
		})
	}
	wg.Wait()
	checked.Lock()
	for image, at := range checked.updated {
		if at.After(began) { // updated while this was looking, so what it saw is old
			result[image] = "current"
		}
	}
	checked.result = result
	checked.Unlock()
}

// docker sends one request to a Docker proxy and decodes any JSON reply.
func docker(ctx context.Context, base, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := dockerClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 && res.StatusCode != http.StatusNotModified {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		var e struct{ Message string }
		if json.Unmarshal(msg, &e) == nil && e.Message != "" {
			return fmt.Errorf("%s %s: %s", method, path, e.Message)
		}
		return fmt.Errorf("%s %s: %s", method, path, res.Status)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 8<<20))
	return nil
}

// pull downloads an image, reporting how far along it is.
func pull(ctx context.Context, base, ref string, progress func(float64)) error {
	repo, tag := ref, "latest"
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		repo, tag = ref[:i], ref[i+1:]
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/images/create?fromImage="+url.QueryEscape(repo)+"&tag="+url.QueryEscape(tag), nil)
	if err != nil {
		return err
	}
	res, err := (&http.Client{Timeout: 30 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("pull: %s", res.Status)
	}
	type layer struct{ done, total float64 }
	layers := map[string]*layer{}
	lines := bufio.NewScanner(res.Body)
	lines.Buffer(make([]byte, 64<<10), 1<<20)
	for lines.Scan() {
		var m struct {
			ID, Status, Error string
			Progress          struct{ Current, Total float64 } `json:"progressDetail"`
		}
		if json.Unmarshal(lines.Bytes(), &m) != nil {
			continue
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
		l := layers[m.ID]
		if l == nil && m.ID != "" {
			l = &layer{}
			layers[m.ID] = l
		}
		switch {
		case l == nil:
		case m.Status == "Downloading" && m.Progress.Total > 0:
			l.done, l.total = m.Progress.Current, m.Progress.Total
		case strings.HasPrefix(m.Status, "Download complete"), strings.HasPrefix(m.Status, "Pull complete"), strings.HasPrefix(m.Status, "Already exists"):
			if l.total == 0 {
				l.total = 1
			}
			l.done = l.total
		}
		var done, total float64
		for _, l := range layers {
			done, total = done+l.done, total+l.total
		}
		if total > 0 {
			progress(done / total * 100)
		}
	}
	return lines.Err()
}

// recreate turns an inspected container into the body of a create request for
// the new image. Settings that came from the old image are dropped, so the new
// image's own take over; anonymous volumes are kept by name.
func recreate(inspect, oldImage map[string]any, ref string) (map[string]any, error) {
	cfg, _ := inspect["Config"].(map[string]any)
	host, _ := inspect["HostConfig"].(map[string]any)
	if cfg == nil || host == nil {
		return nil, errors.New("inspect has no Config")
	}
	body := map[string]any{}
	for k, v := range cfg {
		body[k] = v
	}
	body["Image"] = ref
	id, _ := inspect["Id"].(string)
	if h, _ := body["Hostname"].(string); len(id) >= 12 && h == id[:12] {
		delete(body, "Hostname")
	}
	imageCfg, _ := oldImage["Config"].(map[string]any)
	for _, key := range []string{"Cmd", "Entrypoint", "WorkingDir", "User", "ExposedPorts", "Volumes", "Healthcheck", "StopSignal"} {
		if imageCfg != nil && reflect.DeepEqual(body[key], imageCfg[key]) {
			delete(body, key)
		}
	}
	if imageCfg != nil {
		inherited := map[string]bool{}
		if env, ok := imageCfg["Env"].([]any); ok {
			for _, e := range env {
				inherited[fmt.Sprint(e)] = true
			}
		}
		if env, ok := body["Env"].([]any); ok {
			kept := []any{}
			for _, e := range env {
				if !inherited[fmt.Sprint(e)] {
					kept = append(kept, e)
				}
			}
			body["Env"] = kept
		}
		if labels, ok := body["Labels"].(map[string]any); ok {
			base, _ := imageCfg["Labels"].(map[string]any)
			kept := map[string]any{}
			for k, v := range labels {
				if bv, ok := base[k]; !ok || bv != v {
					kept[k] = v
				}
			}
			body["Labels"] = kept
		}
	}

	newHost := map[string]any{}
	for k, v := range host {
		newHost[k] = v
	}
	binds, _ := newHost["Binds"].([]any)
	mounts, _ := inspect["Mounts"].([]any)
	have := map[string]bool{}
	for _, b := range binds {
		parts := strings.Split(fmt.Sprint(b), ":")
		if len(parts) > 1 {
			have[parts[1]] = true
		}
	}
	if explicit, ok := newHost["Mounts"].([]any); ok {
		for _, m := range explicit {
			if mm, ok := m.(map[string]any); ok {
				have[fmt.Sprint(mm["Target"])] = true
			}
		}
	}
	for _, m := range mounts {
		mm, _ := m.(map[string]any)
		if mm["Type"] != "volume" || have[fmt.Sprint(mm["Destination"])] {
			continue
		}
		binds = append(binds, fmt.Sprintf("%v:%v", mm["Name"], mm["Destination"]))
	}
	if len(binds) > 0 {
		newHost["Binds"] = binds
	}
	body["HostConfig"] = newHost
	return body, nil
}

// endpoints lists a container's networks as create and connect want them.
func endpoints(inspect map[string]any) (first string, all map[string]any) {
	all = map[string]any{}
	ns, _ := inspect["NetworkSettings"].(map[string]any)
	nets, _ := ns["Networks"].(map[string]any)
	id, _ := inspect["Id"].(string)
	host, _ := inspect["HostConfig"].(map[string]any)
	mode, _ := host["NetworkMode"].(string)
	if mode == "host" || mode == "none" || strings.HasPrefix(mode, "container:") {
		return "", all
	}
	for name, v := range nets {
		e, _ := v.(map[string]any)
		ep := map[string]any{}
		if a, ok := e["Aliases"].([]any); ok {
			var keep []any
			for _, x := range a {
				if s := fmt.Sprint(x); len(id) < 12 || s != id[:12] {
					keep = append(keep, x)
				}
			}
			ep["Aliases"] = keep
		}
		for _, k := range []string{"IPAMConfig", "Links", "DriverOpts", "MacAddress"} {
			if e[k] != nil && e[k] != "" {
				ep[k] = e[k]
			}
		}
		all[name] = ep
	}
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	sort.Strings(names)
	if _, ok := all[mode]; ok {
		first = mode
	} else if len(names) > 0 {
		first = names[0]
	}
	return first, all
}

// update pulls a container's image and, if it changed, replaces the container
// with one made the same way from the new image. If the new one fails to start,
// or dies within a few seconds, the old one is put back.
func update(ctx context.Context, cfg Config, name string, report func(string, float64)) (changed bool, err error) {
	read, write := cfg.Docker.Read, cfg.Docker.Update
	var inspect map[string]any
	if err := docker(ctx, read, "GET", "/containers/"+url.PathEscape(name)+"/json", nil, &inspect); err != nil {
		return false, err
	}
	id, _ := inspect["Id"].(string)
	oldImageID, _ := inspect["Image"].(string)
	ref, _ := inspect["Config"].(map[string]any)["Image"].(string)
	if !imageRef.MatchString(ref) {
		return false, fmt.Errorf("%s was built here or is pinned to one version, so there is nothing to download", name)
	}
	if ownProxy(name, ref) {
		return false, errors.New("Glance uses this container to reach Docker; update it from a terminal")
	}
	// A container that others share a network with cannot be swapped under them.
	var all []struct {
		Names      []string
		HostConfig struct{ NetworkMode string }
	}
	if err := docker(ctx, read, "GET", "/containers/json?all=1", nil, &all); err != nil {
		return false, err
	}
	for _, c := range all {
		if m := c.HostConfig.NetworkMode; m == "container:"+id || m == "container:"+name {
			return false, fmt.Errorf("%s uses the network of %s; update both from a terminal", strings.TrimPrefix(c.Names[0], "/"), name)
		}
	}

	report("Downloading", 0)
	if err := pull(ctx, write, ref, func(p float64) { report("Downloading", p) }); err != nil {
		return false, err
	}
	var fresh struct {
		ID string `json:"Id"`
	}
	if err := docker(ctx, read, "GET", "/images/"+ref+"/json", nil, &fresh); err != nil {
		return false, err
	}
	if fresh.ID == oldImageID {
		return false, nil
	}
	var oldImage map[string]any
	if err := docker(ctx, read, "GET", "/images/"+oldImageID+"/json", nil, &oldImage); err != nil {
		oldImage = map[string]any{} // pruned already: keep every setting as it is
	}
	body, err := recreate(inspect, oldImage, ref)
	if err != nil {
		return false, err
	}
	first, nets := endpoints(inspect)
	if first != "" {
		body["NetworkingConfig"] = map[string]any{"EndpointsConfig": map[string]any{first: nets[first]}}
	}

	report("Restarting", 100)
	running, _ := inspect["State"].(map[string]any)["Running"].(bool)
	old := name + "-glance-old"
	esc := url.PathEscape
	if err := docker(ctx, write, "POST", "/containers/"+id+"/stop", nil, nil); err != nil {
		return false, err
	}
	if err := docker(ctx, write, "POST", "/containers/"+id+"/rename?name="+url.QueryEscape(old), nil, nil); err != nil {
		docker(ctx, write, "POST", "/containers/"+id+"/start", nil, nil)
		return false, err
	}
	var made struct {
		ID string `json:"Id"`
	}
	putBack := func(cause error) (bool, error) {
		if made.ID != "" {
			docker(context.Background(), write, "DELETE", "/containers/"+made.ID+"?force=1", nil, nil)
		}
		docker(context.Background(), write, "POST", "/containers/"+id+"/rename?name="+url.QueryEscape(name), nil, nil)
		if running {
			docker(context.Background(), write, "POST", "/containers/"+id+"/start", nil, nil)
		}
		return false, fmt.Errorf("%w; the old container is back", cause)
	}
	if err := docker(ctx, write, "POST", "/containers/create?name="+url.QueryEscape(name), body, &made); err != nil {
		return putBack(err)
	}
	for n, ep := range nets {
		if n == first {
			continue
		}
		if err := docker(ctx, write, "POST", "/networks/"+esc(n)+"/connect", map[string]any{"Container": made.ID, "EndpointConfig": ep}, nil); err != nil {
			return putBack(err)
		}
	}
	if running {
		if err := docker(ctx, write, "POST", "/containers/"+made.ID+"/start", nil, nil); err != nil {
			return putBack(err)
		}
		select {
		case <-time.After(settle):
		case <-ctx.Done():
		}
		var now struct{ State struct{ Running bool } }
		if err := docker(ctx, read, "GET", "/containers/"+made.ID+"/json", nil, &now); err != nil || !now.State.Running {
			return putBack(errors.New("the new container stopped right after starting"))
		}
	}
	if err := docker(ctx, write, "DELETE", "/containers/"+id, nil, nil); err != nil {
		log.Printf("update %s: could not remove the old container: %v", name, err)
	}
	return true, nil
}

// settle is how long a new container must stay up to count as working.
var settle = 5 * time.Second

// ---------- Handlers ----------

func controlList(w http.ResponseWriter, r *http.Request, cfg Config) {
	boxes, err := listBoxes(r.Context(), cfg)
	if err != nil {
		log.Printf("control: %v", err)
		http.Error(w, "Docker did not answer.", http.StatusBadGateway)
		return
	}
	checked.Lock()
	at, running := checked.at, checked.busy
	checked.Unlock()
	if at.IsZero() || time.Since(at) > 24*time.Hour {
		if !running {
			go checkUpdates(cfg)
		}
		running = true
	}
	when := int64(0)
	if !at.IsZero() {
		when = at.Unix()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"containers": boxes,
		"checked":    when,
		"checking":   running,
		"control":    cfg.Docker.enabled(),
		"recent":     recent(),
		"update":     cfg.Docker.enabled() && cfg.Docker.Update != "",
	})
}

// controlSummary is the little the home tile needs: no stats, so it is quick.
func controlSummary(w http.ResponseWriter, r *http.Request, cfg Config) {
	var found []struct {
		Names        []string
		State, Image string
	}
	if err := (API{URL: cfg.Docker.Read}).get(r.Context(), "/containers/json?all=1", "", "", &found); err != nil {
		http.Error(w, "Docker did not answer.", http.StatusBadGateway)
		return
	}
	running, ready := 0, 0
	checked.Lock()
	total := 0
	for _, f := range found {
		if len(f.Names) > 0 && strings.HasSuffix(f.Names[0], "-glance-old") {
			continue
		}
		total++
		if f.State == "running" {
			running++
		}
		if checked.result[f.Image] == "ready" {
			ready++
		}
	}
	checked.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]int{"running": running, "total": total, "updates": ready})
}

func controlCheck(w http.ResponseWriter, r *http.Request, cfg Config) {
	go checkUpdates(cfg)
	w.WriteHeader(http.StatusAccepted)
}

func controlUpdate(w http.ResponseWriter, r *http.Request, cfg Config) {
	name := r.PathValue("name")
	if cfg.Docker.Update == "" {
		http.Error(w, "Updating is off. Set docker.update in the config to turn it on.", http.StatusForbidden)
		return
	}
	if !containerName.MatchString(name) || jobBusy(name) {
		http.Error(w, "Already updating.", http.StatusConflict)
		return
	}
	setJob(name, Job{Phase: "Starting"})
	log.Printf("update %s by %s", name, by(r))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
		defer cancel()
		changed, err := update(ctx, cfg, name, func(phase string, p float64) { setJob(name, Job{Phase: phase, Percent: p}) })
		if err != nil || changed {
			logAction(name, "update", err)
		}
		if err == nil {
			markCurrent(ctx, cfg, name)
		}
		switch {
		case err != nil:
			log.Printf("update %s: %v", name, err)
			setJob(name, Job{Phase: "Failed", Error: err.Error(), Done: true})
		case changed:
			setJob(name, Job{Phase: "Updated", Percent: 100, Done: true})
		default:
			setJob(name, Job{Phase: "Already up to date", Percent: 100, Done: true})
		}
	}()
	w.WriteHeader(http.StatusAccepted)
}

// markCurrent notes that a container's image was just updated. Asking the
// registries about every image again would say no more, and they limit how often
// they may be asked.
func markCurrent(ctx context.Context, cfg Config, name string) {
	var c struct{ Config struct{ Image string } }
	if err := (API{URL: cfg.Docker.Read}).get(ctx, "/containers/"+name+"/json", "", "", &c); err != nil || c.Config.Image == "" {
		return
	}
	checked.Lock()
	defer checked.Unlock()
	checked.updated[c.Config.Image] = time.Now()
	if checked.result != nil {
		checked.result[c.Config.Image] = "current"
	}
}

// exists asks Docker whether a container by this name is there, and refuses
// Glance's own proxies.
func exists(ctx context.Context, cfg Config, name string) bool {
	if !containerName.MatchString(name) {
		return false
	}
	var c struct {
		Config struct{ Image string }
	}
	if err := (API{URL: cfg.Docker.Read}).get(ctx, "/containers/"+url.PathEscape(name)+"/json", "", "", &c); err != nil {
		return false
	}
	return !ownProxy(name, c.Config.Image)
}

func controlPage(g *gate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(g.config)
		look := false
		if err == nil {
			look = g.keys.judge(r, cfg, g.homeList(), canLook).ok()
		}
		w.Header().Set("X-Frame-Options", "DENY")
		render(w, "control.html", map[string]any{
			"Title":   cfg.Title,
			"Version": version,
			"Newer":   newerRelease(cfg.UpdateCheck),
			"Docker":  cfg.Docker.Read != "",
			"Look":    look,
			"Control": cfg.Docker.enabled(),
			"Update":  cfg.Docker.enabled() && cfg.Docker.Update != "",
		}, err)
	}
}
