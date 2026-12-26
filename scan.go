package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"slices"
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
	hold     time.Time // до какого времени не спрашивать: приходит не та страница
	deals    []Deal
	sharps   []Deal // что выгодно заточить
	deep     []Sale // продажи за две недели, если они нужны
	deepAt   time.Time
	deepCov  float64
	farm     farmPrice
	crate    casePrice    // если вещь из кейса
	stock    map[kind]int // сколько каких лотов стоит, если артефакт
	cheapest int64
	lucky    bool       // в прошлый запуск тут были выгодные лоты
	never    bool       // ни лотов, ни продаж: на аукцион его не выставить
	picks    []Deal     // выгодные лоты на артефакты, которые берут
	past     []pastDeal // недавно пропавшие лоты: вдруг их купил ты
}

// pastDeal это лот, который Барыч показывал, а потом он пропал с аукциона.
type pastDeal struct {
	Deal
	at time.Time // когда заметили пропажу
}

// pastLife говорит, сколько помнить пропавший лот. Часа хватит, чтобы
// вернуться из игры и нажать «Купил».
const pastLife = time.Hour

// offers это все лоты предмета, о которых шла речь: и живые, и недавно пропавшие.
func (s *itemState) offers() []Deal {
	out := slices.Concat(s.deals, s.sharps, s.picks)
	for _, p := range s.past {
		out = append(out, p.Deal)
	}
	return out
}

// remember откладывает лоты, которые были до проверки, а теперь пропали.
func (s *itemState) remember(was []Deal, now time.Time) {
	known := map[string]bool{}
	for _, d := range slices.Concat(s.deals, s.sharps, s.picks) {
		known[d.Key] = true
	}
	s.past = slices.DeleteFunc(s.past, func(p pastDeal) bool { return known[p.Key] || now.Sub(p.at) > pastLife })
	for _, p := range s.past {
		known[p.Key] = true
	}
	for _, d := range was {
		if !known[d.Key] {
			known[d.Key] = true
			s.past = append(s.past, pastDeal{d, now})
		}
	}
}

type App struct {
	mu         sync.Mutex
	dir        string
	apiURL     string
	cfg        *Config
	market     Market
	gen        int // меняется, когда переключается источник цен
	st         map[string]*itemState
	order      []string
	hidden     map[string]bool
	notified   map[string]time.Time
	alerted    map[string]int64
	notes      []note
	alerts     []alert // последние важные сообщения: их видно на странице и поверх игры
	alertSeq   int64
	fatal      error  // ключ не подходит
	netErr     string // последняя беда со связью
	netAt      time.Time
	lastID     string
	lastAt     time.Time
	started    time.Time
	region     string // чей аукцион сейчас смотрим
	saving     sync.Mutex
	alive      time.Time // когда последний раз видели хоть чей-то лот
	fresh      int64     // счётчик новых сделок по карману, для звука
	fats       int64     // счётчик жирных лотов, у них звук свой
	hookErr    string
	version    int64
	subs       map[chan struct{}]bool
	seenSub    bool
	lastSub    time.Time
	lim        *limiter
	cancel     context.CancelFunc
	itemTTL    map[string]*itemPage
	blurry     []byte // картинка строки с деньгами, которую не разобрали; живёт только в памяти
	blurryAt   int64
	blurryLots int    // если картинка не о деньгах, а о лотах: сколько строк не разобрали
	drops      []drop // сколько и когда ушло со счёта, по данным с экрана
	gains      []drop // то же, но пришло: по этому видно, что почту забрали
	up         updater
	lotsMu     sync.Mutex
	lotShift   time.Duration // насколько часы компьютера расходятся с аукционом
	over       overlayer     // окошко поверх игры, nil если его нет
	page       func()        // открывает страницу: вкладкой или отдельным окном
	inWindow   bool          // отдельное окно попросили при запуске
	windows    int           // сколько отдельных окон сейчас на связи
	worth      *worthView    // что обвели на экране, чтобы узнать цену
	build      *buildView    // последняя подобранная сборка
	shelves    map[string]rack
	prices     *archive        // цены по дням за много месяцев
	patches    []patchNote     // патчноуты, от новых к старым
	patched    map[string]bool // что в них меняли: историю этих вещей читаем, даже если сделки по ним выключены
	patchSeen  *patchView      // готовая вкладка «Патчноуты», считать её долго
	patchAt    time.Time
	pastStop   time.Time   // до какого времени прошлое не читать: аукциону плохо
	rush       bool        // после запуска ещё не всё осмотрели
	quit       chan string // сюда приходит просьба закрыться; непустая строка это что запустить вместо себя
}

