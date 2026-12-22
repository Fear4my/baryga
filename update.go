package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Обновления лежат на GitHub, на странице Releases. Программа раз в час
// смотрит, нет ли там версии новее, и по кнопке ставит её сама.

// updateRepo это «имя/проект» на GitHub. При выпуске подставляется само, а руками так:
// go build -ldflags "-X main.updateRepo=имя/baryga"
var updateRepo = "Fear4my/baryga"

var (
	githubAPI = "https://api.github.com"
	githubWeb = "https://github.com"
)

type release struct {
	version, notes, url, sum string
	size                     int64
}

type updater struct {
	mu    sync.Mutex
	found *release
	busy  bool
	done  int64
	err   string
}

type updateView struct {
	Can     bool   `json:"can"`   // известно, откуда обновляться
	Found   string `json:"found"` // номер новой версии
	Notes   string `json:"notes"`
	Busy    bool   `json:"busy"`
	Percent int    `json:"percent"`
	Err     string `json:"err"`
	Page    string `json:"page"`
}

func (u *updater) view() updateView {
	u.mu.Lock()
	defer u.mu.Unlock()
	v := updateView{Can: updateRepo != "", Busy: u.busy, Err: u.err}
	if v.Can {
		v.Page = "https://github.com/" + updateRepo + "/releases/latest"
	}
	if u.found != nil {
		v.Found, v.Notes = u.found.version, u.found.notes
		if u.found.size > 0 {
			v.Percent = int(u.done * 100 / u.found.size)
		}
	}
	return v
}

func assetName() string {
	if runtime.GOOS == "windows" {
		return "Baryga.exe"
	}
	return "baryga-" + runtime.GOOS
}

// newer сравнивает версии по числам: 1.10 новее, чем 1.9.
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) || i < len(y); i++ {
		n, m := 0, 0
		if i < len(x) {
			n, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			m, _ = strconv.Atoi(y[i])
		}
		if n != m {
			return n > m
		}
	}
	return false
}

var (
	versionRe = regexp.MustCompile(`^\d+(\.\d+){1,3}$`)
	sumRe     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// check смотрит, нет ли версии новее. Сначала читает update.json, который лежит
// рядом с выпуском: обычные файлы GitHub отдаёт без счёта. А его API пускает с
// одного адреса только 60 раз в час, поэтому туда идём, лишь когда файла нет.
func (u *updater) check(ctx context.Context) error {
	if updateRepo == "" {
		return errors.New("Место для обновлений ещё не настроено")
	}
	ctx, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	r, err := fromFile(ctx)
	if err != nil {
		logf("обновления, файл: %v", err)
		r, err = fromAPI(ctx)
	}
	if err != nil {
		return err
	}
	if r != nil && !newer(r.version, appVersion) {
		r = nil
	}
	if r != nil && r.sum == "" {
		return errors.New("Версия " + r.version + " ещё собирается, попробуй через пару минут")
	}
	u.mu.Lock()
	u.found = r
	u.mu.Unlock()
	return nil
}

func ask(ctx context.Context, url string, out any) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Baryga/"+appVersion)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return res, fmt.Errorf("ответ %d", res.StatusCode)
	}
	return res, json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
}

const maxUpdate = 200 << 20

func fromFile(ctx context.Context) (*release, error) {
	var r struct {
		Version string `json:"version"`
		Notes   string `json:"notes"`
		Files   map[string]struct {
			Size int64  `json:"size"`
			Sum  string `json:"sha256"`
		} `json:"files"`
	}
	page := githubWeb + "/" + updateRepo + "/releases"
	if _, err := ask(ctx, page+"/latest/download/update.json", &r); err != nil {
		return nil, err
	}
	f := r.Files[assetName()]
	if !versionRe.MatchString(r.Version) || !sumRe.MatchString(f.Sum) || f.Size <= 0 || f.Size > maxUpdate {
		return nil, errors.New("в update.json не то, что нужно")
	}
	return &release{version: r.Version, notes: strings.TrimSpace(r.Notes), sum: f.Sum, size: f.Size,
		url: page + "/download/v" + r.Version + "/" + assetName()}, nil
}

// fromAPI возвращает выпуск без суммы, если файлы к нему ещё не выложены.
func fromAPI(ctx context.Context) (*release, error) {
	var r struct {
		Tag    string `json:"tag_name"`
		Body   string `json:"body"`
		Assets []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			Digest string `json:"digest"`
			URL    string `json:"browser_download_url"`
		} `json:"assets"`
	}
	res, err := ask(ctx, githubAPI+"/repos/"+updateRepo+"/releases/latest", &r)
	switch {
	case res == nil:
		logf("обновления: %v", err)
		return nil, errors.New("Не достучался до GitHub, проверь интернет")
	case res.StatusCode == 404:
		return nil, nil // выпусков ещё не было
	case res.StatusCode == 403 || res.StatusCode == 429:
		wait := 60
		if at, e := strconv.ParseInt(res.Header.Get("X-Ratelimit-Reset"), 10, 64); e == nil {
			wait = min(max(int(time.Until(time.Unix(at, 0)).Minutes())+1, 1), 60)
		}
		return nil, fmt.Errorf("GitHub просит подождать, его слишком часто спрашивали. Попробуй через %d мин.", wait)
	case res.StatusCode != 200:
		return nil, fmt.Errorf("GitHub ответил ошибкой %d, попробуй позже", res.StatusCode)
	case err != nil:
		return nil, errors.New("GitHub ответил непонятно, попробуй позже")
	}
	ver := strings.TrimPrefix(r.Tag, "v")
	if !versionRe.MatchString(ver) {
		return nil, nil
	}
	out := &release{version: ver, notes: strings.TrimSpace(r.Body)}
	for _, f := range r.Assets {
		if sum, ok := strings.CutPrefix(f.Digest, "sha256:"); ok && f.Name == assetName() && f.Size > 0 && f.Size <= maxUpdate {
			out.url, out.sum, out.size = f.URL, sum, f.Size
		}
	}
	return out, nil
}

