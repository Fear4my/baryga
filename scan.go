package main

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"sort"
	"sync"
	"time"
)

// Обходчик аукциона. Предметов больше двух тысяч, а запросов в минуту
// мало, поэтому он сам решает, кого проверить следующим: сначала то,
// за чем ты следишь, потом лоты с выгодой, потом всё остальное.

type itemState struct {
	id       string
	scanned  time.Time
	histAt   time.Time
	sales    []Sale
	covered  float64
	lots     []Lot
	total    int
	perDay   float64
	busy     bool
	fails    int
	deals    []Deal
	cheapest int64
}

type App struct {
	mu       sync.Mutex
	dir      string
	apiURL   string
	cfg      *Config
	market   Market
	gen      int // меняется, когда переключается источник цен
	st       map[string]*itemState
	order    []string
	hidden   map[string]bool
	notified map[string]time.Time
	alerted  map[string]int64
	notes    []note
	fatal    error  // ключ не подходит
	netErr   string // последняя беда со связью
	netAt    time.Time
	lastID   string
	lastAt   time.Time
	started  time.Time
	fresh    int64 // счётчик новых сделок по карману, для звука
	hookErr  string
	version  int64
	subs     map[chan struct{}]bool
	seenSub  bool
	lastSub  time.Time
	lim      *limiter
	cancel   context.CancelFunc
	itemTTL  map[string]*itemPage
	up       updater
	over     overlayer   // окошко поверх игры, nil если его нет
	quit     chan string // сюда приходит просьба закрыться; непустая строка это что запустить вместо себя
}

func newApp(dir, apiURL string) *App {
	return &App{dir: dir, apiURL: apiURL, cfg: loadConfig(dir + "/config.json"), hidden: map[string]bool{},
		notified: map[string]time.Time{}, alerted: map[string]int64{}, subs: map[chan struct{}]bool{},
		lim: &limiter{budget: 190, window: time.Minute, spare: 20, gap: 350 * time.Millisecond}, itemTTL: map[string]*itemPage{}, lastSub: time.Now(), quit: make(chan string, 1)}
}

func (a *App) save() {
	if err := saveConfig(a.dir+"/config.json", a.cfg); err != nil {
		logf("не сохранились настройки: %v", err)
	}
}

func (a *App) wallet() *Wallet {
	k := a.cfg.Region
	if a.market == nil || a.market.Demo() {
		k = "demo"
	}
	w := a.cfg.Wallets[k]
	if w == nil {
		w = &Wallet{}
		if k == "demo" {
			w.Known, w.Balance = true, 2000000
			w.mark()
		}
		a.cfg.Wallets[k] = w
	}
	return w
}

// bump сообщает окну, что данные поменялись.
func (a *App) bump() {
	a.version++
	for c := range a.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// restart запускает обход заново: при старте и при смене ключа или региона.
func (a *App) restart() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
	}
	a.gen++
	if a.cfg.ClientID != "" && a.cfg.Secret != "" {
		a.market = newAPI(a.apiURL, a.cfg.Region, a.cfg.ClientID, a.cfg.Secret, a.lim)
	} else {
		a.market = newDemo(time.Now().UnixNano())
	}
	a.fatal, a.netErr, a.hookErr = nil, "", ""
	a.st, a.order = map[string]*itemState{}, nil
	a.hidden, a.notified, a.alerted = map[string]bool{}, map[string]time.Time{}, map[string]int64{}
	a.itemTTL, a.notes = map[string]*itemPage{}, nil
	a.started = time.Now()
	if m, ok := a.market.(*demoMarket); ok {
		for _, f := range a.cfg.Favs {
			m.ensure(f.ID)
		}
	}
	ids := a.market.Universe()
	if ids == nil {
		for _, it := range items {
			ids = append(ids, it.ID)
		}
	}
	a.order = append(a.order, ids...)
	rand.Shuffle(len(a.order), func(i, j int) { a.order[i], a.order[j] = a.order[j], a.order[i] })
	// Ходовое вперёд: на нём проще всего подняться с нуля.
	w := map[string]int{"supply": 0, "ammo": 0, "misc": 0, "art": 0, "weapon": 1, "bags": 1, "armor": 2, "attach": 2, "other": 3}
	sort.SliceStable(a.order, func(i, j int) bool { return w[catOf(a.order[i])] < w[catOf(a.order[j])] })
	for _, id := range a.order {
		a.st[id] = &itemState{id: id}
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	for i := 0; i < 4; i++ {
		go a.worker(ctx, a.gen)
	}
	go a.notifier(ctx, a.gen)
	a.wallet()
	a.bump()
}

