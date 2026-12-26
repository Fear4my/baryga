package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed ui
var uiFS embed.FS

var mimeTypes = map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".json": "application/json; charset=utf-8", ".webp": "image/webp", ".png": "image/png", ".woff2": "font/woff2"}

type stateView struct {
	App     string         `json:"app"`
	Version int64          `json:"version"`
	Demo    bool           `json:"demo"`
	Problem string         `json:"problem"` // "key", "access", "net" или пусто
	NetErr  string         `json:"netErr"`
	HookErr string         `json:"hookErr"`
	Total   int            `json:"total"`
	Scanned int            `json:"scanned"`
	Never   int            `json:"never"` // этих на аукционе не бывает, их не считаем
	Stale   int            `json:"stale"` // проверено в прошлый запуск и ещё не освежено
	LastID  string         `json:"lastId"`
	LastAt  int64          `json:"lastAt"`
	Fresh   int64          `json:"fresh"`
	Fats    int64          `json:"fats"`
	FatP    int64          `json:"fatProfitNow"`
	MinP    int64          `json:"minProfitNow"`
	Spend   int64          `json:"spendable"`
	Deals   []Deal         `json:"deals"`
	Small   []Deal         `json:"small"` // выгодно в процентах, но рублей меньше, чем просили
	Left    float64        `json:"left"`  // сколько минут до конца первого круга, 0 если он закончен
	Sharps  []Deal         `json:"sharps"`
	FarmUp  []farmTip      `json:"farmUp"`
	FarmAll []farmPrice    `json:"farmAll"`
	Stash   []farmPrice    `json:"stash"`
	Cases   []caseView     `json:"cases"`
	ArtLots []Deal         `json:"artLots"` // «Ликвид»: выгодные лоты на артефакты из списка
	Build   *buildView     `json:"build"`   // подобранная сборка
	NoCase  []string       `json:"noCase"`  // вещи из кейсов, которых нет в базе предметов
	Wallet  walletView     `json:"wallet"`
	Favs    []favView      `json:"favs"`
	Alerts  []alert        `json:"alerts"`
	Blurry  int64          `json:"blurry"`  // когда не разобрали деньги на экране, 0 если всё хорошо
	BadLots int            `json:"badLots"` // сколько своих лотов не разобрали, картинка та же
	Config  map[string]any `json:"config"`
	Now     int64          `json:"now"`
	Update  updateView     `json:"update"`
	Window  bool           `json:"window"` // открыто отдельное окно
	Worth   *worthView     `json:"worth"`  // что обвели на экране, null если ещё ничего
	Limits  limitView      `json:"limits"`
}

type holding struct {
	Purchase
	NowUnit int64 `json:"nowUnit"` // по какой цене выставлять сейчас
	NowNet  int64 `json:"nowNet"`
	TellAt  int64 `json:"tellAt"`  // на какой цене за весь лот дам знать
	Checked bool  `json:"checked"` // цены уже проверял
	Cheaper int   `json:"cheaper"` // сколько таких же лотов стоит дешевле твоего
	Best    int64 `json:"best"`    // и почём самый дешёвый, за штуку
}

type walletView struct {
	Known    bool      `json:"known"`
	Seen     int64     `json:"seen"`
	Balance  int64     `json:"balance"`
	Invested int64     `json:"invested"`
	Earned   int64     `json:"earned"`
	Mail     int64     `json:"mail"`  // ждёт на почте
	Total    int64     `json:"total"` // карман, почта и товар вместе
	Took     int64     `json:"took"`  // сколько забрали с почты в последний раз
	TookAt   int64     `json:"tookAt"`
	Hold     []holding `json:"hold"`
	Sold     []holding `json:"sold"`
	Capital  []Point   `json:"capital"`
}

type level struct {
	P    int   `json:"p"`
	Live int64 `json:"live"`
}

type favView struct {
	Fav
	Scanned  bool    `json:"scanned"`
	Market   int64   `json:"market"`
	Cheapest int64   `json:"cheapest"`
	CheapLot int64   `json:"cheapLot"`
	CheapN   int     `json:"cheapN"`
	Change   float64 `json:"change"`
	PerDay   float64 `json:"perDay"`
	Hit      bool    `json:"hit"`
	Live     int64   `json:"live"` // почём берут прямо сейчас
	HitUp    bool    `json:"hitUp"`
	Levels   []level `json:"levels"` // почём берут с разной заточкой
}

