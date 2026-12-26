package main

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"sync"
	"time"
)

// Вкладка «Сборки», вторая половина: какие артефакты сейчас продают и почём.
//
// Аукцион отдаёт лоты от дешёвых к дорогим по 200 штук, и хорошие артефакты лежат
// дальше первой страницы. Поэтому по кнопке читаем у артефактов все лоты до
// конца, а обход остального аукциона в это время стоит. Выходит запросов сто,
// это около полуминуты. Потом подбираем, перепроверяем выбранное и подбираем заново,
// и так пока вся сборка не окажется из
// лотов, которые видели только что.

// buildWish это что человек попросил, хранится в настройках.
type buildWish struct {
	Goal   string `json:"goal"`   // speed, fat или combo
	Budget int64  `json:"budget"` // 0 значит «всё, что в кармане»
	Bag    string `json:"bag"`    // свой контейнер; пусто значит «подобрать и купить»
	Armor  string `json:"armor"`
	Up     int    `json:"up"`     // заточка брони
	Melee  int    `json:"melee"`  // сколько скорости даёт ближнее оружие
	Self   bool   `json:"self"`   // точить артефакты сам
	Raisin bool   `json:"raisin"` // можно ли брать изюм в сборку со скоростью
	Kit    string `json:"kit"`    // с какой аптечкой ходит; пусто значит «показывай без неё»
}

const (
	raisinID = "jky6" // Изюм: ходьбы от него больше всех, но он съедает живучесть
	gumID    = "qodk" // Бубльгум: пулестойкость есть, а ходишь с ним как турель
)

// fast говорит, что артефакт ставят ради скорости: бега в нём больше, чем живучести.
func fast(id string) bool {
	return stats.Art[id]["sprint_speed_modifier"] > stats.Art[id]["health_bonus"]
}

// takes говорит, годится ли артефакт в сборку. По одним числам хороши и такие, что
// никто не носит, поэтому берём только те, что люди ставят на самом деле. Изюм
// ставят редко, его берём по просьбе.
func (w *buildWish) takes(id string) bool {
	if id == raisinID {
		return w.Raisin && w.Goal != goalFat
	}
	return liquid[id] && id != gumID && (w.Goal != goalFat || !fast(id)) // в жир скорость не кладут
}

func (w *buildWish) clamp() {
	if w.Goal != goalFat && w.Goal != goalCombo {
		w.Goal = goalSpeed
	}
	if _, ok := stats.Bag[w.Bag]; !ok {
		w.Bag = ""
	}
	if _, ok := stats.Armor[w.Armor]; !ok {
		w.Armor = ""
	}
	if _, ok := stats.Kit[w.Kit]; !ok {
		w.Kit = ""
	}
	if w.Up != 5 && w.Up != 10 && w.Up != 15 {
		w.Up = 0
	}
	w.Budget, w.Melee = min(max(w.Budget, 0), 1e12), min(max(w.Melee, 0), 10)
}

type buildItem struct {
	ID    string      `json:"id"`
	Q     int         `json:"q"`
	P     int         `json:"p"`
	To    int         `json:"to"`  // до какой заточки довести самому, 0 если не надо
	Pct   float64     `json:"pct"` // 0, если не изучен
	Low   float64     `json:"low"` // до скольких процентов понизить, 0 если не надо
	Price int64       `json:"price"`
	End   int64       `json:"end"`
	Extra []extraView `json:"extra"` // открытые дополнительные свойства, как в игре
	Lot   bool        `json:"lot"`   // false, если лота не видно и цена по продажам
}

type sickView struct {
	Name string  `json:"name"`
	Have float64 `json:"have"`
	Room float64 `json:"room"`
}

type extraView struct {
	Name string  `json:"name"`
	V    float64 `json:"v"`
	Pct  bool    `json:"pct"`
	Near bool    `json:"near"` // точной силы не знаем
}