func (a *App) isFav(id string) bool {
	for _, f := range a.cfg.Favs {
		if f.ID == id {
			return true
		}
	}
	return false
}

func (a *App) catOff(cat string) bool {
	for _, c := range a.cfg.Off {
		if c == cat {
			return true
		}
	}
	return false
}

// interval говорит, как часто предмет стоит проверять.
func (a *App) interval(s *itemState, fav bool, cash int64) time.Duration {
	var d time.Duration
	switch {
	case fav:
		return time.Minute
	case len(s.deals) > 0:
		return 2 * time.Minute
	case s.perDay > 20:
		d = 4 * time.Minute
	case s.perDay > 3:
		d = 10 * time.Minute
	case s.perDay > 0:
		d = 30 * time.Minute
	default:
		return 6 * time.Hour
	}
	if cash > 0 && s.cheapest > cash {
		d *= 3 // всё равно не по карману
	}
	return d
}

func (a *App) next() *itemState {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.Paused || a.fatal != nil {
		return nil
	}
	now := time.Now()
	favs := map[string]bool{}
	for _, f := range a.cfg.Favs {
		favs[f.ID] = true
	}
	cash := int64(0)
	if w := a.wallet(); w.Known {
		cash = a.spendable()
	}
	// Если аукцион отдаёт неполные данные, качество и заточка в них не видны.
	// Тогда артефакты, оружие и броню не трогаем, чтобы не соврать с ценой.
	part := a.partial()
	var best *itemState
	bestR := 1.0
	for _, id := range a.order {
		s := a.st[id]
		cat := catOf(id)
		if s.busy || (!favs[id] && a.catOff(cat)) || (part && (cat == "art" || cat == "weapon" || cat == "armor")) {
			continue
		}
		r := 1.5
		if s.scanned.IsZero() {
			if favs[id] {
				r = 100
			}
		} else {
			r = float64(now.Sub(s.scanned)) / float64(a.interval(s, favs[id], cash))
		}
		if r > bestR {
			best, bestR = s, r
		}
	}
	if best != nil {
		best.busy = true
	}
	return best
}

func (a *App) partial() bool {
	m, ok := a.market.(*apiMarket)
	return ok && m.Partial()
}

func (a *App) worker(ctx context.Context, gen int) {
	for ctx.Err() == nil {
		s := a.next()
		if s == nil {
			sleep(ctx, 400*time.Millisecond)
			continue
		}
		err := a.scan(ctx, s, gen)
		a.mu.Lock()
		s.busy = false
		if a.gen != gen {
			a.mu.Unlock()
			return
		}
		var wait time.Duration
		switch {
		case err == nil:
			s.fails, a.netErr = 0, ""
		case errors.Is(err, errKey) || errors.Is(err, errAccess):
			a.fatal = err
			a.bump()
		case ctx.Err() != nil:
		default:
			s.fails++
			s.scanned = time.Now()
			a.netErr, a.netAt = err.Error(), time.Now()
			wait = 5 * time.Second
			a.bump()
		}
		a.mu.Unlock()
		if wait > 0 {
			sleep(ctx, wait)
		}
	}
}

