package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseProc(t *testing.T) {
	cpus, err := parseCPU("cpu  10 0 10 70 10 0 0 0 5 0\ncpu0 1 0 1 7 1 0 0 0 0 0\nintr 5\n")
	if err != nil || len(cpus) != 2 || cpus[0] != (ticks{100, 80}) {
		t.Fatal(cpus, err)
	}
	if got := busy(ticks{0, 0}, ticks{100, 80}); got < 19.9 || got > 20.1 {
		t.Fatal(got)
	}
	mem, err := parseMem("MemTotal: 1000 kB\nMemFree: 10 kB\nMemAvailable: 400 kB\n")
	if err != nil || mem["MemTotal"] != 1024000 || mem["MemAvailable"] != 409600 {
		t.Fatal(mem, err)
	}
	rx, tx := parseNet("Inter-|\n face |\n lo: 9 0 0 0 0 0 0 0 9\n eth0: 100 1 0 0 0 0 0 0 200 1\nveth1: 7 0 0 0 0 0 0 0 7\n")
	if rx != 100 || tx != 200 {
		t.Fatal(rx, tx)
	}
	if got := bytesText(1536); got != "1.5 KiB" {
		t.Fatal(got)
	}
}

func TestContainerMemory(t *testing.T) {
	a := fakeApp(t, "Accept-Encoding", "gzip", map[string]string{
		"/containers/json":    `[{"Id":"a","Names":["/small"]},{"Id":"b","Names":["/big"]}]`,
		"/containers/a/stats": `{"memory_stats":{"usage":100,"stats":{"inactive_file":40}}}`,
		"/containers/b/stats": `{"memory_stats":{"usage":900}}`,
	})
	got, err := containerMemory(a.URL)(context.Background())
	list := got.([]ContainerMem)
	if err != nil || len(list) != 2 || list[0] != (ContainerMem{"big", 900}) || list[1].Bytes != 60 {
		t.Fatal(got, err)
	}
}

func TestListeningAndCover(t *testing.T) {
	a := fakeApp(t, "Authorization", "Bearer k", map[string]string{
		"/api/me/listening-stats": `{"totalTime":7260,"today":120,"days":{"2026-01-01":120}}`,
		"/api/me":                 `{"token":"secret","mediaProgress":[{"libraryItemId":"x","progress":0.5,"currentTime":50,"lastUpdate":9}]}`,
		"/api/libraries":          `{"libraries":[{"id":"b","mediaType":"book"},{"id":"p","mediaType":"podcast"}]}`,
		"/api/libraries/b/stats":  `{"totalItems":2,"totalAuthors":1,"totalDuration":200,"totalSize":5}`,
		"/api/libraries/b/items":  `{"results":[{"id":"x","media":{"duration":100,"metadata":{"title":"T","authorName":"A"}}},{"id":"y","media":{"metadata":{"title":"U"}}}]}`,
	})
	got, err := listening(a)(context.Background())
	if err != nil {
		t.Fatal(err) // year stats are missing here, which must be tolerated
	}
	l := got.(Listening)
	if l.Count != 2 || len(l.Books) != 2 || l.Books[0].Progress != 0.5 || l.Books[1].Played != 0 || l.Year != nil {
		t.Fatalf("%+v", l)
	}
	for id, ok := range map[string]bool{"abc-123": true, "../me": false, "a?b": false, "": false} {
		if itemID.MatchString(id) != ok {
			t.Errorf("itemID %q", id)
		}
	}
}

func TestStatus(t *testing.T) {
	serve := func(code int) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		t.Cleanup(s.Close)
		return s.URL
	}
	got := checkAll(context.Background(), []Service{
		{Name: "ok", Local: serve(200)}, {Name: "login", Public: serve(401)},
		{Name: "broken", Local: serve(502)}, {Name: "gone", Local: "http://127.0.0.1:1"}, {Name: "nowhere"},
	})
	want := map[string]bool{"ok": true, "login": true, "broken": false, "gone": false}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for _, s := range got {
		if s.Up != want[s.Name] || s.Public != "" {
			t.Errorf("%s up=%v public=%q", s.Name, s.Up, s.Public)
		}
	}
	// A dead tunnel answers for an app that is fine.
	got = checkAll(context.Background(), []Service{
		{Name: "both", Local: serve(200), Public: serve(302)}, {Name: "tunnel", Local: serve(200), Public: serve(530)},
	})
	if !got[0].Up || got[0].Public != "up" || !got[1].Up || got[1].Public != "down" {
		t.Fatalf("public links: %+v", got)
	}
}

func TestSensors(t *testing.T) {
	root := t.TempDir()
	chip := func(dir, name string, files map[string]string) {
		d := filepath.Join(root, dir)
		os.MkdirAll(d, 0o755)
		files["name"] = name
		for f, body := range files {
			os.WriteFile(filepath.Join(d, f), []byte(body+"\n"), 0o644)
		}
	}
	chip("hwmon0", "coretemp", map[string]string{"temp1_label": "Package id 0", "temp1_input": "55000", "temp1_crit": "100000", "temp2_label": "Core 0", "temp2_input": "71000"})
	chip("hwmon1", "nvme", map[string]string{"temp1_label": "Composite", "temp1_input": "41850", "temp1_crit": "84850", "temp2_label": "Sensor 1", "temp2_input": "60000"})
	chip("hwmon2", "nvme", map[string]string{"temp1_label": "Composite", "temp1_input": "38000"})
	chip("hwmon10", "iwlwifi_1", map[string]string{"temp1_input": "0"}) // nothing wired up
	chip("hwmon11", "fancy_chip", map[string]string{"temp1_input": "47000", "temp1_max": "90000"})
	chip("hwmon12", "", map[string]string{"temp1_input": "40000"}) // nameless chips are skipped
	got := sensors(root)
	want := []Sensor{{"CPU", 55, 100}, {"NVMe", 41.85, 84.85}, {"NVMe 2", 38, 0}, {"Fancy chip", 47, 90}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if len(sensors(filepath.Join(root, "nowhere"))) != 0 {
		t.Error("no chips means no sensors")
	}
}

func TestCPULog(t *testing.T) {
	cpuLog.last, cpuLog.values = ticks{}, nil
	for _, stat := range []string{"cpu 0 0 0 100 0 0 0 0", "cpu 25 0 0 175 0 0 0 0", "cpu 75 0 0 225 0 0 0 0"} {
		if err := noteCPU(stat); err != nil {
			t.Fatal(err)
		}
	}
	if got := recentCPU(); !slices.Equal(got, []float64{25, 50}) {
		t.Errorf("got %v, want [25 50]", got)
	}
	for i := range 2 * logKeep {
		noteCPU(fmt.Sprintf("cpu %d 0 0 %d 0 0 0 0", 100+i, 300+i))
	}
	if n := len(recentCPU()); n != logKeep {
		t.Errorf("kept %d readings, want %d", n, logKeep)
	}
	cpuLog.last, cpuLog.values = ticks{}, nil
}
