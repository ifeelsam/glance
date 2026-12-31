package main

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type Mismatch struct {
	Service    string   `json:"service"`
	Configured string   `json:"configured"`
	Suggested  []string `json:"suggested"`
}

type Found struct {
	Container string `json:"container"`
	Port      int    `json:"port"`
	Snippet   string `json:"snippet"`
	// Ignored is set when someone chose "don't show this again". The page keeps it
	// out of sight, and can still list it so the choice can be undone.
	Ignored bool `json:"ignored,omitempty"`
}

type Setup struct {
	Mismatches []Mismatch `json:"mismatches"`
	Found      []Found    `json:"found"`
}

type dockerContainer struct {
	Names []string
	Ports []struct {
		IP         string
		PublicPort int
		Type       string
	}
}

// published lists the TCP ports reachable from other machines.
func (c dockerContainer) published() []int {
	var out []int
	for _, p := range c.Ports {
		if p.Type == "tcp" && p.PublicPort > 0 && p.IP != "127.0.0.1" && p.IP != "::1" {
			out = append(out, p.PublicPort)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// compare finds local URLs whose port their container does not publish, and
// containers with open ports that the config does not mention. Containers on the
// host network publish nothing, so they are never reported.
func compare(services []Service, containers []dockerContainer) Setup {
	out := Setup{Mismatches: []Mismatch{}, Found: []Found{}}
	byName := map[string]dockerContainer{}
	for _, c := range containers {
		if len(c.Names) > 0 {
			byName[strings.TrimPrefix(c.Names[0], "/")] = c
		}
	}
	known, usedPorts := map[string]bool{}, map[int]bool{}
	for _, s := range services {
		known[s.Container] = true
		u, err := url.Parse(s.Local)
		if err != nil || u.Host == "" {
			continue
		}
		port, _ := strconv.Atoi(u.Port())
		if port == 0 {
			port = map[string]int{"http": 80, "https": 443}[u.Scheme]
		}
		usedPorts[port] = true
		ports := byName[s.Container].published()
		if len(ports) == 0 || slices.Contains(ports, port) {
			continue
		}
		m := Mismatch{Service: s.Name, Configured: s.Local}
		for _, p := range ports {
			fixed := *u
			fixed.Host = u.Hostname() + ":" + strconv.Itoa(p)
			if strings.Contains(u.Hostname(), ":") {
				fixed.Host = "[" + u.Hostname() + "]:" + strconv.Itoa(p)
			}
			m.Suggested = append(m.Suggested, fixed.String())
		}
		out.Mismatches = append(out.Mismatches, m)
	}
	for name, c := range byName {
		ports := c.published()
		if known[name] || len(ports) == 0 || strings.Contains(name, "homelab-docker") || slices.ContainsFunc(ports, func(p int) bool { return usedPorts[p] }) {
			continue
		}
		out.Found = append(out.Found, Found{Container: name, Port: ports[0]})
	}
	slices.SortFunc(out.Found, func(a, b Found) int { return strings.Compare(a.Container, b.Container) })
	return out
}

// setupCheck reports config problems using the read-only Docker proxy.
func setupCheck(cfg Config, m *Monitor) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		var list []dockerContainer
		if err := (API{URL: cfg.Docker.Read}).get(ctx, "/containers/json", "", "", &list); err != nil {
			return nil, err
		}
		out := compare(cfg.Services, list)
		for i, f := range out.Found {
			out.Found[i].Ignored = m.ignoring(f.Container)
			b, err := json.Marshal(suggestion(cfg, f))
			if err != nil {
				return nil, err
			}
			out.Found[i].Snippet = string(b)
		}
		return out, nil
	}
}

// suggestion is the service that would put a found container on the page: on the
// same host as the others, at the port it has open.
func suggestion(cfg Config, f Found) Service {
	host := "SERVER-IP"
	for _, s := range cfg.Services {
		if u, err := url.Parse(s.Local); err == nil && u.Hostname() != "" {
			host = u.Hostname()
			break
		}
	}
	return Service{Name: f.Container, Group: "Other", Local: "http://" + host + ":" + strconv.Itoa(f.Port), Container: f.Container}
}