func (a *App) view() stateView {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	w := a.wallet()
	v := stateView{App: appVersion, Version: a.version, Demo: a.market.Demo(), NetErr: a.netErr, HookErr: a.hookErr,
		LastID: a.lastID, LastAt: a.lastAt.UnixMilli(), Fresh: a.fresh, Fats: a.fats, FatP: a.fatProfit(), MinP: a.minProfit(),
		Spend: a.spendable(), Now: now.UnixMilli(), Update: a.up.view(), Window: a.windows > 0, Worth: a.worthNow(), Build: a.buildNow(), Limits: a.lim.view(now), Deals: []Deal{}, Small: []Deal{}, Sharps: []Deal{}, FarmUp: a.farmNews(now), FarmAll: a.farmPrices(farmList), Stash: a.farmPrices(stashList), Cases: a.caseViews(now), ArtLots: []Deal{}, NoCase: append([]string{}, caseMissing...), Favs: []favView{}, Alerts: append([]alert{}, a.alerts...), Blurry: a.blurryAt, BadLots: a.blurryLots}
	switch {
	case errors.Is(a.fatal, errKey):
		v.Problem = "key"
	case errors.Is(a.fatal, errAccess):
		v.Problem = "access"
	case a.netErr != "":
		v.Problem = "net"
	case a.partial():
		v.Problem = "part"
	}
	var all []Deal
	held, done := a.held(), 0 // done: сколько проверили уже в этот запуск
	for _, id := range a.order {
		s := a.st[id]
		if a.skip(id) && !held[id] && !a.farmed(id) && !inCases(id) && !a.isFav(id) {
			continue
		}
		if s.never && !held[id] && !a.isFav(id) {
			v.Never++
			continue
		}
		v.Total++
		if !s.scanned.IsZero() {
			v.Scanned++
			if !s.scanned.Before(a.started) {
				done++
			} else if now.Sub(s.scanned) > a.interval(s, held[id] || a.isFav(id), v.Spend) {
				v.Stale++
			}
		}
		for _, d := range s.deals {
			if a.hidden[d.Key] || d.Ends-now.UnixMilli() < 60000 || !a.chosen(d) {
				continue
			}
			if !a.passes(d) {
				if d.Percent >= a.cfg.MinPercent && d.Profit > 0 && (!w.Known || d.Buy <= v.Spend) {
					d.Afford = true
					v.Small = append(v.Small, d)
				}
				continue
			}
			d.Afford = !w.Known || d.Buy <= v.Spend
			d.Fat = a.fat(d)
			all = append(all, d)
		}
		for _, d := range s.picks {
			if a.hidden[d.Key] || d.Ends-now.UnixMilli() < 60000 || !a.chosen(d) || !a.goodPick(s, d) {
				continue
			}
			d.Afford = !w.Known || d.Buy <= v.Spend
			d.Fat = a.fat(d)
			v.ArtLots = append(v.ArtLots, d)
		}
		for _, d := range s.sharps {
			if !a.hidden[d.Key] && d.Ends-now.UnixMilli() > 60000 && a.wantedSharp(d) {
				d.Afford = !w.Known || d.Buy+d.Cost <= v.Spend
				v.Sharps = append(v.Sharps, d)
			}
		}
	}
	sort.SliceStable(v.Small, func(i, j int) bool { return v.Small[i].Profit > v.Small[j].Profit })
	v.Small = v.Small[:min(len(v.Small), 60)]
	if rest := v.Total - v.Scanned + v.Stale; done >= 15 && rest > 0 {
		v.Left = now.Sub(a.started).Minutes() / float64(done) * float64(rest)
	}
	a.arrange(all, w.Known, v.Spend)
	a.arrange(v.ArtLots, w.Known, v.Spend)
	v.ArtLots = v.ArtLots[:min(len(v.ArtLots), 200)]
	if len(all) > 400 {
		all = all[:400]
	}
	v.Deals = append(v.Deals, all...)
	sort.SliceStable(v.ArtLots, func(i, j int) bool { return score(v.ArtLots[i]) > score(v.ArtLots[j]) })
	v.ArtLots = v.ArtLots[:min(len(v.ArtLots), 200)]
	sort.SliceStable(v.Sharps, func(i, j int) bool {
		if v.Sharps[i].Afford != v.Sharps[j].Afford {
			return v.Sharps[i].Afford
		}
		return score(v.Sharps[i]) > score(v.Sharps[j])
	})
	if len(v.Sharps) > 200 {
		v.Sharps = v.Sharps[:200]
	}

	wv := walletView{Known: w.Known, Seen: w.Seen, Balance: w.Balance, Invested: w.invested(), Earned: w.earned(), Mail: w.mail(), Total: w.total(), Took: w.Took, TookAt: w.TookAt,
		Hold: []holding{}, Sold: []holding{}, Capital: append([]Point{}, w.Capital...)}
	for i := len(w.Purchases) - 1; i >= 0; i-- {
		p := w.Purchases[i]
		h := holding{Purchase: p}
		if p.SoldAt != 0 {
			wv.Sold = append(wv.Sold, h)
			continue
		}
		h.NowUnit = p.Target / int64(max(p.Amount, 1))
		if u, ok := a.nowUnit(&p, a.st[p.ID], now); ok {
			h.NowUnit = u
		}
		h.Checked = a.st[p.ID] != nil && !a.st[p.ID].scanned.IsZero()
		h.TellAt = p.threshold()
		h.NowNet = netOf(h.NowUnit*int64(p.Amount), a.cfg.Fee) - p.Extra
		if p.List > 0 {
			h.NowNet = netOf(p.List, a.cfg.Fee) - p.Extra
			h.Cheaper, h.Best = a.cheaper(&p, a.st[p.ID])
		}
		wv.Hold = append(wv.Hold, h)
	}
	slices.SortStableFunc(wv.Sold, func(a, b holding) int { return cmp.Compare(b.SoldAt, a.SoldAt) })
	wv.Sold = wv.Sold[:min(len(wv.Sold), 100)]
	v.Wallet = wv

	for _, f := range a.cfg.Favs {
		v.Favs = append(v.Favs, a.favView(f, now))
	}
	c := a.cfg
	v.Config = map[string]any{"region": c.Region, "clientId": c.ClientID, "hasSecret": c.Secret != "",
		"hasWebhook": c.Webhook != "", "discordOn": c.DiscordOn, "minPercent": c.MinPercent, "artPercent": c.ArtPercent, "liquid": len(liquid), "minProfit": c.MinProfit,
		"auto": c.Auto, "either": c.Either, "fee": c.Fee, "reserve": c.Reserve, "days": c.Days, "minSales": c.MinSales,
		"off": append([]string{}, c.Off...), "gearRanks": append([]string{}, c.GearRanks...), "artRanks": append([]string{}, c.ArtRanks...), "banned": append([]string{}, c.Banned...), "paint": c.Paint, "sound": c.Sound, "fatOn": c.FatOn, "fatPercent": c.FatPercent, "fatProfit": c.FatProfit, "fatSound": c.FatSound, "paused": c.Paused, "background": c.Background, "copy": c.Copy,
		"appWindow": c.AppWindow || a.inWindow, "hasWindow": hasWindow(), "hasOverlay": a.over != nil, "sharpOn": c.SharpOn, "sharpTo": c.SharpTo, "sharpCost": c.SharpCost, "build": c.Build, "farmOn": c.FarmOn, "farm": append([]string{}, c.Farm...), "farmList": farmList, "stashOn": c.StashOn, "stashList": stashList, "farmPercent": c.FarmPercent, "overlay": c.Overlay, "overlayKey": c.OverlayKey, "overlayZoom": c.OverlayZoom, "overlayMoved": c.OverlayMoved, "overlayKeys": overlayKeys, "pickKey": pickKey(c.OverlayKey), "readMoney": c.ReadMoney, "lotsKnown": c.LotsAt[2] > 0, "overlayErr": ""}
	if a.over != nil {
		v.Config["overlayErr"] = a.over.problem()
	}
	return v
}