func fetchLots(ctx context.Context, m Market, id string, pages int) ([]Lot, int, error) {
	var all []Lot
	total := 0
	for p := 0; p < pages; p++ {
		l, t, err := m.Lots(ctx, id, len(all))
		if err != nil {
			return nil, 0, err
		}
		all, total = append(all, l...), t
		if len(l) <= defaultPage || len(all) >= total {
			break
		}
	}
	return all, total, nil
}

// fetchSales читает историю, пока не наберёт нужное число дней.
func fetchSales(ctx context.Context, m Market, id string, days float64, pages int) ([]Sale, float64, error) {
	var all []Sale
	now := time.Now()
	cut := now.Add(-time.Duration(days * 24 * float64(time.Hour)))
	covered := days
	for p := 0; p < pages; p++ {
		s, total, err := m.History(ctx, id, len(all))
		if err != nil {
			return nil, 0, err
		}
		all = append(all, s...)
		if len(s) == 0 || len(all) >= total {
			return all, covered, nil
		}
		oldest := now
		for _, x := range s {
			if x.Time.Before(oldest) {
				oldest = time.UnixMilli(int64(x.Time))
			}
		}
		if oldest.Before(cut) {
			return all, covered, nil
		}
		covered = now.Sub(oldest).Hours() / 24
		if len(s) <= defaultPage {
			break // больше этот адрес не отдаёт
		}
	}
	return all, covered, nil
}

