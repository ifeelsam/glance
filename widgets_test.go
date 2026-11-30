package main

import "testing"

func TestParseProc(t *testing.T) {
	total, idle, err := parseCPU("cpu  10 0 10 70 10 0 0 0 5 0\ncpu0 1 2 3\n")
	if err != nil || total != 100 || idle != 80 {
		t.Fatal(total, idle, err)
	}
	total, used, err := parseMem("MemTotal: 1000 kB\nMemFree: 10 kB\nMemAvailable: 400 kB\n")
	if err != nil || total != 1024000 || used != 614400 {
		t.Fatal(total, used, err)
	}
	if got := bytesText(1536); got != "1.5 KiB" {
		t.Fatal(got)
	}
}