// arrange отмечает лоты, которые стоит взять на эти деньги, и ставит лучшие вперёд.
func (a *App) arrange(l []Deal, known bool, cash int64) {
	if known {
		var can []int
		var sub []Deal
		for i, d := range l {
			if d.Afford {
				can = append(can, i)
				sub = append(sub, d)
			}
		}
		for _, i := range pickPlan(sub, cash) {
			l[can[i]].Plan = true
		}
	}
	sort.SliceStable(l, func(i, j int) bool {
		if l[i].Plan != l[j].Plan {
			return l[i].Plan
		}
		if l[i].Afford != l[j].Afford {
			return l[i].Afford
		}
		if l[i].Fat != l[j].Fat {
			return l[i].Fat
		}
		return score(l[i]) > score(l[j])
	})
}

func (a *App) opts(s *itemState, now time.Time) quoteOpts {
	return quoteOpts{Now: now, Days: a.cfg.Days, Covered: s.covered, MinSales: a.cfg.MinSales}
}

func netOf(total int64, fee float64) int64 {
	return total - int64(float64(total)*fee/100+0.999999)
}

func (a *App) favView(f Fav, now time.Time) favView {
	v := favView{Fav: f}
	s := a.st[f.ID]
	if s == nil || s.scanned.IsZero() {
		return v
	}
	v.Scanned = true
	var sales, day []Sale
	for _, x := range s.sales {
		if !f.fits(x.V) {
			continue
		}
		if x.Time.Age(now) <= 24*time.Hour {
			day = append(day, x)
		} else {
			sales = append(sales, x)
		}
	}
	all := dropJunk(append(append([]Sale{}, day...), sales...))
	if len(all) > 0 {
		v.Market = int64(quantile(units(all), 0.5))
		v.PerDay = float64(len(all)) / clampF(s.covered, 1.0/24, 30)
	}
	if day, sales = dropJunk(day), dropJunk(sales); len(day) >= 5 && len(sales) >= 5 {
		was := quantile(units(sales), 0.5)
		v.Change = (quantile(units(day), 0.5) - was) / was * 100
	}
	best := 0.0
	for _, l := range s.lots {
		if l.Buyout > 0 && f.fits(l.V) && (best == 0 || l.Unit() < best) {
			best = l.Unit()
			v.Cheapest, v.CheapLot, v.CheapN = int64(l.Unit()), l.Buyout, int(l.Amount)
		}
	}
	if u, ok := favPrice(f, s, now); ok {
		v.Live = int64(u)
		v.HitUp = f.Above > 0 && v.Live >= f.Above
	}
	if uneven(f.ID) {
		q := int(usualQ(f, s))
		for _, p := range []int{0, 5, 10, 15} {
			if u, ok := favPrice(Fav{ID: f.ID, Q: q, P: p}, s, now); ok {
				v.Levels = append(v.Levels, level{p, int64(u)})
			}
		}
	}
	v.Hit = f.Below > 0 && best > 0 && best <= float64(f.Below)
	return v
}

