package main

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Патчноуты. Разработчики выкладывают их в ленту новостей Steam, она как раз для
// программ. Оттуда берём свежие на русском, а старые есть только на английском, но
// названия предметов в базе лежат на обоих языках.
//
// Угадать цену по тексту нельзя. Зато можно найти в патчноуте предметы с аукциона,
// понять, что с ними сделали, и посмотреть по истории цен, что бывало с такими раньше.

const steamGame = "1818450"

var (
	steamWeb = "https://store.steampowered.com"
	steamAPI = "https://api.steampowered.com"
)

// Что патчноут сделал с предметом.
const (
	patchCase = "case" // положили в Особый или Передовой кейс
	patchGone = "gone" // был в Особом кейсе, а в новом его нет
	patchUp   = "up"   // усилили
	patchDown = "down" // ослабили
	patchMix  = "mix"  // что-то стало лучше, что-то хуже
	patchTalk = "talk" // просто упомянули
)

type patchHit struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Line string `json:"line"` // что написано, только по-русски
}

type patchNote struct {
	Date string     `json:"date"` // из названия: 2026-12-23
	At   int64      `json:"at"`
	URL  string     `json:"url"`
	Ru   bool       `json:"ru"`
	Hits []patchHit `json:"hits"`
}

// patchVer поднимаем, когда учимся читать патчноуты по-новому: тогда они перечитаются.
const patchVer = 1

type patchFile struct {
	Ver   int         `json:"v"`
	Old   int64       `json:"old"`  // когда читали старые
	Told  string      `json:"told"` // о каком уже сказали
	Notes []patchNote `json:"notes"`
}

var patchTitle = regexp.MustCompile(`(?i)(?:патч ?ноут|patch ?notes?).*?(\d{1,2})\.(\d{1,2})\.(\d{4}|\d{2})\b`)

// patchDate достаёт дату из названия «Патчноут [23.12.2026]».
func patchDate(title string) string {
	m := patchTitle.FindStringSubmatch(title)
	if m == nil {
		return ""
	}
	d, _ := strconv.Atoi(m[1])
	mon, _ := strconv.Atoi(m[2])
	y, _ := strconv.Atoi(m[3])
	if y < 100 {
		y += 2000
	}
	s := fmt.Sprintf("%04d-%02d-%02d", y, mon, d)
	if _, err := time.Parse("2006-01-02", s); err != nil {
		return ""
	}
	return s
}

type patchLine struct {
	text string
	head bool
}

var (
	tagHead  = regexp.MustCompile(`(?i)\[h\d[^\]]*\]|<h\d[^>]*>|<div class="bb_h\d">`)
	tagLine  = regexp.MustCompile(`(?i)\[/?(?:h\d|p|\*|tr|td|th|table|o?list|quote)\b[^\]]*\]|\[/?\*\]|</?(?:h\d|div|p|li|ul|ol|tr|td|th|table|blockquote|br)\b[^>]*>`)
	tagOther = regexp.MustCompile(`\[/?[a-zA-Z][^\]]*\]|</?[a-zA-Z][^>]*>`)
)

// patchLines делит патчноут на строки и отмечает заголовки.
func patchLines(raw string) (out []patchLine) {
	s := tagHead.ReplaceAllString(raw, "\n\x01")
	s = tagOther.ReplaceAllString(tagLine.ReplaceAllString(s, "\n"), "")
	head := false
	for _, l := range strings.Split(html.UnescapeString(s), "\n") {
		head = head || strings.HasPrefix(l, "\x01")
		t := strings.Join(strings.Fields(strings.TrimLeft(l, "\x01•●–— \t\u00a0")), " ")
		if t != "" {
			out = append(out, patchLine{t, head})
			head = false
		}
	}
	return
}

// Русские и латинские буквы, которые выглядят одинаково: в патчноутах «АК-308» пишут и так и так.
var sameLook = strings.NewReplacer("ё", "e", "а", "a", "в", "b", "е", "e", "к", "k", "м", "m", "н", "h", "о", "o", "р", "p", "с", "c", "т", "t", "у", "y", "х", "x")

type patchWord struct {
	key  string
	big  bool // с большой буквы
	from int
}