type buildSet struct {
	Bag      string      `json:"bag"`
	BagPrice int64       `json:"bagPrice"` // 0, если контейнер свой
	BagLot   bool        `json:"bagLot"`
	BagEnd   int64       `json:"bagEnd"`
	Slots    int         `json:"slots"`
	Items    []buildItem `json:"items"`
	Cost     int64       `json:"cost"`
	Budget   int64       `json:"budget"`
	Walk     float64     `json:"walk"` // как в игре: 100 это обычная скорость
	Run      float64     `json:"run"`
	WalkBody float64     `json:"walkBody"` // сколько в этой скорости от брони
	WalkBag  float64     `json:"walkBag"`  // сколько от контейнера
	WalkArt  float64     `json:"walkArt"`  // и сколько от артефактов
	Vit      float64     `json:"vit"`
	Bullet   float64     `json:"bullet"`
	HP       float64     `json:"hp"`   // приведённое здоровье
	Gain     float64     `json:"gain"` // на сколько процентов живучее, чем без артефактов
	Regen    float64     `json:"regen"`
	Eff      float64     `json:"eff"`  // эффективность лечения
	Mend     float64     `json:"mend"` // периодическое лечение
	Heal     float64     `json:"heal"` // сколько процентов здоровья в секунду возвращается само
	Bare     float64     `json:"bare"` // и сколько возвращалось бы без артефактов, в одной броне
	Sick     []sickView  `json:"sick"`
	Extra    []extraView `json:"extra"`
	Rough    bool        `json:"rough"` // есть неизученные, их числа примерные
	Least    int         `json:"least"` // самая слабая заточка в сборке
}

type buildView struct {
	At    int64      `json:"at"`
	Look  bool       `json:"look"`
	Stage string     `json:"stage"`
	Err   string     `json:"err"`
	Wish  buildWish  `json:"wish"`
	Sum   int64      `json:"sum"` // сколько денег было на сборку
	Sets  []buildSet `json:"sets"`
	Blind int        `json:"blind"` // столько артефактов ещё не осмотрено
	Done  int        `json:"done"`  // сколько вещей уже прочитали
	Of    int        `json:"of"`    // и сколько всего, 0 если считать нечего
	Seen  int        `json:"seen"`  // среди скольких лотов выбирали
	stop  context.CancelFunc
}

// rack это все лоты одной вещи, прочитанные до конца.
type rack struct {
	lots []Lot
	at   time.Time
}

const (
	shelfLife  = 5 * time.Minute
	glanceLife = 2 * time.Minute  // обход прочитал все лоты совсем недавно, второй раз незачем
	surely     = time.Minute      // за столько до нажатия лот вряд ли успели купить
	huntMost   = 2 * time.Minute  // дольше все артефакты не читаем, подбираем из того, что есть
	buildTurns = 7                // столько раз подбираем заново по свежим лотам
	lotRest    = 10 * time.Minute // лот скоро закончится, купить могут не успеть
)

// buildShares: на все деньги, подешевле и совсем дёшево.
var buildShares = []float64{1, .6, .3}

// makeBuild начинает подбор. Ответ появится на странице сам.
func (a *App) makeBuild() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.cfg.Build
	w.clamp()
	sum := w.Budget
	if sum == 0 {
		if !a.wallet().Known {
			return errors.New("Напиши бюджет: сколько готов потратить на сборку")
		}
		sum = a.wallet().Balance
	}
	if sum < 1000 {
		return errors.New("На сборку нужны деньги. Впиши бюджет, можно коротко: 5кк")
	}
	if a.build != nil && a.build.stop != nil {
		a.build.stop()
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Minute)
	v := &buildView{At: time.Now().UnixMilli(), Look: true, Stage: "Смотрю цены", Wish: w, Sum: sum, stop: stop}
	a.build = v
	a.bump()
	go func() {
		defer stop()
		sets, blind, err := a.searchBuild(urgent(ctx), v)
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.build != v {
			return // уже попросили другую
		}
		if v.Look, v.Stage, v.Sets, v.Blind, v.Done, v.Of = false, "", sets, blind, 0, 0; err != nil {
			v.Err = err.Error()
		}
		a.bump()
	}()
	return nil
}

// hunts говорит, что человек ждёт сборку: обход в это время стоит.
func (a *App) hunts() bool { return a.build != nil && a.build.Look }

// buildNow отдаёт копию: пока её пишут на страницу, подбор идёт дальше.
func (a *App) buildNow() *buildView {
	if a.build == nil {
		return nil
	}
	v := *a.build
	return &v
}

func (a *App) stage(v *buildView, done, of int, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.build == v {
		v.Stage, v.Done, v.Of = text, done, of
		a.bump()
	}
}