// itemPage это страница одного предмета с графиком.
type itemPage struct {
	at    time.Time
	Sales []saleView `json:"sales"`
	Lots  []lotView  `json:"lots"`
	Total int        `json:"total"`
}

type saleView struct {
	T int64  `json:"t"`
	U int64  `json:"u"`
	N int    `json:"n"`
	Q int    `json:"q"`
	P int    `json:"p"`
	B string `json:"b"`
}

type lotView struct {
	Buy  int64  `json:"buy"`
	U    int64  `json:"u"`
	N    int    `json:"n"`
	Q    int    `json:"q"`
	P    int    `json:"p"`
	B    string `json:"b"`
	Ends int64  `json:"ends"`
	Name string `json:"name,omitempty"`
}

func (a *App) itemPage(ctx context.Context, id string) (*itemPage, error) {
	a.mu.Lock()
	m, gen := a.market, a.gen
	if p := a.itemTTL[id]; p != nil && time.Since(p.at) < 45*time.Second {
		a.mu.Unlock()
		return p, nil
	}
	a.mu.Unlock()
	lots, total, err := fetchLots(ctx, m, id, 3, 0)
	if err != nil {
		return nil, err
	}
	pages := 5
	if uneven(id) {
		pages = 10 // продажи делятся на качество и заточку, поэтому берём побольше
	}
	days := 30.0
	if inCases(id) {
		days = 90
	}
	sales, _, err := fetchSales(ctx, m, id, days, pages)
	if err != nil {
		return nil, err
	}
	p := &itemPage{at: time.Now(), Total: total, Sales: []saleView{}, Lots: []lotView{}}
	for _, s := range sales {
		p.Sales = append(p.Sales, saleView{int64(s.Time), int64(s.Unit()), int(s.Amount), int(s.V.Q), int(s.V.P), s.V.Bonus.String()})
	}
	for _, l := range lots {
		if l.Buyout > 0 {
			p.Lots = append(p.Lots, lotView{l.Buyout, int64(l.Unit()), int(l.Amount), int(l.V.Q), int(l.V.P), l.V.Bonus.String(), int64(l.End), l.V.Bonus.moduleName()})
		}
	}
	a.mu.Lock()
	if a.gen == gen {
		if len(a.itemTTL) > 50 {
			a.itemTTL = map[string]*itemPage{}
		}
		a.itemTTL[id] = p
	}
	a.mu.Unlock()
	return p, nil
}

