// Барыч ищет на аукционе Сталзоны лоты, которые можно выгодно перепродать.
//
// С чего начать читать код:
//
//	calc.go     считает прибыль и подбирает набор лотов под баланс
//	scan.go     обходит аукцион и решает, что проверять следующим
//	prices.go   копит цены по дням за много месяцев
//	patch.go    читает патчноуты и смотрит, что после них бывает с ценой
//	api.go      запрашивает настоящий аукцион, demo.go выдумывает цены
//	actions.go  кнопки: «Купил», «Продал», настройки
//	server.go   отдаёт данные вкладке
//	update.go   ставит новые версии
//	overlay.go  окошко поверх игры
//	ui/         сама страница: разметка, стили и поведение
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	logMu   sync.Mutex
	logFile string
)

func logf(f string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	line := time.Now().Format("2006-01-02 15:04:05 ") + fmt.Sprintf(f, args...) + "\n"
	fmt.Fprint(os.Stderr, line)
	if logFile == "" {
		return
	}
	if st, err := os.Stat(logFile); err == nil && st.Size() > 1<<20 {
		os.Remove(logFile)
	}
	if h, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		io.WriteString(h, line)
		h.Close()
	}
}

// appVersion при выпуске подставляется из номера версии на GitHub.
var appVersion = "1.23"

type instance struct {
	Host  string `json:"host"`
	Token string `json:"token"`
}

// running спрашивает, не открыта ли программа. Возвращает версию и адрес.
func running(file string) (version string, i instance) {
	b, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(b, &i) != nil || i.Host == "" {
		return "", i
	}
	req, _ := http.NewRequest("GET", "http://"+i.Host+"/api/state", nil)
	req.AddCookie(&http.Cookie{Name: "baryga", Value: i.Token})
	res, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return "", i
	}
	defer res.Body.Close()
	var s struct{ App string }
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&s) != nil {
		return "", i
	}
	if s.App == "" {
		s.App = "1.0"
	}
	return s.App, i
}

// ask просит открытую программу: quit закрыться и уступить место, show показать страницу.
func (i instance) ask(what string) bool {
	req, _ := http.NewRequest("POST", "http://"+i.Host+"/api/"+what, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "baryga", Value: i.Token})
	res, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == 200
}