func (a *App) searchBuild(ctx context.Context, v *buildView) ([]buildSet, int, error) {
	w, begun := v.Wish, time.UnixMilli(v.At).Add(-surely)
	if err := a.hunt(ctx, v); err != nil {
		return nil, 0, err
	}
	var sets []answer
	sharp, seen := false, 0
	for turn := 0; ; turn++ {
		a.stage(v, 0, 0, "Подбираю лучшее")
		last := turn == buildTurns
		parts, bags, blind, n := a.buildStock(w, time.Now(), last)
		seen = n
		if len(bags) == 0 {
			return nil, blind, errors.New("Контейнеров на аукционе пока не вижу. Выбери в списке свой")
		}
		sets = sets[:0]
		steps := 200000 // пока лоты прочитаны не все, хватит и беглого подбора
		if sharp || last {
			steps = 1000000
		}
		for _, k := range buildShares {
			if s := levelBuild(&w, bags, parts, int64(float64(v.Sum)*k), steps); s.set != nil {
				sets = append(sets, s)
			}
		}
		if ctx.Err() != nil {
			return nil, blind, errors.New("Аукцион отвечает слишком долго, попробуй ещё раз")
		}
		var ask []string
		a.mu.Lock()
		check := func(id string) { // то, что видели давно, могли уже купить
			if a.shelves[id].at.Before(begun) && !slices.Contains(ask, id) {
				ask = append(ask, id)
			}
		}
		for _, s := range sets {
			for _, j := range s.set {
				if j >= 0 {
					check(s.z.parts[j].id)
				}
			}
			if s.bag.price > 0 {
				check(s.bag.id)
			}
		}
		a.mu.Unlock()
		if len(ask) == 0 && !sharp && !last {
			sharp = true
			continue
		}
		if len(ask) == 0 || last {
			out := []buildSet{}
			for _, s := range sets {
				if b := s.show(w); !slices.ContainsFunc(out, func(o buildSet) bool { return o.same(&b) }) && len(b.Items) > 0 {
					out = append(out, b)
				}
			}
			if len(out) == 0 {
				if len(parts) == 0 {
					return nil, blind, errors.New("Ещё не знаю цен на артефакты. Подожди пару минут, пока я осмотрю аукцион")
				}
				return nil, blind, errors.New("На эти деньги ничего не собрать. Добавь бюджет или выбери контейнер, который у тебя уже есть")
			}
			a.mu.Lock()
			v.Seen = seen
			a.mu.Unlock()
			return out, blind, nil
		}
		if err := a.readShelves(ctx, v, ask, "Проверяю, не купили ли выбранное", true); err != nil {
			return nil, blind, err
		}
	}
}

// lotsNow это лоты, которые мы знаем: прочитанные только что или те, что видел обход.
func (a *App) lotsNow(id string) ([]Lot, bool) {
	r, s := a.shelves[id], a.st[id]
	if !r.at.IsZero() && (a.shelved(id) || s == nil || s.scanned.Before(r.at)) {
		return r.lots, true
	}
	if s == nil || s.scanned.IsZero() {
		return nil, false
	}
	return s.lots, true
}

func (a *App) shelved(id string) bool {
	s, ok := a.shelves[id]
	return ok && time.Since(s.at) < shelfLife
}

// hunt читает все лоты артефактов, которые годятся в сборку, а если контейнер ещё не куплен, то и
// контейнеров. То, что полностью прочитали пару минут назад, второй раз не просим.
func (a *App) hunt(ctx context.Context, v *buildView) error {
	var ask []string
	a.mu.Lock()
	ids := slices.DeleteFunc(slices.Sorted(maps.Keys(stats.Art)), func(id string) bool { return !v.Wish.takes(id) })
	if v.Wish.Bag == "" {
		ids = append(ids, slices.Sorted(maps.Keys(stats.Bag))...)
	}
	for _, id := range ids {
		a.track(id)
		s := a.st[id]
		if s == nil || s.never || a.shelved(id) {
			continue
		}
		if time.Since(s.scanned) < glanceLife && len(s.lots) >= s.total {
			a.shelves[id] = rack{s.lots, s.scanned}
			continue
		}
		ask = append(ask, id)
	}
	a.mu.Unlock()
	if len(ask) == 0 {
		return nil
	}
	short, stop := context.WithTimeout(hunting(ctx), huntMost)
	defer stop()
	return a.readShelves(short, v, ask, "Ищу артефакты", false)
}