type server struct {
	app   *App
	token string
	host  string
	open  func()

	mu   sync.Mutex
	tabs []*context.CancelFunc // вкладки на связи, от старых к новым
}

// ok пускает только наше окно: у него есть секретный пропуск в куке.
func (s *server) ok(r *http.Request) bool {
	if r.Host != s.host {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+s.host {
		return false
	}
	c, err := r.Cookie("baryga")
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.token)) == 1
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(400)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host == s.host && r.URL.Path == "/" && r.URL.Query().Get("k") != "" {
		if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("k")), []byte(s.token)) == 1 {
			http.SetCookie(w, &http.Cookie{Name: "baryga", Value: s.token, Path: "/", MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Referrer-Policy", "no-referrer")
			// Кука строгая, поэтому на главную переходим уже со своей страницы.
			w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Барыч</title><style>html{background:#1c4744}</style><script>location.replace("/"+location.hash)</script>`))
			return
		}
	}
	if !s.ok(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Барыч</title><style>html{background:#1c4744;color:#edf2ea;font:20px/1.5 sans-serif}body{max-width:34em;margin:18vh auto;padding:0 24px}</style>Эта вкладка осталась от прошлого раза. Закрой её и запусти Baryga.exe: откроется новая.`))
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		s.api(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
	if strings.HasPrefix(r.URL.Path, "/icons/") || strings.HasPrefix(r.URL.Path, "/fonts/") {
		w.Header().Set("Cache-Control", "max-age=86400")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	// Типы пишем сами: в Windows они берутся из реестра, а там бывает мусор.
	if t := mimeTypes[path.Ext(r.URL.Path)]; t != "" {
		w.Header().Set("Content-Type", t)
	}
	sub, _ := fs.Sub(uiFS, "ui")
	http.FileServerFS(sub).ServeHTTP(w, r)
}

// tabsMost это сколько вкладок держим на связи. Браузер открывает к одному адресу не
// больше шести соединений, и если вкладки займут их все, зависнут все сразу.
const tabsMost = 3

// join запоминает вкладку, а самую старую из лишних отпускает: она подключится снова.
func (s *server) join(ctx context.Context) (context.Context, func()) {
	ctx, stop := context.WithCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tabs = append(s.tabs, &stop)
	if len(s.tabs) > tabsMost {
		(*s.tabs[0])()
		s.tabs = slices.Clone(s.tabs[1:])
	}
	return ctx, func() {
		stop()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.tabs = slices.DeleteFunc(s.tabs, func(x *context.CancelFunc) bool { return x == &stop })
	}
}

func (s *server) events(w http.ResponseWriter, r *http.Request) {
	a := s.app
	ctx, leave := s.join(r.Context())
	defer leave()
	c := make(chan struct{}, 1)
	a.mu.Lock()
	a.subs[c], a.seenSub = true, true
	win := 0
	if r.URL.Query().Get("w") != "" {
		win = 1
		a.bump() // вкладка браузера увидит, что окно открылось, и закроется
	}
	a.windows += win
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.subs, c)
		a.windows -= win
		a.lastSub = time.Now()
		a.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	f, _ := w.(http.Flusher)
	w.Write([]byte("data: hi\n\n"))
	f.Flush()
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c:
			sleep(ctx, 700*time.Millisecond) // не чаще, чем глаз успевает
			select {
			case <-c:
			default:
			}
			if _, err := w.Write([]byte("data: new\n\n")); err != nil {
				return
			}
		case <-tick.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
		}
		f.Flush()
	}
}

// readPicture открывает картинку, которую вставили на страницу.
func readPicture(r io.Reader) (*image.RGBA, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, errors.New("Картинка слишком большая, вырежи только вещи")
	}
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("Не смог открыть картинку")
	}
	if c.Width > 8000 || c.Height > 5000 {
		return nil, errors.New("Картинка слишком большая, вырежи только вещи")
	}
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("Не смог открыть картинку")
	}
	out := image.NewRGBA(image.Rect(0, 0, c.Width, c.Height))
	draw.Draw(out, out.Rect, src, src.Bounds().Min, draw.Src)
	return out, nil
}