func patchWords(s string) (out []patchWord) {
	from := -1
	flush := func(to int) {
		if from >= 0 {
			w := strings.Trim(s[from:to], "-.,/+")
			if w != "" {
				r := []rune(w)[0]
				out = append(out, patchWord{sameLook.Replace(strings.ToLower(w)), unicode.IsUpper(r), from})
			}
		}
		from = -1
	}
	for i, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-.,/+", r) {
			if from < 0 {
				from = i
			}
		} else {
			flush(i)
		}
	}
	flush(len(s))
	return
}

type nameBook struct {
	ids  map[string]string
	most int
}

func wordsKey(ws []patchWord) string {
	l := make([]string, len(ws))
	for i, w := range ws {
		l[i] = w.key
	}
	return strings.Join(l, " ")
}

var patchNames = sync.OnceValue(func() *nameBook {
	b := &nameBook{ids: map[string]string{}}
	good := func(it *Item) int { // одно имя бывает у нескольких предметов
		n := 0
		if it.Cat != "other" {
			n += 2
		}
		if it.Odd == 0 {
			n++
		}
		return n
	}
	for i := range items {
		it := &items[i]
		for _, name := range []string{it.Name, it.Eng} {
			ws := patchWords(name)
			k := wordsKey(ws)
			if len(k) < 3 {
				continue
			}
			if was := b.ids[k]; was == "" || good(it) > good(itemByID[was]) {
				b.ids[k] = it.ID
			}
			b.most = max(b.most, len(ws))
		}
	}
	return b
})

var patchTail = regexp.MustCompile(` [—–-] | \| |: |;`)

// exact говорит, что строка это название предмета и больше почти ничего.
func (b *nameBook) exact(s string) string {
	if i := patchTail.FindStringIndex(s); i != nil {
		s = s[:i[0]]
	}
	ws := patchWords(s)
	for len(ws) > 0 { // «Рюкзак ZIVCAS Sisyphus-6»: первое слово говорит, что это за вещь
		if id := b.ids[wordsKey(ws)]; id != "" {
			return id
		}
		if len(ws) < 3 {
			break
		}
		ws = ws[1:]
		if !ws[0].big {
			break
		}
	}
	return ""
}

// find ищет названия внутри строки. Одно обычное слово вроде «Батарейка» ничего не
// значит: так зовут и раскраски. Поэтому нужны хотя бы два слова или цифра в названии.
func (b *nameBook) find(s string, ru bool) (out []string) {
	ws := patchWords(s)
	if id := b.exact(s); id != "" && (len(ws) < 3 || patchTail.FindStringIndex(s) == nil) {
		return []string{id}
	}
	for i := 0; i < len(ws); {
		step := 1
		for n := min(b.most, len(ws)-i); n > 0; n-- {
			id := b.ids[wordsKey(ws[i:i+n])]
			if id == "" || !ws[i].big {
				continue
			}
			if n == 1 && !strings.ContainsAny(ws[i].key, "0123456789") && (!ru || i == 0 || catOf(id) != "art" || strings.HasSuffix(s[:ws[i].from], "«")) {
				continue
			}
			out, step = append(out, id), n
			break
		}
		i += step
	}
	return
}

var (
	patchCaseHead = regexp.MustCompile(`(?i)^(?:(?:new )?(special|advanced) (?:season )?case|(?:новый )?(особый|передовой) (?:сезонный )?кейс)`)
	patchChange   = regexp.MustCompile(`([+−–-]?\d[\d.,]*)[^→>]*?(?:→|->)\s*([+−–-]?\d[\d.,]*)`)
	lessIsMore    = regexp.MustCompile(`(?i)recoil|spread|sway|reload|time|cooldown|consumption|отдач|разброс|колыхан|раскач|перезаряд|врем|расход|откат`)
	badStuff      = regexp.MustCompile(`(?i)radiation|temperature|biolog|psy|радиац|температур|биолог|пси-`)
	shields       = regexp.MustCompile(`(?i)resist|protect|защит|устойчив|сопротив|вывод|carry|перенос`)
	heavy         = regexp.MustCompile(`(?i)(?:^|\s)(?:weight|вес)`)
)