// readShelves читает все лоты этих вещей. Одна ошибка не беда: вещь останется с
// прежними ценами. Попросим её ещё раз, если она попадёт в сборку, а при sure это и
// был последний раз. А вот если не ответили ни на одну, говорим.
func (a *App) readShelves(ctx context.Context, v *buildView, ids []string, text string, sure bool) error {
	a.mu.Lock()
	m, gen := a.market, a.gen
	a.mu.Unlock()
	a.stage(v, 0, len(ids), text)
	var wg sync.WaitGroup
	var mu sync.Mutex
	next, done, good, bad := make(chan string), 0, 0, error(nil)
	for range min(len(ids), squads*len(squad)) { // обход стоит, его место свободно
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range next {
				lots, _, err := fetchLots(ctx, m, id, 10, 0)
				if errors.Is(err, errNoItem) {
					lots, err = nil, nil
				}
				a.mu.Lock()
				if a.gen == gen {
					if err == nil {
						lots, _ = splitMine(a.listed(id), lots) // свои лоты не предлагаем
						a.shelves[id] = rack{lots, time.Now()}
					} else if s := a.st[id]; sure && s != nil {
						logf("сборка, лоты %s: %v", id, err)
						a.shelves[id] = rack{s.lots, time.Now()}
					}
				}
				a.mu.Unlock()
				mu.Lock()
				if done++; err == nil {
					good++
				} else {
					bad = err
				}
				a.stage(v, done, len(ids), text)
				mu.Unlock()
			}
		}()
	}
	for _, id := range ids {
		next <- id
	}
	close(next)
	wg.Wait()
	if !sure && bad != nil {
		logf("сборка: из %d вещей аукцион ответил про %d, последняя ошибка: %v", len(ids), good, bad)
	}
	if good == 0 && bad != nil {
		return errors.New("Аукцион не отвечает, попробуй чуть позже")
	}
	return nil
}

// buildStock собирает всё, из чего можно выбирать. sure просит только то, что уже
// проверено до конца.
func (a *App) buildStock(w buildWish, now time.Time, sure bool) (parts []part, bags []bagOffer, blind, seenLots int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	fits := func(l *Lot) bool {
		return l.Buyout > 0 && l.Amount == 1 && !l.Blocked && (l.End == 0 || int64(l.End)-now.UnixMilli() > lotRest.Milliseconds())
	}
	if w.Bag != "" {
		bags = append(bags, bagOffer{id: w.Bag})
	} else {
		for _, id := range slices.Sorted(maps.Keys(stats.Bag)) {
			lots, _ := a.lotsNow(id)
			o := bagOffer{id: id, lot: true}
			for _, l := range lots {
				if fits(&l) && (o.price == 0 || l.Buyout < o.price) {
					o.price, o.end = l.Buyout, int64(l.End)
				}
			}
			if o.price > 0 {
				bags = append(bags, o)
			}
		}
	}
	add := func(p part) {
		if p.level = p.p; w.Self && p.p < ownLevel {
			p.level, p.price = ownLevel, p.price+a.cfg.SharpCost
		}
		if all := stats.Extra[p.id]; p.level >= 15 && len(all) >= len(p.extra) {
			p.extra = all // на +15 открыты все три, какие бы ни выпали раньше
		}
		p.fill()
		parts = append(parts, p)
	}
	for _, id := range slices.Sorted(maps.Keys(stats.Art)) {
		if !w.takes(id) {
			continue
		}
		s, full := a.st[id], a.shelved(id)
		lots, ok := a.lotsNow(id)
		seenLots += len(lots)
		if !ok && itemByID[id] != nil && (s == nil || !s.never) {
			blind++
		}
		if s == nil || !ok || (sure && !full) {
			continue
		}
		seen, top := map[kind]bool{}, int64(0)
		for _, l := range lots {
			if top = max(top, l.Buyout); int(l.V.Q) < max(1, artFrom[id]) || !fits(&l) { // серые не нужны никому
				continue
			}
			seen[kind{l.V.Q, l.V.P}] = true
			add(part{id: id, q: int(l.V.Q), p: int(l.V.P), pct: int(l.Pct), price: l.Buyout, end: int64(l.End), lot: true, extra: extraKeys(l.V.Bonus.String())})
		}
		if full {
			continue
		}
		for k, u := range soldFor(s.long(), now) {
			if !seen[k] && int(k.Q) >= max(1, artFrom[id]) {
				// Раз такого лота нет среди дешёвых, он стоит не меньше последнего из них.
				add(part{id: id, q: int(k.Q), p: int(k.P), price: max(u, top)})
			}
		}
	}
	slices.SortStableFunc(parts, func(x, y part) int {
		return cmp.Or(cmp.Compare(x.id, y.id), cmp.Compare(x.price, y.price), cmp.Compare(x.q, y.q), cmp.Compare(x.p, y.p))
	})
	return
}