// listen занимает постоянный адрес, чтобы вкладку можно было закрепить.
// Снаружи сюда не попасть: слушаем только сам компьютер.
func listen(wait time.Duration) (net.Listener, error) {
	until := time.Now().Add(wait)
	for {
		ln, err := net.Listen("tcp", "127.0.0.1:47820")
		if err == nil {
			return ln, nil
		}
		if time.Now().After(until) {
			return net.Listen("tcp", "127.0.0.1:0")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (a *App) stop(next string) {
	select {
	case a.quit <- next:
	default:
	}
}

func main() {
	home, err := os.UserConfigDir()
	if err != nil {
		home = "."
	}
	dir := flag.String("data", filepath.Join(home, "Baryga"), "папка с настройками")
	apiURL := flag.String("api", apiBase, "адрес аукциона")
	noWindow := flag.Bool("no-window", false, "не открывать вкладку, только напечатать адрес")
	window := flag.Bool("window", false, "открыть отдельным окном через Edge или Chrome")
	updated := flag.Bool("updated", false, "запуск сразу после обновления, вкладка уже открыта")
	version := flag.Bool("version", false, "напечатать версию и выйти")
	flag.StringVar(&githubAPI, "github", githubAPI, "адрес GitHub, для проверок")
	news := flag.String("news", "", "адрес новостей вместо Steam, для проверок")
	flag.Parse()
	if *news != "" {
		steamWeb, steamAPI = *news, *news
	}
	if githubAPI != "https://api.github.com" {
		githubWeb = githubAPI
	}
	if *version {
		fmt.Println(appVersion)
		return
	}
	debug.SetGCPercent(50) // меньше памяти ценой капли процессора

	os.MkdirAll(*dir, 0o700)
	logFile = filepath.Join(*dir, "log.txt")
	if err := loadItems(); err != nil {
		fatalBox("Не читается список предметов: " + err.Error())
		os.Exit(1)
	}
	itemsJSON = nil
	instFile := filepath.Join(*dir, "instance.json")
	wait := time.Duration(0)
	if v, i := running(instFile); v == appVersion {
		if !*noWindow && !i.ask("show") {
			openTab("http://" + i.Host + "/?k=" + i.Token)
		}
		return
	} else if v != "" {
		i.ask("quit")
		wait = 5 * time.Second
	}
	if *updated {
		wait = 10 * time.Second
	}
	go cleanOld()

	ln, err := listen(wait)
	if err != nil {
		fatalBox("Не получилось запуститься: " + err.Error())
		os.Exit(1)
	}
	host := ln.Addr().String()
	app := newApp(*dir, *apiURL)
	if len(app.cfg.Token) < 32 {
		buf := make([]byte, 24)
		rand.Read(buf)
		app.cfg.Token = hex.EncodeToString(buf)
		app.save()
	}
	token := app.cfg.Token
	app.restart()
	srv := &http.Server{Handler: &server{app: app, token: token, host: host}, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	b, _ := json.Marshal(instance{host, token})
	os.WriteFile(instFile, b, 0o600)
	url := "http://" + host + "/?k=" + token
	logf("запуск %s на %s", appVersion, host)
	go app.watchUpdates()
	go app.watchPatches()
	go app.keepCache()
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		<-sig
		app.stop("")
	}()

	page := func() {
		app.mu.Lock()
		win := app.cfg.AppWindow || app.inWindow
		app.mu.Unlock()
		if win {
			openWindow(url+windowMark, *dir)
		} else {
			openTab(url)
		}
	}
	over := startOverlay(app, page)
	app.mu.Lock()
	app.over, app.page, app.inWindow = over, page, *window
	inWindow := app.cfg.AppWindow
	if *updated {
		app.show(alert{Head: "Обновился до " + appVersion, Short: "Всё готово, продолжаю искать"})
	}
	app.mu.Unlock()

	var closed <-chan struct{}
	switch {
	case *noWindow:
		fmt.Println(url)
	case *window:
		closed = openWindow(url+windowMark, *dir)
	case inWindow:
		if !*updated { // после обновления окно уже открыто
			closed = openWindow(url+windowMark, *dir)
		}
	default:
		// Папка нужна только отдельному окну.
		os.RemoveAll(filepath.Join(*dir, "window"))
		if !*updated && !openTab(url) {
			fatalBox("Не открылся браузер. Открой его сам и зайди по адресу " + url)
		}
	}
	next := app.waitClose(closed, *window, *noWindow)
	app.saveAll()
	if over != nil {
		over.close()
	}
	os.Remove(instFile)
	srv.Close()
	logf("выход")
	if next != "" {
		args := []string{"-updated"}
		flag.Visit(func(f *flag.Flag) {
			if f.Name != "updated" {
				args = append(args, "-"+f.Name+"="+f.Value.String())
			}
		})
		if err := exec.Command(next, args...).Start(); err != nil {
			fatalBox("Обновление стоит, но не запустилось само. Открой Baryga.exe ещё раз.")
		}
	}
}

// waitClose держит программу живой, пока открыта вкладка. Возвращает, что запустить следом.
func (a *App) waitClose(closed <-chan struct{}, window, forever bool) string {
	start, gone := time.Now(), false
	for {
		select {
		case next := <-a.quit:
			time.Sleep(300 * time.Millisecond) // даём вкладке получить ответ
			return next
		case <-closed:
			closed, gone = nil, true
		case <-time.After(time.Second):
		}
		a.mu.Lock()
		open, seen, last, stay := len(a.subs) > 0, a.seenSub, a.lastSub, a.cfg.Background || a.over != nil && a.cfg.Overlay
		a.mu.Unlock()
		if open || forever || (stay && !window) {
			continue
		}
		idle := time.Since(last)
		if seen && gone && idle > 4*time.Second || seen && idle > 90*time.Second || !seen && time.Since(start) > 3*time.Minute {
			return ""
		}
	}
}