func newApp(dir, apiURL string) *App {
	a := &App{dir: dir, apiURL: apiURL, cfg: loadConfig(dir + "/config.json"), hidden: map[string]bool{},
		notified: map[string]time.Time{}, alerted: map[string]int64{}, subs: map[chan struct{}]bool{},
		lim: &limiter{budget: 190, window: time.Minute, spare: 10, gap: 325 * time.Millisecond}, itemTTL: map[string]*itemPage{}, shelves: map[string]rack{}, lastSub: time.Now(), quit: make(chan string, 1)}
	a.lotShift = time.Duration(a.cfg.Shift) * time.Millisecond
	return a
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
	a.shelves, a.build = map[string]rack{}, nil // другой аукцион, другие лоты
	a.drops, a.gains = nil, nil                 // в другом регионе и деньги другие
	if a.cfg.ClientID != "" && a.cfg.Secret != "" {
		m := newAPI(a.apiURL, a.cfg.Region, a.cfg.ClientID, a.cfg.Secret, a.lim)
		a.market = m
		a.turnPrices(pricesPath(a.dir, a.cfg.Region), a.cfg.Region)
		m.onSales = a.keepSales(a.prices)
	} else {
		m := newDemo(time.Now().UnixNano())
		a.market = m
		a.turnPrices("", "demo")
		m.onSales = a.keepSales(a.prices)
	}
	a.rush, a.pastStop = true, time.Time{}
	a.fatal, a.netErr, a.hookErr = nil, "", ""
	a.learn()
	a.st, a.order = map[string]*itemState{}, nil
	a.hidden, a.notified, a.alerted = map[string]bool{}, map[string]time.Time{}, map[string]int64{}
	a.itemTTL, a.notes = map[string]*itemPage{}, nil
	a.started, a.region = time.Now(), a.cfg.Region
	if m, ok := a.market.(*demoMarket); ok {
		for _, f := range a.cfg.Favs {
			m.ensure(f.ID)
		}
		for id := range a.held() {
			m.ensure(id)
		}
		for _, id := range slices.Concat(farmList, stashList) {
			m.ensure(id)
		}
		caseOnce.Do(loadCases)
		for _, c := range caseItems {
			m.ensure(c.id)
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
	if !a.market.Demo() {
		a.loadCache()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	for i := 0; i < squads*len(squad); i++ {
		who := squad[i%len(squad)]
		if i >= len(squad) {
			who |= helper // своим делом с самого начала занята только первая четвёрка
		}
		go a.worker(ctx, a.gen, who)
	}
	go a.notifier(ctx, a.gen)
	if !a.market.Demo() {
		go a.historian(ctx, a.gen)
	}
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

// held это предметы, которые уже куплены и ждут продажи.
func (a *App) held() map[string]bool {
	out := map[string]bool{}
	for _, p := range a.wallet().Purchases {
		if p.SoldAt == 0 {
			out[p.ID] = true
		}
	}
	return out
}

func (a *App) banned(id string) bool { return slices.Contains(a.cfg.Banned, id) }

// skip говорит, что предмет не нужен совсем. Такие и не проверяем:
// остальным достаётся больше запросов.
func (a *App) skip(id string) bool {
	cat := catOf(id)
	if id == moduleID { // модули бывают любого цвета, их отсеет chosen
		return a.catOff(cat) || a.banned(id) || len(a.cfg.GearRanks) == 0
	}
	return a.catOff(cat) || a.banned(id) || (isGear(cat) && !slices.Contains(a.cfg.GearRanks, rankName(id, -1)))
}

// wanted решает, показывать ли сделку. За чем человек следит сам,
// то фильтры по категориям и редкости не прячут.
func (a *App) wanted(d Deal) bool { return a.passes(d) && a.chosen(d) }

// chosen это то же самое, но без оглядки на прибыль.
func (a *App) chosen(d Deal) bool {
	if a.banned(d.ID) {
		return false
	}
	if a.isFav(d.ID) {
		return true
	}
	if d.ID == moduleID && !slices.Contains(a.cfg.GearRanks, rankName(d.ID, d.Q)) {
		return false
	}
	return !a.skip(d.ID) && (catOf(d.ID) != "art" || slices.Contains(a.cfg.ArtRanks, rankName(d.ID, d.Q)))
}

// shows говорит, что у предмета есть лот, который попадёт на страницу. Прибыль
// в один процент никто не увидит, и проверять ради неё каждые две минуты незачем.
func (a *App) shows(s *itemState) bool {
	return slices.ContainsFunc(s.deals, func(d Deal) bool { return d.Percent >= a.cfg.MinPercent || a.passes(d) }) ||
		slices.ContainsFunc(s.picks, func(d Deal) bool { return a.goodPick(s, d) })
}

const dealSales = 5 * time.Minute // продажи старше этого для совета не годятся: цена могла упасть

// worthy говорит, что среди этих сделок есть такие, которые увидят на странице.
func (a *App) worthy(deals []Deal) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.ContainsFunc(deals, func(d Deal) bool { return d.Percent >= a.cfg.MinPercent || a.passes(d) })
}

// interval говорит, как часто предмет стоит проверять.
func (a *App) interval(s *itemState, fav bool, cash int64) time.Duration {
	var d time.Duration
	switch {
	case fav:
		return time.Minute
	case a.shows(s) || s.lucky:
		return 2 * time.Minute
	case s.perDay > 20:
		d = 4 * time.Minute
	case s.perDay > 3:
		d = 10 * time.Minute
	case s.perDay > 0:
		d = 30 * time.Minute
	case s.never:
		return 7 * 24 * time.Hour // вдруг после обновления игры начнут продавать
	case s.histAt.IsZero() && s.total > 0:
		d = 10 * time.Minute // лоты видели, а продажи ещё нет
	case s.histAt.IsZero():
		return time.Hour // никто не продавал, а бывают ли продажи, не спрашивали
	default:
		return 12 * time.Hour
	}
	if cash > 0 && s.cheapest > cash {
		d *= 3 // всё равно не по карману
	}
	return d
}

// job это чем занят работник.
type job int

const (
	watcher job = iota // берёт то, чему сильнее всего пора: следит за найденным
	scout              // разведчик: сначала то, чего в этот запуск ещё не видели
	digger             // копатель: читает длинную историю для вкладок

	// helper это пометка к работе: пока Барыч не осмотрел всё, что должен после
	// запуска, такой работник бросает своё дело и помогает разведчикам.
	// Лучше немного подождать и увидеть весь аукцион, чем долго смотреть на его кусок.
	helper job = 4
)

// squad это четвёрка работников. Без разведчиков круг не кончается: найденное
// надо перепроверять каждые пару минут, и на новые предметы запросов не остаётся.
var squad = []job{digger, scout, scout, watcher}

// squads это сколько таких четвёрок. Сервер аукциона бывает медленным и отвечает
// по восемь секунд, поэтому ждём много ответов сразу. Лишних запросов от этого
// нет: сколько их в минуту, решает limiter.
const squads = 8

// next выбирает, кого проверить следующим. Копатель читает длинную историю для
// «Фарма», «Кейсов» и «Ликвида»: так вкладки заполняются, но сделкам не
// мешают. dig значит «читай длинную».
func (a *App) next(who job) (best *itemState, dig bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg.Paused || a.fatal != nil {
		return nil, false
	}
	now := time.Now()
	favs := a.held() // купленное проверяем так же часто, как избранное
	for _, f := range a.cfg.Favs {
		favs[f.ID] = true
	}
	tabs := map[string]bool{} // то, что видно на вкладках
	for _, id := range slices.Concat(farmList, stashList) {
		tabs[id] = a.farmed(id)
	}
	caseOnce.Do(loadCases)
	for _, c := range caseItems {
		tabs[c.id] = !a.banned(c.id)
	}
	cash := int64(0)
	if w := a.wallet(); w.Known {
		cash = a.spendable()
	}
	// Если аукцион отдаёт неполные данные, качество и заточка в них не видны.
	// Тогда артефакты, оружие и броню не трогаем, чтобы не соврать с ценой.
	part := a.partial()
	var hole, unseen, own *itemState
	rush := false                         // после запуска ещё не всё осмотрели
	bestR, holeR, unseenR := .3, 0.0, 0.0 // пока есть свободные запросы, проверяем и чуть раньше срока
	ownR := .99                           // а избранное и купленное точно в срок
	hunt := a.hunts()
	if hunt {
		bestR = ownR
	}
	for _, id := range a.order {
		s := a.st[id]
		if hunt && !favs[id] {
			continue // человек ждёт сборку, остальной аукцион подождёт
		}
		if s.busy || now.Before(s.hold) || (!favs[id] && !tabs[id] && a.skip(id)) || (part && uneven(id)) {
			continue
		}
		if !hunt && a.wantsDeep(id) && now.Sub(s.deepAt) > deepTTL && (s.fails == 0 || now.Sub(s.scanned) > 10*time.Minute) {
			// Сначала то, чего ещё нет совсем, и сначала короткие вкладки.
			r := 1.0
			if s.deepAt.IsZero() {
				r = 3
			}
			if tabs[id] {
				r++
			}
			if r > holeR {
				hole, holeR = s, r
			}
		}
		r, isNew := 2.5, s.scanned.IsZero()
		again := false // помним с прошлого запуска, пора освежить
		if isNew {
			rush = true
			// Первый круг: сначала то, что продаётся чаще и где уже находились сделки.
			// Богатому интереснее дорогие вещи, остальным мелочь, которая уходит быстро.
			if c := catOf(id); (cash > 20_000_000) == (c == "art" || c == "weapon" || c == "armor") {
				r += .4
			}
			r += math.Min(s.perDay, 60) / 20
			if s.lucky {
				r += 4
			}
			if it := itemByID[id]; it != nil && it.Odd != 0 && s.perDay == 0 {
				r = 2.2 // мебель и подобное в самом конце
			}
			if favs[id] {
				r = 100
			}
		} else if s.mute() && !favs[id] && !tabs[id] {
			r, isNew = 2, true // сразу после первого круга выясняем, продают ли его вообще
		} else {
			every := a.interval(s, favs[id], cash)
			if tabs[id] {
				every = min(every, 10*time.Minute)
			}
			r = float64(now.Sub(s.scanned)) / float64(every)
			if s.never && !favs[id] {
				r = min(r, 1.2)
			}
			again = r >= 1 && !s.never && s.scanned.Before(a.started)
			rush = rush || again
		}
		if r > bestR {
			best, bestR = s, r
		}
		if favs[id] && r > ownR {
			own, ownR = s, r
		}
		// Разведчики сначала идут к избранному и купленному и туда, где сделки были
		// в прошлый запуск, потом к новому, а потом освежают остальное знакомое.
		if again && !s.lucky && !favs[id] {
			r = 2.2 + .3*r/(r+50)
		}
		if (isNew || again) && r > unseenR {
			unseen, unseenR = s, r
		}
	}
	if hunt {
		rush = a.rush // смотрели не на всё, судить рано
	}
	a.rush = rush
	guard := who&^helper == watcher
	if rush && who&helper != 0 {
		who = scout
	}
	who &^= helper
	if who == scout && unseen != nil {
		best = unseen
	}
	if guard && own != nil {
		best = own // свои лоты сторожа проверяют в срок, даже пока идёт первый круг
	}
	if hole != nil && (who == digger || best == nil) {
		best, dig = hole, true
	}
	if best != nil {
		best.busy = true
	}
	return
}

func (a *App) partial() bool {
	m, ok := a.market.(*apiMarket)
	return ok && m.Partial()
}

func (a *App) worker(ctx context.Context, gen int, who job) {
	for ctx.Err() == nil {
		s, dig := a.next(who)
		if s == nil {
			sleep(ctx, time.Second+time.Duration(rand.Int63n(int64(2*time.Second)))) // вразнобой, чтобы не толпиться
			continue
		}
		err := a.scan(ctx, s, gen, dig)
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
		case errors.Is(err, errPage):
			s.hold = time.Now().Add(fillTTL) // подождём, пока хранилище забудет чужую страницу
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

// fetchLots берёт столько страниц, сколько просят, но идёт дальше, пока не
// дойдёт до цены upTo: лоты приходят от дешёвых к дорогим.
func fetchLots(ctx context.Context, m Market, id string, pages int, upTo int64) ([]Lot, int, error) {
	var all []Lot
	total := 0
	for p := 0; p < pages || (upTo > 0 && p < 10 && !covers(all, total, upTo)); p++ {
		l, t, err := turn(all, func() ([]Lot, int, error) { return m.Lots(ctx, id, len(all)) })
		if err != nil {
			return nil, 0, err
		}
		if p > 0 && len(l) == 0 {
			break
		}
		all, total = append(all, l...), t
		if len(l) <= defaultPage || len(all) >= total {
			break
		}
	}
	return all, total, nil
}

// promising говорит, может ли тут вообще быть сделка, если смотреть на одни
// лоты. Продать дороже соседних лотов не выйдет (так считает и quoteLot),
// поэтому дешёвый лот видно сразу, без истории продаж.
func (a *App) promising(lots []Lot) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, l := range lots {
		if l.Buyout <= 0 || l.Amount <= 0 {
			continue
		}
		var others []float64
		for j, o := range lots {
			if i != j && o.Buyout > 0 && o.Amount > 0 && o.V.like(l.V) && samePack(o.Amount, l.Amount) {
				others = append(others, o.Unit())
			}
		}
		top := ceiling(l, i, lots)
		if len(others) > 0 {
			sort.Float64s(others)
			top = math.Min(top, quantile(others, .25))
		}
		if math.IsInf(top, 1) {
			return true // сравнить не с чем, нужны продажи
		}
		d := makeDeal("", l, Quote{Sell: top, PerDay: 1}, a.cfg.Fee)
		if d.Profit > 0 && (d.Percent >= a.cfg.MinPercent || a.passes(d)) {
			return true
		}
	}
	return false
}

// fetchSales читает историю, пока не наберёт нужное число дней. Если первую
// страницу только что прочитали, её передают в head, чтобы не качать второй раз.
func fetchSales(ctx context.Context, m Market, id string, days float64, pages int, head ...Sale) ([]Sale, float64, error) {
	all := head
	now := time.Now()
	cut := now.Add(-time.Duration(days * 24 * float64(time.Hour)))
	covered := days
	for p := min(len(head), 1); p < pages; p++ {
		s, total, err := turn(all, func() ([]Sale, int, error) { return m.History(ctx, id, len(all)) })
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

// mute это предмет без единого лота, про который ещё не знаем, продавали ли его
// хоть раз.
func (s *itemState) mute() bool {
	return !s.never && s.total == 0 && s.histAt.IsZero() && !s.scanned.IsZero()
}

// probe выясняет одним запросом, бывают ли у предмета продажи. В базе игры не
// написано, что можно выставить на аукцион, а что нет: «Инвертор» помечен так
// же, как вещи, которые продаются. Зато это видно по самому аукциону.
func (a *App) probe(ctx context.Context, m Market, s *itemState, gen int) error {
	_, total, err := m.History(ctx, s.id, 0)
	if err != nil && !errors.Is(err, errNoItem) {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gen == gen {
		if total == 0 && time.Since(a.alive) > 15*time.Minute {
			// Давно не видели вообще ни одного лота. Похоже, барахлит сам
			// аукцион, а решение тут на неделю, поэтому посмотрим ещё раз позже.
			s.scanned = time.Time{}
			return nil
		}
		s.histAt, s.never = time.Now(), total == 0
		a.lastAt = s.histAt
		a.bump()
	}
	return nil
}

func (a *App) scan(ctx context.Context, s *itemState, gen int, dig bool) error {
	a.mu.Lock()
	m, days, fee, minSales := a.market, a.cfg.Days, a.cfg.Fee, a.cfg.MinSales
	held, rise := a.held()[s.id], false
	fav := a.isFav(s.id) || held
	for _, f := range a.cfg.Favs {
		rise = rise || (f.ID == s.id && f.Above > 0)
	}
	sales, covered, histAt := s.sales, s.covered, s.histAt
	hot := a.shows(s)
	farm := a.farmed(s.id)
	if s.mute() && !fav && !farm && !dig && !inCases(s.id) {
		a.mu.Unlock()
		return a.probe(ctx, m, s, gen)
	}
	// Первый взгляд дешёвый: лоты и одна страница продаж. А если помним продажи
	// с прошлого запуска, то и вовсе одни лоты.
	look := s.scanned.Before(a.started) && !fav && !farm && !dig
	glance := look && !histAt.IsZero() && time.Since(histAt) < daySales
	deep, deepAt, deepCov := s.deep, s.deepAt, s.deepCov
	upTo, gone := int64(0), false
	for _, p := range a.listed(s.id) {
		upTo = max(upTo, p.List) // свой лот надо увидеть обязательно
		gone = gone || p.Gone > 0
	}
	a.mu.Unlock()

	if held {
		ctx = dear(ctx)
	}
	// Одной страницы хватает: там двести самых дешёвых лотов и двести последних продаж.
	lp, hp, histTTL := 1, 1, time.Hour
	if fav || hot || farm {
		histTTL = 10 * time.Minute
	}
	if held || rise {
		histTTL = 3 * time.Minute // взлёт видно по свежим продажам, поэтому перечитываем их чаще
	}
	if gone {
		hp = 10 // твой лот пропал: его могли купить, пока Барыч был выключен, ищем глубже
	}
	art := catOf(s.id) == "art"
	if dig && art {
		lp = 10 // заточенные стоят дороже всех и лежат в самом конце, а посчитать надо и их
	}
	lots, total, err := fetchLots(ctx, m, s.id, lp, upTo)
	if errors.Is(err, errNoItem) {
		a.mu.Lock()
		was := s.deals
		s.scanned, s.lots, s.deals, s.total, s.lucky = time.Now(), nil, nil, 0, false
		s.remember(was, s.scanned)
		if dig {
			s.deepAt = s.scanned // иначе копатель спрашивал бы его снова и снова
		}
		a.mu.Unlock()
		return nil
	}
	if err != nil {
		return err
	}
	recent := func(all []Sale) (out []Sale) {
		cut := time.Now().Add(-time.Duration(days * 24 * float64(time.Hour)))
		for _, x := range all {
			if x.Time.After(cut) {
				out = append(out, x)
			}
		}
		return slices.Clip(out)
	}
	if dig {
		if deep, deepCov, err = fetchDeep(ctx, m, s.id, farm); err != nil {
			return err
		}
		deep, deepAt = slices.Clip(deep), time.Now()
		if !farm { // страницы шли подряд, значит, свежие продажи уже прочитаны
			sales, covered, histAt = recent(deep), math.Min(deepCov, days), deepAt
		}
	}
	var head []Sale // первая страница продаж, если пока прочитали только её
	reread := func() error {
		all, c, err := fetchSales(ctx, m, s.id, days, hp, head...)
		if err == nil {
			sales, covered, histAt = recent(all), c, time.Now()
			if hp == 1 && len(all) > defaultPage {
				head = all
			}
		}
		return err
	}
	if len(lots) > 0 && !fav && !farm && !art && !a.promising(lots) {
		// Дороже соседних лотов всё равно не продать, а дешевле их тут ничего нет.
		// Значит, и продажи смотреть незачем.
		glance = glance || look
		if !histAt.IsZero() {
			histTTL = oldSales
		}
	}
	thin := glance && time.Since(histAt) > histTTL // продажи неполные или старые
	if time.Since(histAt) > histTTL && (total > 0 || fav || farm) && !glance {
		full := hp
		if look {
			hp = 1
		}
		if err := reread(); err != nil {
			return err
		}
		thin, hp = look && covered < days && full > 1, full
	}
	now := time.Now()
	a.mu.Lock()
	mine := a.listed(s.id)
	a.mu.Unlock()
	whole := lots
	lots, seen := splitMine(mine, lots)
	find := func() []Deal {
		return findDeals(s.id, lots, sales, quoteOpts{Now: now, Days: days, Covered: covered, MinSales: minSales}, fee)
	}
	deals := find()
	if len(deals) > 0 && (thin || (now.Sub(histAt) > dealSales && a.worthy(deals))) {
		// Прежде чем советовать, сверяемся со свежими и полными продажами.
		if err := reread(); err != nil {
			return err
		}
		deals, thin = find(), false
	}
	if thin && !glance && !histAt.IsZero() {
		histAt = now.Add(-histTTL) // в следующий раз прочитаем как следует
	}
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
	was := slices.Concat(s.deals, s.sharps, s.picks)
	s.lots, s.total, s.sales, s.covered, s.histAt = lots, total, sales, covered, histAt
	s.deals, s.scanned, s.cheapest = deals, now, cheapest
	s.never, s.lucky = s.never && total == 0, false
	s.deep, s.deepAt, s.deepCov = deep, deepAt, deepCov
	if art && !deepAt.IsZero() {
		if len(whole) >= total {
			s.stock = countLots(whole)
		}
	}
	a.sharpen(s, now)
	if s.picks = nil; art && !deepAt.IsZero() {
		s.picks = artPicks(s.id, lots, s.deals, s.long(), s.stock, deepCov+now.Sub(deepAt).Hours()/24, minSales, fee, now)
		for i := range s.picks {
			if s.picks[i].Found == 0 {
				s.picks[i].Found = now.UnixMilli()
			}
		}
	}
	s.remember(was, now)
	if farm {
		s.farm = farmOf(s.id, lots, s.long(), now)
	}
	if inCases(s.id) && !s.deepAt.IsZero() {
		s.crate = caseOf(s.id, lots, s.long(), a.pastOf(s.id), now)
	}
	s.perDay = float64(len(sales)) / math.Max(covered, 1.0/24)
	if a.lastAt = now; total > 0 {
		a.lastID, a.alive = s.id, now
	}
	if a.settle(s, seen, whole, lots, total, now) {
		s.histAt, s.scanned = time.Time{}, now.Add(-time.Minute) // лот пропал, проверяем почаще
	}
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
		if _, was := old[d.Key]; was || a.hidden[d.Key] || !a.wanted(d) || (w.Known && d.Buy > cash) {
			continue
		}
		if _, was := a.notified[d.Key]; was {
			continue
		}
		a.notified[d.Key] = time.Now()
		a.fresh++
		d.Fat = a.fat(d)
		a.notes = append(a.notes, note{deal: &d})
		if d.Fat && a.cfg.FatOn {
			a.fats++
			a.show(alert{Key: d.Key, ID: d.ID, Q: d.Q, P: d.P, Amount: d.Amount, Head: "Жирный лот",
				Text:  fmt.Sprintf("Купи за %s, чистыми выйдет +%s, это %.0f%%", money(d.Buy), money(d.Profit), d.Percent),
				Short: fmt.Sprintf("Купи за %s, чистыми +%s (%.0f%%)", short(d.Buy), short(d.Profit), d.Percent)})
		}
	}
	now := time.Now()
	a.checkHeld(s, now)
	for _, f := range a.cfg.Favs {
		if f.ID != s.id {
			continue
		}
		a.checkAbove(f, s, now)
		if f.Below <= 0 {
			continue
		}
		var best *Lot
		for i, l := range s.lots {
			if l.Buyout > 0 && f.fits(l.V) && l.Unit() <= float64(f.Below) && (best == nil || l.Unit() < best.Unit()) {
				best = &s.lots[i]
			}
		}
		if best == nil {
			delete(a.alerted, f.ID)
			continue
		}
		if prev := a.alerted[f.ID]; prev == 0 || int64(best.Unit()) < prev {
			u := int64(best.Unit())
			a.alerted[f.ID] = u
			text, brief := "Есть лот за "+money(best.Buyout), "Есть лот за "+short(best.Buyout)
			if best.Amount > 1 {
				text, brief = text+", по "+money(u)+" за штуку", brief+", по "+short(u)+" за штуку"
			}
			a.tell(alert{ID: f.ID, Q: int(best.V.Q), P: int(best.V.P), Head: "Подешевело", Text: text, Short: brief})
		}
	}
}

// fat решает, жирный ли лот. Хорошо должно быть сразу во всём: и проценты, и
// рубли, и цена точная, и продаётся не дольше суток.
func (a *App) fat(d Deal) bool {
	return d.Percent >= a.cfg.FatPercent && d.Profit >= a.fatProfit() && !d.Rough && d.Hours <= 24
}

func (a *App) fatProfit() int64 {
	if a.cfg.FatProfit > 0 {
		return a.cfg.FatProfit
	}
	return autoFatProfit(a.spendable(), a.wallet().Known)
}

// alert это сообщение, которое нельзя пропустить: о цене на купленное
// или на то, за чем человек следит.
type alert struct {
	Seq   int64  `json:"seq"`
	N     int64  `json:"n"`   // номер покупки, если это о ней
	Key   string `json:"key"` // лот, если это о лоте
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"` // своё имя вещи, как у Deal
	Q     int    `json:"q"`
	P     int    `json:"p"`
	At    int64  `json:"at"`
	Head  string `json:"head"`
	Text  string `json:"text"`
	Short string `json:"-"` // то же самое покороче, для окошка поверх игры

	Update string `json:"-"` // номер новой версии, если рядом нужна кнопка «Обновить сейчас»

	Amount int `json:"amount"`
}

// tell разносит сообщение повсюду: на страницу, поверх игры и в Дискорд.
func (a *App) tell(al alert) {
	a.show(al)
	a.fresh++
	a.notes = append(a.notes, note{id: al.ID, v: Variant{Q: int16(al.Q), P: int16(al.P)}, watch: al.Head + ". " + al.Text})
}

// show показывает сообщение на странице и поверх игры.
func (a *App) show(al alert) {
	a.alertSeq++
	al.Seq, al.At = a.alertSeq, time.Now().UnixMilli()
	a.alerts = append(a.alerts, al)
	if len(a.alerts) > 20 {
		a.alerts = a.alerts[len(a.alerts)-20:]
	}
}

// nowUnit это цена за штуку, по которой купленное стоит выставлять сейчас.
func (a *App) nowUnit(p *Purchase, s *itemState, now time.Time) (int64, bool) {
	if s == nil || s.scanned.IsZero() {
		return 0, false
	}
	if p.To > p.P {
		return sharpUnit(p, s, now)
	}
	v := Variant{Q: int16(p.Q), P: int16(p.P), Bonus: bonusOf(p.Bonus)}
	lot := Lot{Amount: int32(p.Amount), Buyout: p.Buy, End: stamp(now.Add(time.Hour)), V: v}
	q, ok := quoteLot(lot, -1, s.lots, s.sales, a.opts(s, now))
	price := q.Sell
	same := func(x Variant, n int32) bool { return x.like(v) && samePack(n, int32(p.Amount)) }
	if live, sure := livePrice(same, s.lots, s.sales, now); sure && (!ok || live > price*1.05) {
		price, ok = math.Min(live, ceiling(lot, -1, s.lots)), true
	}
	return int64(price), ok
}

// sharpUnit это цена купленного под заточку: считаем так, будто он уже заточен.
func sharpUnit(p *Purchase, s *itemState, now time.Time) (int64, bool) {
	raw := Lot{Buyout: 1, Amount: 1, V: Variant{Q: int16(p.Q)}}
	covered := s.covered
	if !s.deepAt.IsZero() {
		covered = s.deepCov
	}
	for _, d := range sharpDeals(p.ID, append([]Lot{raw}, s.lots...), s.long(), covered, p.To, 0, 0, now) {
		if d.Q == p.Q {
			return d.SellUnit, true
		}
	}
	return 0, false
}

// checkHeld смотрит, не взлетело ли то, что лежит в покупках.
func (a *App) checkHeld(s *itemState, now time.Time) {
	w := a.wallet()
	for i := range w.Purchases {
		p := &w.Purchases[i]
		if p.ID != s.id || p.SoldAt != 0 {
			continue
		}
		unit, ok := a.nowUnit(p, s, now)
		if !ok {
			continue
		}
		total := unit * int64(p.Amount)
		if p.Target == 0 { // покупку вписали руками, это её первая цена
			p.Target = total
			a.save()
		}
		if p.Told > 0 && total < p.Told-p.Told/10 {
			p.Told = 0 // цена вернулась, следующий взлёт снова будет новостью
			a.save()
		}
		got := netOf(total, a.cfg.Fee) - p.Extra
		net := got - p.Buy
		if total < p.threshold() || (p.Goal == 0 && net <= 0) {
			continue
		}
		head := "Цена взлетела"
		if p.Goal > 0 && p.Told == 0 {
			head = "Дошло до твоей цены"
		}
		p.Told = total
		a.save()
		res, brief := "чистыми выйдет +"+money(net), "чистыми +"+short(net)
		if net < 0 {
			res, brief = "но это в минус "+money(-net), "в минус "+short(-net)
		}
		if p.NoCost {
			res, brief = "после комиссии придёт "+money(got), "придёт "+short(got)
		}
		do := "Выставляй за "
		if p.List > 0 {
			do = "Твой лот за " + short(p.List) + ", а можно за "
		}
		a.tell(alert{N: p.N, Name: p.Name, ID: p.ID, Q: p.Q, P: p.P, Head: head, Text: do + money(total) + ", " + res,
			Short: do + short(total) + ", " + brief})
	}
}

// usualQ это качество, на которое смотрим. Разное стоит по-разному, поэтому
// при «любом» берём самое ходовое.
func usualQ(f Fav, s *itemState) int16 {
	want, byQ := int16(f.Q), map[int16]int{}
	if f.Q < 0 {
		for _, x := range s.sales {
			if byQ[x.V.Q]++; byQ[x.V.Q] > byQ[want] {
				want = x.V.Q
			}
		}
	}
	return want
}

// favPrice это живая цена предмета, за которым следят, за штуку. Если заточка
// любая, смотрим на незаточенные, когда их продаётся достаточно.
func favPrice(f Fav, s *itemState, now time.Time) (float64, bool) {
	want := usualQ(f, s)
	if f.P >= 0 {
		return livePrice(func(v Variant, _ int32) bool { return v.Q == want && int(v.P) == f.P }, s.lots, s.sales, now)
	}
	fits := func(v Variant) bool { return v.Q == want }
	plain := 0
	for _, x := range s.sales {
		if fits(x.V) && x.V.P == 0 {
			plain++
		}
	}
	return livePrice(func(v Variant, _ int32) bool { return fits(v) && (plain < 3 || v.P == 0) }, s.lots, s.sales, now)
}

func (a *App) checkAbove(f Fav, s *itemState, now time.Time) {
	if f.Above <= 0 {
		return
	}
	key := "up " + f.ID
	v, ok := favPrice(f, s, now)
	if !ok {
		return
	}
	u, prev := int64(v), a.alerted[key]
	if u < f.Above-f.Above/20 {
		delete(a.alerted, key)
		return
	}
	if u < f.Above || (prev > 0 && u < prev+prev/10) {
		return
	}
	a.alerted[key] = u
	a.tell(alert{ID: f.ID, Q: f.Q, P: max(f.P, 0), Head: "Цена взлетела", Text: "Сейчас берут по " + money(u) + " за штуку", Short: "Сейчас берут по " + short(u) + " за штуку"})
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
			e := card{"title": fullName(nameOf(n.id), n.v, 1), "description": n.watch, "color": 0x5AA2E8}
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