func patchNum(s string) float64 {
	s = strings.NewReplacer("−", "-", "–", "-", ",", ".").Replace(strings.TrimRight(s, ".,"))
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// better говорит, стало лучше (1) или хуже (-1) от строки «Урон: 45 → 46».
func better(line string) int {
	m := patchChange.FindStringSubmatchIndex(line)
	if m == nil {
		return 0
	}
	what, d := line[:m[2]], cmp.Compare(patchNum(line[m[4]:m[5]]), patchNum(line[m[2]:m[3]]))
	if !shields.MatchString(what) && (lessIsMore.MatchString(what) || badStuff.MatchString(what) || heavy.MatchString(what)) {
		return -d
	}
	return d
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

// readPatch находит в патчноуте предметы и то, что с ними сделали.
func readPatch(raw string, ru bool) []patchHit {
	b := patchNames()
	type found struct {
		up, down int
		lines    []string
		in, talk string
	}
	by, order := map[string]*found{}, []string{}
	get := func(id string) *found {
		if by[id] == nil {
			by[id] = &found{}
			order = append(order, id)
		}
		return by[id]
	}
	subject, box := "", ""
	for _, l := range patchLines(raw) {
		if l.head {
			subject, box = b.exact(l.text), ""
			if m := patchCaseHead.FindStringSubmatch(l.text); m != nil {
				if box = "Передовой"; strings.EqualFold(m[1], "special") || strings.EqualFold(m[2], "особый") {
					box = "Особый"
				}
			}
			continue
		}
		if d := better(l.text); d != 0 {
			id := subject
			if in := b.find(l.text, ru); len(in) == 1 {
				id = in[0]
			}
			if id != "" {
				f := get(id)
				if f.lines = append(f.lines, l.text); d > 0 {
					f.up++
				} else {
					f.down++
				}
			}
			continue
		}
		if id := b.exact(l.text); id != "" {
			subject = id
		}
		for _, id := range b.find(l.text, ru) {
			f := get(id)
			if box != "" && f.in == "" {
				f.in = box
			}
			if f.talk == "" || len([]rune(f.talk)) < 40 && len(l.text) > len(f.talk) {
				f.talk = l.text
			}
		}
	}
	out := []patchHit{}
	for _, id := range order {
		f, h := by[id], patchHit{ID: id, Kind: patchTalk}
		switch {
		case f.up > 0 && f.down > 0:
			h.Kind = patchMix
		case f.up > 0:
			h.Kind = patchUp
		case f.down > 0:
			h.Kind = patchDown
		case f.in != "":
			h.Kind, h.Line = patchCase, f.in
		}
		if ru && len(f.lines) > 0 {
			h.Line = clip(strings.Join(f.lines[:min(len(f.lines), 3)], ", "), 150)
		} else if ru && h.Kind == patchTalk {
			h.Line = clip(f.talk, 150)
		}
		out = append(out, h)
	}
	return out
}

func fetchText(ctx context.Context, url string) ([]byte, error) {
	ctx, stop := context.WithTimeout(ctx, 40*time.Second)
	defer stop()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("новости Steam ответили %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 24<<20))
}

// freshPatches это последние новости на русском, их там десяток.
func freshPatches(ctx context.Context) (out []patchNote, err error) {
	b, err := fetchText(ctx, steamWeb+"/feeds/news/app/"+steamGame+"/?l=russian")
	if err != nil {
		return nil, err
	}
	var f struct {
		Items []struct {
			Title string `xml:"title"`
			Link  string `xml:"link"`
			Date  string `xml:"pubDate"`
			Text  string `xml:"description"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if len(f.Items) == 0 {
		return nil, errors.New("в ленте Steam пусто")
	}
	for _, x := range f.Items {
		at, err := time.Parse(time.RFC1123Z, strings.TrimSpace(x.Date))
		if d := patchDate(x.Title); d != "" && err == nil {
			out = append(out, patchNote{d, at.UnixMilli(), patchLink(x.Link), true, readPatch(x.Text, true)})
		}
	}
	return out, nil
}

// oldPatches это патчноуты за последние месяцы, на английском.
func oldPatches(ctx context.Context, count int) (out []patchNote, err error) {
	b, err := fetchText(ctx, steamAPI+"/ISteamNews/GetNewsForApp/v2/?appid="+steamGame+"&maxlength=0&feeds=steam_community_announcements&count="+itoa(int64(count)))
	if err != nil {
		return nil, err
	}
	var f struct {
		News struct {
			Items []struct {
				Title string `json:"title"`
				URL   string `json:"url"`
				Date  int64  `json:"date"`
				Text  string `json:"contents"`
			} `json:"newsitems"`
		} `json:"appnews"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	for _, x := range f.News.Items {
		if d := patchDate(x.Title); d != "" {
			out = append(out, patchNote{d, x.Date * 1000, patchLink(x.URL), false, readPatch(x.Text, false)})
		}
	}
	return out, nil
}

// patchLink оставляет ссылку, только если она ведёт на страницу игры в Steam.
func patchLink(s string) string {
	i := strings.LastIndex(strings.TrimRight(strings.TrimSpace(s), "/"), "/")
	id := strings.TrimRight(strings.TrimSpace(s), "/")[i+1:]
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return "https://store.steampowered.com/news/app/" + steamGame
	}
	return "https://store.steampowered.com/news/app/" + steamGame + "/view/" + id
}

// mergePatches кладёт новые к старым. Один и тот же патчноут бывает на двух языках:
// строчки берём русские, а предметы из обоих.
func mergePatches(all, more []patchNote) []patchNote {
	all = slices.Clone(all)
	for _, n := range more {
		i := slices.IndexFunc(all, func(x patchNote) bool { return x.Date == n.Date })
		if i < 0 {
			all = append(all, n)
			continue
		}
		a, b := all[i], n
		if a.Ru && !b.Ru {
			a, b = b, a
		}
		for _, h := range a.Hits {
			if !slices.ContainsFunc(b.Hits, func(x patchHit) bool { return x.ID == h.ID }) {
				b.Hits = append(slices.Clip(b.Hits), h)
			}
		}
		all[i] = b
	}
	slices.SortStableFunc(all, func(x, y patchNote) int { return cmp.Compare(y.Date, x.Date) })
	return all
}

// watchPatches раз в час смотрит, не вышел ли новый патчноут.
func (a *App) watchPatches() {
	path := filepath.Join(a.dir, "patches.json")
	var f patchFile
	if b, err := os.ReadFile(path); err != nil || json.Unmarshal(b, &f) != nil || f.Ver != patchVer {
		f = patchFile{Ver: patchVer, Told: f.Told}
	}
	a.setPatches(f.Notes)
	for bad := 0; ; {
		fresh, err := freshPatches(context.Background())
		if old := time.UnixMilli(f.Old); err == nil && time.Since(old) > 3*24*time.Hour {
			// Программу могли не включать пару недель, а в ленте только последние новости.
			count := 60
			if f.Old == 0 {
				count = 600
			}
			var l []patchNote
			if l, err = oldPatches(context.Background(), count); err == nil {
				f.Notes, f.Old = mergePatches(f.Notes, l), time.Now().UnixMilli()
			}
		}
		if err != nil {
			if bad++; bad == 1 {
				logf("патчноуты: %v", err)
			}
		} else if bad = 0; len(f.Notes)+len(fresh) > 0 {
			f.Notes = mergePatches(f.Notes, fresh)
			a.setPatches(f.Notes)
			if n := f.Notes[0]; n.Date != f.Told {
				f.Told = n.Date
				logf("патчноут %s: предметов %d, всего патчноутов %d", n.Date, len(n.Hits), len(f.Notes))
				a.tellPatch(n)
			}
			if b, err := json.Marshal(f); err == nil {
				os.WriteFile(path, b, 0o600)
			}
		}
		if bad > 0 && bad < 6 {
			time.Sleep(10 * time.Minute)
		} else {
			time.Sleep(time.Hour)
		}
	}
}

func (a *App) setPatches(l []patchNote) {
	ids := map[string]bool{}
	for _, e := range patchEvents(l) {
		ids[e.id] = true
	}
	a.mu.Lock()
	a.patches, a.patched, a.patchSeen = l, ids, nil
	a.bump()
	a.mu.Unlock()
}

// tellPatch сообщает о новом патчноуте, если он и правда новый и в нём есть что смотреть.
func (a *App) tellPatch(n patchNote) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Since(time.UnixMilli(n.At)) > 36*time.Hour {
		return
	}
	hits := a.sellable(n.Hits)
	if len(hits) == 0 {
		return
	}
	at, _ := time.Parse("2006-01-02", n.Date)
	text := "Что это значит для цены, смотри на вкладке «Патчноуты»"
	if k := len(hits) - 1; k > 0 {
		text = "И ещё предметов: " + itoa(int64(k)) + ". Смотри вкладку «Патчноуты»"
	}
	a.show(alert{ID: hits[0].ID, Q: -1, Head: "Патчноут " + at.Format("02.01"), Text: text, Short: "есть в новом патчноуте"})
	a.bump()
}

var patchOrder = []string{patchCase, patchGone, patchUp, patchDown, patchMix, patchTalk}

// sellable оставляет то, что бывает на аукционе, важное вперёд. Вызывается под замком.
func (a *App) sellable(l []patchHit) (out []patchHit) {
	for _, h := range l {
		if s := a.st[h.ID]; s != nil && !s.never && (s.total > 0 || s.perDay > 0 || (a.prices != nil && a.prices.seen(h.ID) > 0)) {
			out = append(out, h)
		}
	}
	slices.SortStableFunc(out, func(x, y patchHit) int {
		return slices.Index(patchOrder, x.Kind) - slices.Index(patchOrder, y.Kind)
	})
	return
}

// boxRun это состав кейса с какого-то дня.
type boxRun struct {
	at   time.Time
	name string
	ids  []string
}

// boxRuns складывает составы, которые мы записали сами, с теми, что нашлись в патчноутах.
// От старых к новым.
func boxRuns(notes []patchNote) (out []boxRun) {
	byName := map[string]string{}
	for _, it := range items {
		if byName[it.Name] == "" && it.Cat != "other" {
			byName[it.Name] = it.ID
		}
	}
	for _, r := range caseRuns {
		at, _ := time.Parse("2006-01-02", r.from)
		x := boxRun{at: at, name: r.name}
		for _, n := range r.items {
			if id := byName[n]; id != "" {
				x.ids = append(x.ids, id)
			}
		}
		out = append(out, x)
	}
	for _, n := range notes {
		at, _ := time.Parse("2006-01-02", n.Date)
		for _, name := range []string{"Особый", "Передовой"} {
			if slices.ContainsFunc(out, func(r boxRun) bool { return r.name == name && r.at.Sub(at).Abs() < 5*24*time.Hour }) {
				continue
			}
			x := boxRun{at: at, name: name}
			for _, h := range n.Hits {
				if h.Kind == patchCase && h.Line == name {
					x.ids = append(x.ids, h.ID)
				}
			}
			if len(x.ids) > 0 {
				out = append(out, x)
			}
		}
	}
	slices.SortStableFunc(out, func(x, y boxRun) int { return x.at.Compare(y.at) })
	return
}

// patchEvent это одно изменение одного предмета.
type patchEvent struct {
	id, kind string
	at       int64
}

// patchEvents собирает всё, что когда-либо меняли, по видам. По ним считаем, что бывает с ценой.
func patchEvents(notes []patchNote) (out []patchEvent) {
	var last *boxRun
	for _, r := range boxRuns(notes) {
		for _, id := range r.ids {
			out = append(out, patchEvent{id, patchCase, r.at.UnixMilli()})
		}
		if r.name != "Особый" {
			continue
		}
		if last != nil {
			for _, id := range last.ids {
				if !slices.Contains(r.ids, id) {
					out = append(out, patchEvent{id, patchGone, r.at.UnixMilli()})
				}
			}
		}
		last = &r
	}
	for _, n := range notes {
		for _, h := range n.Hits {
			if h.Kind == patchUp || h.Kind == patchDown || h.Kind == patchMix {
				out = append(out, patchEvent{h.ID, h.Kind, n.At})
			}
		}
	}
	return
}

// shift говорит, почём вещь брали в одни дни и почём в другие. Разные качества и
// заточки между собой не сравниваем.
func (r *archive) shift(id string, a0, a1, b0, b1 int64) (before, after float64, ok bool) {
	r.mu.Lock()
	b := r.book[id]
	if b == nil {
		r.mu.Unlock()
		return
	}
	days := b.whole().Days
	r.mu.Unlock()
	pick := func(l []dayCell, from, to int64) (out []dayCell) {
		for _, c := range l {
			if t := dayStart(c.Day) + dayMs/2; t >= from && t < to {
				out = append(out, c)
			}
		}
		return
	}
	type side struct{ before, after, ratio, w float64 }
	var all []side
	sum := 0.
	for _, l := range days {
		l = calm(l)
		x, n := midOf(pick(l, a0, a1))
		y, m := midOf(pick(l, b0, b1))
		if n >= 3 && m >= 3 && x > 0 {
			w := math.Sqrt(float64(min(n, m)))
			all, sum = append(all, side{x, y, y / x, w}), sum+w
		}
	}
	slices.SortFunc(all, func(x, y side) int { return cmp.Compare(x.ratio, y.ratio) })
	half := 0.
	for _, s := range all {
		if half += s.w; half*2 >= sum {
			return s.before, s.after, true
		}
	}
	return
}

// patchLesson это то, что обычно бывает с ценой после такой правки.
type patchLesson struct {
	N    int     `json:"n"` // на скольких случаях держится
	Low  float64 `json:"low"`
	Mid  float64 `json:"mid"`
	High float64 `json:"high"`
}

const lessonMin = 5 // меньше случаев ничего не доказывают

// lessons считает, на сколько процентов менялась цена примерно через неделю после правки.
func (r *archive) lessons(ev []patchEvent, now int64) map[string]patchLesson {
	by := map[string][]float64{}
	for _, e := range ev {
		if e.at+13*dayMs > now {
			continue // ещё не ясно, чем кончилось
		}
		if x, y, ok := r.shift(e.id, e.at-11*dayMs, e.at-dayMs, e.at+4*dayMs, e.at+12*dayMs); ok {
			by[e.kind] = append(by[e.kind], (y/x-1)*100)
		}
	}
	out := map[string]patchLesson{}
	for k, l := range by {
		slices.Sort(l)
		out[k] = patchLesson{len(l), quantile(l, .25), quantile(l, .5), quantile(l, .75)}
	}
	return out
}

type patchItem struct {
	patchHit
	Before float64 `json:"before"` // почём брали до патча
	After  float64 `json:"after"`  // и почём сейчас или через неделю после, если патч старый
}

type patchPage struct {
	Date  string      `json:"date"`
	URL   string      `json:"url"`
	Fresh bool        `json:"fresh"` // ещё не прошло двух недель
	Items []patchItem `json:"items"`
}

type patchView struct {
	Notes   []patchPage            `json:"notes"`
	Lessons map[string]patchLesson `json:"lessons"`
	Min     int                    `json:"min"`
	Demo    bool                   `json:"demo"`
}

const patchPages = 6

// patchesView готовит вкладку «Патчноуты».
func (a *App) patchesView(now time.Time) patchView {
	a.mu.Lock()
	notes, r := a.patches, a.prices
	v := patchView{Notes: []patchPage{}, Min: lessonMin, Demo: a.market.Demo()}
	if a.patchSeen != nil && now.Sub(a.patchAt) < time.Minute {
		defer a.mu.Unlock()
		return *a.patchSeen
	}
	ev := patchEvents(notes)
	var ats []int64
	for _, n := range notes[:min(len(notes), patchPages)] {
		hits := []patchHit{}
		for _, e := range ev { // кейсы берём из общего списка: он точнее
			if d := time.UnixMilli(e.at).UTC().Format("2006-01-02"); d == n.Date && (e.kind == patchCase || e.kind == patchGone) {
				hits = append(hits, patchHit{ID: e.id, Kind: e.kind})
			}
		}
		for _, h := range n.Hits {
			if !slices.ContainsFunc(hits, func(x patchHit) bool { return x.ID == h.ID }) {
				hits = append(hits, h)
			}
		}
		p := patchPage{Date: n.Date, URL: n.URL, Fresh: now.UnixMilli()-n.At < 14*dayMs, Items: []patchItem{}}
		for _, h := range a.sellable(hits) {
			if h.Kind != patchTalk || (n.Ru && h.Line != "") {
				p.Items = append(p.Items, patchItem{patchHit: h})
			}
		}
		v.Notes, ats = append(v.Notes, p), append(ats, n.At)
	}
	a.mu.Unlock()
	t := now.UnixMilli()
	for i := range v.Notes {
		at := ats[i]
		from, to := at+4*dayMs, at+12*dayMs
		if v.Notes[i].Fresh {
			from, to = max(at, t-3*dayMs)-dayMs/2, t+dayMs
		}
		for j := range v.Notes[i].Items {
			x := &v.Notes[i].Items[j]
			x.Before, x.After, _ = r.shift(x.ID, at-11*dayMs, at-dayMs/2, from, to)
		}
	}
	v.Lessons = r.lessons(ev, t)
	a.mu.Lock()
	a.patchSeen, a.patchAt = &v, now
	a.mu.Unlock()
	return v
}

// patchBands это отметки на графике цены: когда предмет меняли.
func (a *App) patchBands(id string) (out []caseBand) {
	a.mu.Lock()
	defer a.mu.Unlock()
	name := map[string]string{patchUp: "Усилили", patchDown: "Ослабили", patchMix: "Изменили"}
	for _, n := range a.patches {
		for _, h := range n.Hits {
			if h.ID == id && name[h.Kind] != "" {
				out = append(out, caseBand{name[h.Kind], n.At, 0})
			}
		}
	}
	return
}
