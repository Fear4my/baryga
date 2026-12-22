//go:build !windows

package main

import (
	"os/exec"
	"runtime"
)

func fatalBox(msg string) { logf("%s", msg) }

func browsers() []string {
	var out []string
	for _, n := range []string{"microsoft-edge", "google-chrome", "chromium", "chromium-browser", "brave-browser"} {
		if p, err := exec.LookPath(n); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func openDefault(url string) error {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", url).Start()
	}
	return exec.Command("xdg-open", url).Start()
}
