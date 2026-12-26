package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sync"
	"time"
)

// Вкладка «Сборки», вторая половина: какие артефакты сейчас продают и почём.
//
// Аукцион отдаёт лоты от дешёвых к дорогим по 200 штук, и хорошие артефакты лежат
// дальше первой страницы. Читать всё у всех ста артефактов долго, поэтому сначала
// подбираем по тому, что помним, а где лотов не видно, берём цену по продажам.
// Потом у выбранных читаем все лоты до конца и подбираем заново, и так пока вся
// сборка не окажется из настоящих лотов.

// buildWish это что человек попросил, хранится в настройках.
type buildWish struct {
	Goal   string `json:"goal"`   // speed, fat или combo
	Budget int64  `json:"budget"` // 0 значит «всё, что в кармане»
	Bag    string `json:"bag"`    // свой контейнер; пусто значит «подобрать и купить»
	Armor  string `json:"armor"`
	Up     int    `json:"up"`    // заточка брони
	Melee  int    `json:"melee"` // сколько скорости даёт ближнее оружие
	Self   bool   `json:"self"`  // точить артефакты сам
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
	Vit      float64     `json:"vit"`
	Bullet   float64     `json:"bullet"`
	HP       float64     `json:"hp"`   // приведённое здоровье
	Gain     float64     `json:"gain"` // на сколько процентов живучее, чем без артефактов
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
	stop  context.CancelFunc
}

// rack это все лоты одной вещи, прочитанные до конца.
type rack struct {
	lots []Lot
	at   time.Time
}

const (
	shelfLife  = 5 * time.Minute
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
		if v.Look, v.Stage, v.Sets, v.Blind = false, "", sets, blind; err != nil {
			v.Err = err.Error()
		}
		a.bump()
	}()
	return nil
}

// buildNow отдаёт копию: пока её пишут на страницу, подбор идёт дальше.
func (a *App) buildNow() *buildView {
	if a.build == nil {
		return nil
	}
	v := *a.build
	return &v
}

func (a *App) stage(v *buildView, format string, args ...any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.build == v {
		v.Stage = fmt.Sprintf(format, args...)
		a.bump()
	}
}

func (a *App) searchBuild(ctx context.Context, v *buildView) ([]buildSet, int, error) {
	w := v.Wish
	a.seeNew(ctx, v)
	var sets []answer
	sharp := false
	for turn := 0; ; turn++ {
		a.stage(v, "Подбираю артефакты")
		last := turn == buildTurns
		parts, bags, blind := a.buildStock(w, time.Now(), last)
		if len(bags) == 0 {
			return nil, blind, errors.New("Контейнеров на аукционе пока не вижу. Выбери в списке свой")
		}
		sets = sets[:0]
		steps := 200000 // пока лоты прочитаны не все, хватит и беглого подбора
		if sharp || last {
			steps = 1000000
		}
		for _, k := range buildShares {
			if s := levelBuild(w.Goal, w.Armor, w.Up, bags, parts, int64(float64(v.Sum)*k), steps); s.set != nil {
				sets = append(sets, s)
			}
		}
		if ctx.Err() != nil {
			return nil, blind, errors.New("Аукцион отвечает слишком долго, попробуй ещё раз")
		}
		var ask []string
		a.mu.Lock()
		for _, s := range sets {
			for _, j := range s.set {
				if j >= 0 && !a.shelved(s.z.parts[j].id) && !slices.Contains(ask, s.z.parts[j].id) {
					ask = append(ask, s.z.parts[j].id)
				}
			}
			if s.bag.price > 0 && !a.shelved(s.bag.id) && !slices.Contains(ask, s.bag.id) {
				ask = append(ask, s.bag.id)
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
			return out, blind, nil
		}
		if err := a.readShelves(ctx, v, ask); err != nil {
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

// seeNew читает то, до чего обход ещё не дошёл. Обычно таких нет, а вот сразу после
// первой установки это все артефакты и контейнеры, и займёт это около минуты.
func (a *App) seeNew(ctx context.Context, v *buildView) {
	var ask []string
	a.mu.Lock()
	ids := slices.Sorted(maps.Keys(stats.Art))
	if v.Wish.Bag == "" {
		ids = append(ids, slices.Sorted(maps.Keys(stats.Bag))...)
	}
	for _, id := range ids {
		a.track(id)
		if s := a.st[id]; s != nil && !s.never && s.scanned.IsZero() && a.shelves[id].at.IsZero() {
			ask = append(ask, id)
		}
	}
	a.mu.Unlock()
	if len(ask) > 0 {
		a.readShelves(ctx, v, ask) // не вышло, значит, обойдёмся тем, что видели
	}
}

// readShelves читает все лоты этих вещей. Одна ошибка не беда: вещь просто
// останется с прежними ценами, а вот если не ответили ни на одну, говорим.
func (a *App) readShelves(ctx context.Context, v *buildView, ids []string) error {
	a.mu.Lock()
	m, gen := a.market, a.gen
	a.mu.Unlock()
	var wg sync.WaitGroup
	var mu sync.Mutex
	next, done, good, bad := make(chan string), 0, 0, error(nil)
	for range min(len(ids), 8) {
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
					} else if s := a.st[id]; s != nil {
						logf("сборка, лоты %s: %v", id, err)
						lots = s.lots
					}
					a.shelves[id] = rack{lots, time.Now()}
				}
				a.mu.Unlock()
				mu.Lock()
				if done++; err == nil {
					good++
				} else {
					bad = err
				}
				n := done
				mu.Unlock()
				a.stage(v, "Проверяю настоящие лоты: %d из %d", n, len(ids))
			}
		}()
	}
	for _, id := range ids {
		next <- id
	}
	close(next)
	wg.Wait()
	if good == 0 && bad != nil {
		return errors.New("Аукцион не отвечает, попробуй чуть позже")
	}
	return nil
}

// buildStock собирает всё, из чего можно выбирать. sure просит только то, что уже
// проверено до конца.
func (a *App) buildStock(w buildWish, now time.Time, sure bool) (parts []part, bags []bagOffer, blind int) {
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
		s, full := a.st[id], a.shelved(id)
		lots, ok := a.lotsNow(id)
		if !ok && itemByID[id] != nil && (s == nil || !s.never) {
			blind++
		}
		if s == nil || !ok || (sure && !full) {
			continue
		}
		seen, top := map[kind]bool{}, int64(0)
		for _, l := range lots {
			if top = max(top, l.Buyout); l.V.Q < 1 || !fits(&l) { // серые не нужны никому
				continue
			}
			seen[kind{l.V.Q, l.V.P}] = true
			add(part{id: id, q: int(l.V.Q), p: int(l.V.P), pct: int(l.Pct), price: l.Buyout, end: int64(l.End), lot: true, extra: extraKeys(l.V.Bonus.String())})
		}
		if full {
			continue
		}
		for k, u := range soldFor(s.long(), now) {
			if !seen[k] && k.Q >= 1 {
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
	o.Vit, o.Bullet, o.HP = 100+tot[dVit], tot[dBullet], hp(tot[dBullet], tot[dVit])
	o.Gain = o.HP/hp(z.base.s[dBullet], z.base.s[dVit])*100 - 100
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