// updateNews это сообщение поверх игры о новой версии.
func updateNews(v updateView) alert {
	line, _, _ := strings.Cut(v.Notes, "\n")
	if line == "" {
		line = "Поставлю сам и перезапущусь"
	}
	return alert{Update: v.Found, Head: "Вышла версия " + v.Found, Text: line, Short: line}
}

// watchUpdates ждёт новую версию и один раз сообщает о ней поверх игры.
// На странице полоса с кнопкой висит, пока не обновишься или не нажмёшь «Потом».
func (a *App) watchUpdates() {
	if updateRepo == "" {
		return
	}
	for told := ""; ; time.Sleep(time.Hour) {
		if a.up.check(context.Background()) != nil {
			continue
		}
		a.mu.Lock()
		if v := a.up.view(); v.Found != "" && v.Found != told {
			told = v.Found
			a.show(updateNews(v))
		}
		a.bump()
		a.mu.Unlock()
	}
}

// update ставит найденную версию и перезапускает программу. Работает в фоне,
// чтобы страница могла показывать проценты.
func (a *App) update() {
	if v := a.up.view(); v.Busy || v.Found == "" {
		return
	}
	go func() {
		exe, err := a.up.install(context.Background())
		if err == nil {
			a.stop(exe)
			return
		}
		a.mu.Lock()
		a.show(alert{Head: "Не обновился", Text: err.Error(), Short: err.Error()})
		a.bump()
		a.mu.Unlock()
	}()
}

type counter struct{ u *updater }

func (c counter) Write(p []byte) (int, error) {
	c.u.mu.Lock()
	c.u.done += int64(len(p))
	c.u.mu.Unlock()
	return len(p), nil
}

// install скачивает новую версию, проверяет её и меняет местами со старой.
// Возвращает путь к программе, которую надо запустить.
func (u *updater) install(ctx context.Context) (string, error) {
	u.mu.Lock()
	r := u.found
	if r == nil || u.busy {
		u.mu.Unlock()
		return "", errors.New("Сейчас обновлять нечего")
	}
	u.busy, u.done, u.err = true, 0, ""
	u.mu.Unlock()
	path, err := u.swap(ctx, r)
	u.mu.Lock()
	u.busy = false
	if err != nil {
		u.err = err.Error()
	}
	u.mu.Unlock()
	return path, err
}

func (u *updater) swap(ctx context.Context, r *release) (string, error) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", errors.New("Не понял, где лежит программа")
	}
	fresh, old := freshName(exe), exe+".old"
	defer os.Remove(fresh)
	f, err := os.OpenFile(fresh, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", errors.New("Не могу записать файл рядом с программой. Перенеси Baryga.exe в обычную папку, например на рабочий стол")
	}
	sum, err := u.download(ctx, r, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		logf("обновление не скачалось: %v", err)
		return "", errors.New("Обновление не скачалось до конца, попробуй ещё раз")
	}
	if sum != r.sum {
		logf("обновление: сумма %s, ждали %s", sum, r.sum)
		return "", errors.New("Скачанный файл повреждён, старая версия осталась на месте")
	}
	// Пробуем новую версию, пока старая ещё цела.
	tctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	out, err := exec.CommandContext(tctx, fresh, "-version").Output()
	if err != nil || strings.TrimSpace(string(out)) != r.version {
		logf("обновление не запускается: %v %q", err, out)
		return "", errors.New("Новая версия не запускается, оставил старую")
	}
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return "", errors.New("Не получилось заменить файл программы: " + err.Error())
	}
	if err := os.Rename(fresh, exe); err != nil {
		os.Rename(old, exe)
		return "", errors.New("Не получилось поставить новую версию, вернул старую")
	}
	return exe, nil
}

// freshName: на Windows новый файл тоже должен кончаться на .exe, иначе его не запустить.
func freshName(exe string) string {
	ext := filepath.Ext(exe)
	return strings.TrimSuffix(exe, ext) + "-new" + ext
}

func (u *updater) download(ctx context.Context, r *release, w io.Writer) (string, error) {
	ctx, stop := context.WithTimeout(ctx, 10*time.Minute)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "GET", r.url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Baryga/"+appVersion)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("ответ %d", res.StatusCode)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h, counter{u}), io.LimitReader(res.Body, r.size+1))
	if err == nil && n != r.size {
		err = fmt.Errorf("пришло %d байт из %d", n, r.size)
	}
	return hex.EncodeToString(h.Sum(nil)), err
}

// cleanOld убирает прошлую версию, когда она закроется.
func cleanOld() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	for i := 0; i < 20; i++ {
		if err := os.Remove(exe + ".old"); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(time.Second)
	}
}
