package main

import (
	"os/exec"
	"path/filepath"
)

// openWindow показывает программу в отдельном окне без вкладок и адресной
// строки. Возвращает канал, который закроется вместе с окном.
func openWindow(url, dir string) <-chan struct{} {
	done := make(chan struct{})
	for _, b := range browsers() {
		cmd := exec.Command(b, "--app="+url, "--user-data-dir="+filepath.Join(dir, "window"),
			"--window-size=1320,860", "--no-first-run", "--no-default-browser-check", "--disable-extensions",
			"--disable-sync", "--disable-features=Translate,msEdgeTranslate", "--disable-background-mode", "--disable-background-timer-throttling",
			"--disable-renderer-backgrounding", "--disable-backgrounding-occluded-windows",
			"--autoplay-policy=no-user-gesture-required")
		if err := cmd.Start(); err != nil {
			logf("не открылся %s: %v", b, err)
			continue
		}
		go func() { cmd.Wait(); close(done) }()
		return done
	}
	openTab(url)
	return done
}

// openTab открывает программу во вкладке браузера, который выбран основным.
func openTab(url string) bool {
	if err := openDefault(url); err != nil {
		logf("не открылся браузер: %v", err)
		return false
	}
	return true
}