// soldFor это почём брали каждую разновидность в последние дни.
func soldFor(sales []Sale, now time.Time) map[kind]int64 {
	by, out := map[kind][]Sale{}, map[kind]int64{}
	for _, s := range sales {
		if s.Time.Age(now) <= 5*24*time.Hour && s.Amount == 1 {
			k := kind{s.V.Q, s.V.P}
			by[k] = append(by[k], s)
		}
	}
	for k, l := range by {
		if l = dropJunk(l); len(l) >= 2 {
			out[k] = int64(quantile(units(l), .6))
		}
	}
	return out
}

// same говорит, что это те же покупки: на меньшие деньги порой выходит то же самое.
func (o *buildSet) same(b *buildSet) bool {
	return o.Bag == b.Bag && slices.EqualFunc(o.Items, b.Items, func(x, y buildItem) bool {
		return x.ID == y.ID && x.Q == y.Q && x.P == y.P && x.Pct == y.Pct && x.Price == y.Price && x.End == y.End
	})
}

// show готовит сборку для страницы.
func (s *answer) show(w buildWish) buildSet {
	z, c := s.z, s.z.count(s.set)
	o := buildSet{Bag: s.bag.id, BagPrice: s.bag.price, BagLot: s.bag.lot, BagEnd: s.bag.end, Slots: z.b.slots, Least: 15, Items: []buildItem{}, Sick: []sickView{},
		Cost: c.cost + s.bag.price, Budget: z.budget + s.bag.price}
	tot := z.b.s
	for d := range tot {
		tot[d] += c.sum[d]
	}
	o.Walk = 100 + tot[dWalk] + float64(w.Melee)
	o.Run = o.Walk + tot[dRun]
	o.WalkBag, o.WalkArt = stats.Bag[s.bag.id].Own[statKeys[dWalk]], c.sum[dWalk]
	o.WalkBody = z.b.s[dWalk] - o.WalkBag
	o.Vit, o.Bullet, o.HP = 100+tot[dVit], tot[dBullet], hp(tot[dBullet], tot[dVit])
	o.Gain = o.HP/hp(z.base.s[dBullet], z.base.s[dVit])*100 - 100
	o.Regen, o.Eff, o.Mend = tot[dRegen], tot[dEff], tot[dMend]
	o.Heal, o.Bare = healing(o.Regen, o.Eff, o.Mend), healing(z.base.s[dRegen], z.base.s[dEff], z.base.s[dMend])
	if w.Armor == "" {
		o.Bullet -= plainBody // показываем только то, что дают артефакты и контейнер
	}
	for d := dRad; d < dims; d++ {
		if c.sum[d] > .05 || c.sum[d] < -.05 {
			o.Sick = append(o.Sick, sickView{stats.Names[statKeys[d]][0], max(c.sum[d], 0), z.b.room(d)})
		}
	}
	extra := map[string]float64{}
	put := func(key string, v float64) {
		if !slices.Contains(statKeys[:], key) {
			extra[key] += v
		}
	}
	for key, v := range stats.Bag[s.bag.id].Own {
		put(key, v)
	}
	for _, j := range s.set {
		if j < 0 {
			continue
		}
		p := &z.parts[j]
		it := buildItem{ID: p.id, Q: p.q, P: p.p, Pct: float64(p.pct) / 10, Low: float64(p.low) / 10, Price: p.price, End: p.end, Lot: p.lot}
		if p.level > p.p {
			it.To = p.level
		}
		o.Rough = o.Rough || p.pct == 0
		o.Least = min(o.Least, p.level)
		for key, v := range stats.Art[p.id] {
			x := artStat(key, v, p.q, p.level, cmp.Or(p.low, p.pct), false)
			if helps(key, v) {
				x *= z.b.eff
			}
			put(key, x)
		}
		for _, key := range p.extra {
			v, sure := extraBase(p.id, key)
			x := artStat(key, v, p.q, p.level, cmp.Or(p.low, p.pct), false)
			it.Extra = append(it.Extra, extraView{stats.Names[key][0], x, stats.Names[key][1] == "%", !sure || p.pct == 0})
			put(key, x*z.b.eff)
		}
		o.Items = append(o.Items, it)
	}
	slices.SortStableFunc(o.Items, func(x, y buildItem) int {
		return cmp.Or(cmp.Compare(y.Price, x.Price), cmp.Compare(x.ID, y.ID))
	})
	for _, key := range slices.Sorted(maps.Keys(extra)) {
		if v := extra[key]; math.Abs(v) >= .1 {
			o.Extra = append(o.Extra, extraView{Name: stats.Names[key][0], V: v, Pct: stats.Names[key][1] == "%"})
		}
	}
	return o
}