func (a *App) scan(ctx context.Context, s *itemState, gen int) error {
	a.mu.Lock()
	m, days, fee, minSales := a.market, a.cfg.Days, a.cfg.Fee, a.cfg.MinSales
	fav := a.isFav(s.id)
	sales, covered, histAt := s.sales, s.covered, s.histAt
	hot := len(s.deals) > 0
	a.mu.Unlock()

	lp, hp, histTTL := 2, 2, time.Hour
	if fav || hot {
		lp, hp, histTTL = 4, 4, 10*time.Minute
	}
	lots, total, err := fetchLots(ctx, m, s.id, lp)
	if errors.Is(err, errNoItem) {
		a.mu.Lock()
		s.scanned, s.lots, s.deals = time.Now(), nil, nil
		a.mu.Unlock()
		return nil
	}
	if err != nil {
		return err
	}
	if time.Since(histAt) > histTTL && (total > 0 || fav || histAt.IsZero()) {
		if sales, covered, err = fetchSales(ctx, m, s.id, days, hp); err != nil {
			return err
		}
		cut := time.Now().Add(-time.Duration(days * 24 * float64(time.Hour)))
		n := 0
		for _, x := range sales {
			if x.Time.After(cut) {
				sales[n] = x
				n++
			}
		}
		sales, histAt = append([]Sale(nil), sales[:n]...), time.Now()
	}
	now := time.Now()
	deals := findDeals(s.id, lots, sales, quoteOpts{Now: now, Days: days, Covered: covered, MinSales: minSales}, fee)
	cheapest := int64(0)
	for _, l := range lots {
		if l.Buyout > 0 && (cheapest == 0 || l.Buyout < cheapest) {
			cheapest = l.Buyout
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gen != gen {
		return nil
	}
	old := map[string]int64{}
	for _, d := range s.deals {
		old[d.Key] = d.Found
	}
	first := s.scanned.IsZero()
	for i := range deals {
		if t := old[deals[i].Key]; t != 0 {
			deals[i].Found = t
		} else {
			deals[i].Found = now.UnixMilli()
		}
	}
	s.lots, s.total, s.sales, s.covered, s.histAt = lots, total, sales, covered, histAt
	s.deals, s.scanned, s.cheapest = deals, now, cheapest
	s.perDay = float64(len(sales)) / math.Max(covered, 1.0/24)
	a.lastID, a.lastAt = s.id, now
	a.announce(s, old, first)
	a.bump()
	return nil
}

// announce решает, о чём пикнуть и что отправить в Дискорд.
func (a *App) announce(s *itemState, old map[string]int64, first bool) {
	w := a.wallet()
	cash := a.spendable()
	for i := range s.deals {
		d := s.deals[i]
		if _, was := old[d.Key]; was || a.hidden[d.Key] || !a.passes(d) || (w.Known && d.Buy > cash) {
			continue
		}
		if _, was := a.notified[d.Key]; was {
			continue
		}
		a.notified[d.Key] = time.Now()
		a.fresh++
		a.notes = append(a.notes, note{deal: &d})
	}
	for _, f := range a.cfg.Favs {
		if f.ID != s.id || f.Below <= 0 {
			continue
		}
		var best *Lot
		for i, l := range s.lots {
			if l.Buyout > 0 && (f.Q < 0 || int(l.V.Q) == f.Q) && l.Unit() <= float64(f.Below) && (best == nil || l.Unit() < best.Unit()) {
				best = &s.lots[i]
			}
		}
		if best == nil {
			delete(a.alerted, f.ID)
			continue
		}
		if prev := a.alerted[f.ID]; prev == 0 || int64(best.Unit()) < prev {
			a.alerted[f.ID] = int64(best.Unit())
			a.fresh++
			a.notes = append(a.notes, note{id: f.ID, v: best.V,
				watch: "Подешевело до " + money(int64(best.Unit())) + " за штуку, лот целиком " + money(best.Buyout)})
		}
	}
}

func (a *App) minProfit() int64 {
	if a.cfg.Auto {
		w := a.wallet()
		return autoMinProfit(a.spendable(), w.Known)
	}
	return a.cfg.MinProfit
}

func (a *App) passes(d Deal) bool {
	pct, abs := d.Percent >= a.cfg.MinPercent, d.Profit >= a.minProfit()
	if a.cfg.Either {
		return pct || abs
	}
	return pct && abs
}

// spendable это деньги минус запас на взнос за выставление.
func (a *App) spendable() int64 {
	w := a.wallet()
	return int64(float64(w.Balance) * (100 - a.cfg.Reserve) / 100)
}

// notifier раз в 15 секунд отправляет накопленное в Дискорд одним сообщением.
func (a *App) notifier(ctx context.Context, gen int) {
	for {
		sleep(ctx, 15*time.Second)
		if ctx.Err() != nil {
			return
		}
		a.mu.Lock()
		if a.gen != gen {
			a.mu.Unlock()
			return
		}
		notes := a.notes
		a.notes = nil
		for k, t := range a.notified {
			if time.Since(t) > 49*time.Hour {
				delete(a.notified, k)
			}
		}
		hook, on := a.cfg.Webhook, a.cfg.DiscordOn && !a.market.Demo()
		a.mu.Unlock()
		if len(notes) == 0 || hook == "" || !on {
			continue
		}
		sort.SliceStable(notes, func(i, j int) bool {
			if (notes[i].deal == nil) != (notes[j].deal == nil) {
				return notes[i].deal == nil
			}
			return notes[i].deal != nil && notes[i].deal.Profit > notes[j].deal.Profit
		})
		text, more := "", 0
		if len(notes) > 5 {
			more = len(notes) - 5
			notes = notes[:5]
		}
		var es []card
		for _, n := range notes {
			if n.deal != nil {
				es = append(es, dealEmbed(*n.deal))
				continue
			}
			e := card{"title": fullName(n.id, n.v, 1), "description": n.watch, "color": 0x5AA2E8}
			if u := iconURL(n.id); u != "" {
				e["thumbnail"] = card{"url": u}
			}
			es = append(es, e)
		}
		if more > 0 {
			text = "И ещё " + itoa(int64(more)) + " в программе"
		}
		err := sendDiscord(ctx, hook, text, es)
		a.mu.Lock()
		if err != nil {
			a.hookErr = err.Error()
		} else {
			a.hookErr = ""
		}
		a.mu.Unlock()
	}
}