func (s *server) api(w http.ResponseWriter, r *http.Request) {
	a := s.app
	name := strings.TrimPrefix(r.URL.Path, "/api/")
	if r.Method == "GET" {
		switch name {
		case "state":
			reply(w, a.view())
		case "events":
			s.events(w, r)
		case "sound":
			w.Header().Set("Content-Type", "audio/wav")
			w.Write(fatSound(r.URL.Query().Get("name")))
		case "blurry":
			a.mu.Lock()
			b := a.blurry
			a.mu.Unlock()
			if len(b) == 0 {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(b)
		case "item":
			id := r.URL.Query().Get("id")
			if itemByID[id] == nil {
				fail(w, "Такого предмета нет")
				return
			}
			p, err := a.itemPage(urgent(r.Context()), id)
			if err != nil {
				fail(w, "Не получилось загрузить: "+err.Error())
				return
			}
			reply(w, p)
		case "patches":
			reply(w, a.patchesView(time.Now()))
		case "prices":
			id := r.URL.Query().Get("id")
			if itemByID[id] == nil {
				fail(w, "Такого предмета нет")
				return
			}
			a.mu.Lock()
			p, idle := a.prices, a.cfg.Paused || a.rush || a.market.Demo()
			a.mu.Unlock()
			v := p.view(id, time.Now())
			v.Idle, v.Bands = idle, append(v.Bands, a.patchBands(id)...)
			reply(w, v)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if r.Method == "POST" && name == "worth" && r.Header.Get("Content-Type") == "image/png" {
		pic, err := readPicture(http.MaxBytesReader(w, r.Body, 40<<20))
		if err != nil {
			fail(w, err.Error())
			return
		}
		look := a.lookWorth()
		go func() {
			ctx, stop := context.WithTimeout(context.Background(), 3*time.Minute)
			defer stop()
			a.readAndPrice(ctx, look, pic, pic.Rect, 0)
		}()
		reply(w, map[string]string{"ok": ""})
		return
	}
	if r.Method != "POST" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "нельзя", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		ID, Key, Secret, ClientID, Region, Webhook string
		N, Price, Below, Above, Goal               int64
		Q, P                                       int
		On                                         bool
		Set                                        map[string]json.RawMessage
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		fail(w, "Не понял запрос")
		return
	}
	msg, err := "", error(nil)
	switch name {
	case "key":
		msg, err = a.setKey(r.Context(), strings.TrimSpace(in.ClientID), strings.TrimSpace(in.Secret), in.Region)
	case "webhook":
		msg, err = a.setWebhook(r.Context(), strings.TrimSpace(in.Webhook))
	case "config":
		err = a.setConfig(in.Set)
	case "balance":
		err = a.setBalance(in.Price)
	case "buy":
		msg, err = a.buy(in.Key)
	case "unbuy":
		err = a.unbuy(in.N)
	case "sell":
		msg, err = a.sell(in.N, in.Price)
	case "hide":
		a.mu.Lock()
		if in.On {
			a.hidden[in.Key] = true
		} else {
			delete(a.hidden, in.Key)
		}
		a.bump()
		a.mu.Unlock()
	case "check":
		if err = a.up.check(r.Context()); err == nil {
			if v := a.up.view(); v.Found != "" {
				msg = "Есть версия " + v.Found
			} else {
				msg = "У тебя самая новая версия"
			}
		}
	case "update":
		a.update()
	case "show":
		if a.page != nil {
			go a.page()
		}
	case "quit":
		defer a.stop("")
	case "own":
		msg, err = a.own(in.ID, in.Q, in.P, in.N, in.Price, in.Goal)
	case "cost":
		err = a.setCost(in.N, in.Price)
	case "unlist":
		err = a.takeDown(in.N)
	case "build":
		err = a.makeBuild()
	case "mail":
		err = a.takeMail()
	case "unsell":
		err = a.unsell(in.N)
	case "goal":
		err = a.setGoal(in.N, in.Goal)
	case "farmhide":
		a.hideFarm(in.On)
	case "ban":
		err = a.ban(in.ID, in.On)
	case "fav":
		err = a.setFav(in.ID, in.On, in.Q, in.P, in.Below, in.Above)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		fail(w, err.Error())
		return
	}
	reply(w, map[string]string{"ok": msg})
}
