package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"sort"
	"sync"
	"time"
)

// Вкладка «Оценить»: человек обвёл вещи на экране, а мы говорим, почём их
// сейчас берут и стоит ли продавать. Как вещи узнаются на картинке, написано в
// bag.go.
//
// Совет держится на продажах за две недели. Будущего он не знает: он только
// видит, дороже сейчас обычного или дешевле и куда цена шла последние дни.

type worthItem struct {
	ID      string   `json:"id"`     // пусто, если вещь не узнали
	Also    []string `json:"also"`   // у этих вещей такой же значок
	Q       int      `json:"q"`      // качество, если артефакт
	Rank    string   `json:"rank"`   // цвет черты под вещью
	Amount  int      `json:"amount"` // 0, если число не разобрали
	Pic     string   `json:"pic"`    // картинка, если вещь не узнали
	Done    bool     `json:"done"`   // цену уже спросили
	Unit    int64    `json:"unit"`   // за сколько выставлять одну штуку
	Total   int64    `json:"total"`
	Net     int64    `json:"net"`   // сколько придёт после комиссии
	Usual   int64    `json:"usual"` // обычная цена за две недели
	PerDay  float64  `json:"perDay"`
	Verdict string   `json:"verdict"` // sell, fall, ok, wait, rise, few, never, unknown, err
	Say     string   `json:"say"`
	Brief   string   `json:"brief"` // то же самое покороче, для окошка поверх игры
}

type worthView struct {
	At    int64       `json:"at"`
	Look  bool        `json:"look"` // ещё рассматриваем картинку
	Err   string      `json:"err"`
	Items []worthItem `json:"items"`
}

const (
	worthFar  = .07 // на сколько цена должна уйти от обычной, чтобы об этом говорить
	worthMove = .05 // и на сколько подрасти за два дня
)

// worthTrend это то, что видно по продажам за две недели.
type worthTrend struct {
	usual int64
	diff  float64 // насколько нынешняя цена дальше от обычной: .1 значит на 10% дороже
	rise  float64 // насколько последние два дня дороже нескольких дней до них
	weeks float64 // насколько последняя неделя дороже позапрошлой
}

// trendOf складывает продажи по дням и берёт среднюю цену каждого дня: так один
// бурный день не перевесит остальные.
func trendOf(sales []Sale, cur float64, now time.Time) (worthTrend, bool) {
	days := make([][]Sale, deepDays)
	for _, s := range dropJunk(sales) {
		if d := int(s.Time.Age(now).Hours() / 24); d >= 0 && d < deepDays {
			days[d] = append(days[d], s)
		}
	}
	mid := func(from, to int) (float64, int) {
		var v []float64
		for _, l := range days[from:to] {
			if len(l) >= 2 {
				v = append(v, quantile(units(l), .5))
			}
		}
		sort.Float64s(v)
		return quantile(v, .5), len(v)
	}
	all, n := mid(0, deepDays)
	if n < 4 || all <= 0 || cur <= 0 {
		return worthTrend{}, false
	}
	t := worthTrend{usual: int64(all), diff: cur/all - 1}
	if a, n1 := mid(0, 2); n1 > 0 {
		if b, n2 := mid(2, 6); n2 >= 2 {
			t.rise = a/b - 1
		}
	}
	if a, n1 := mid(0, 7); n1 >= 3 {
		if b, n2 := mid(7, deepDays); n2 >= 3 {
			t.weeks = a/b - 1
		}
	}
	return t, true
}

// advise решает, продавать или подождать.
func (t worthTrend) advise() (verdict, say, brief string) {
	per := func(v float64) string { return fmt.Sprintf("%.0f%%", math.Abs(v)*100) }
	switch {
	case t.diff >= worthFar:
		return "sell", "Продавай: сейчас на " + per(t.diff) + " дороже обычного", "продавай, дороже обычного на " + per(t.diff)
	case t.weeks <= -worthFar && t.rise < worthMove/2:
		return "fall", "Продавай, не тяни: за неделю подешевело на " + per(t.weeks) + " и пока не растёт", "дешевеет, лучше не тянуть"
	case t.diff <= -worthFar:
		return "wait", "Лучше подожди: сейчас на " + per(t.diff) + " дешевле обычного", "подожди, дешевле обычного на " + per(t.diff)
	case t.rise >= worthMove:
		return "rise", "Можно подождать: дорожает, за два дня +" + per(t.rise), "дорожает, можно подождать"
	}
	return "ok", "Цена обычная, можно продавать", "цена обычная, можно продавать"
}

// price считает цену одной вещи по лотам и продажам. unit это цена за штуку, по
// которой её стоит выставлять, 0 если посчитать не вышло.
func (w *worthItem) price(unit int64, lots []Lot, sales []Sale, covered, fee float64, now time.Time) {
	w.Done = true
	if len(lots) == 0 && len(sales) == 0 {
		w.Verdict, w.Say, w.Brief = "never", "На аукционе такого нет: ни лотов, ни продаж", "на аукционе такого нет"
		return
	}
	pick := func(v Variant, _ int32) bool { return int(v.Q) == w.Q && v.P == 0 }
	var same, near []Sale
	for _, s := range sales {
		if pick(s.V, 0) {
			near = append(near, s)
			if bucket(s.Amount) == bucket(int32(max(w.Amount, 1))) {
				same = append(same, s)
			}
		}
	}
	w.PerDay = perDay(sales, near, covered, now)
	w.Unit = unit
	w.Total = unit * int64(max(w.Amount, 1))
	w.Net = netOf(w.Total, fee)
	if unit <= 0 {
		w.Net = 0
		w.Verdict, w.Say, w.Brief = "few", "Продаж мало, цену не скажу", "мало продаж, цену не знаю"
		return
	}
	// Пачки и штуки продаются по разной цене, поэтому сначала смотрим на такие же.
	for _, l := range [][]Sale{same, near} {
		cur, ok := livePrice(func(Variant, int32) bool { return true }, nil, l, now)
		if !ok {
			cur = float64(unit)
		}
		// Соседние лоты дешевле последних продаж, значит, и цена уже ниже.
		if t, ok := trendOf(l, math.Min(cur, math.Max(float64(unit), cur*.8)), now); ok {
			w.Usual = t.usual
			w.Verdict, w.Say, w.Brief = t.advise()
			return
		}
	}
	w.Verdict, w.Say, w.Brief = "few", "Продаж мало, совет не дам", "мало продаж, совета нет"
}

// perDay говорит, сколько таких вещей продаётся в день. Длинную историю читаем с
// пропусками, поэтому считаем по самым свежим продажам: они идут подряд.
func perDay(all, mine []Sale, covered float64, now time.Time) float64 {
	const solid = 3 * pageSize
	if len(all) > solid {
		at := make([]Stamp, len(all))
		for i, s := range all {
			at[i] = s.Time
		}
		slices.Sort(at)
		cut := at[len(at)-solid]
		covered = cut.Age(now).Hours() / 24
		mine = slices.DeleteFunc(slices.Clone(mine), func(s Sale) bool { return s.Time < cut })
	}
	return float64(len(mine)) / math.Max(covered, 1.0/24)
}

// lookWorth отмечает, что картинку уже рассматриваем: старые цены больше не нужны.
// Ответ надо передать в readAndPrice: по нему видно, не обвели ли уже что-то новое.
func (a *App) lookWorth() *worthView {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.worth = &worthView{At: time.Now().UnixMilli(), Look: true}
	a.bump()
	return a.worth
}

var errNoGrid = errors.New("Не вижу клеток инвентаря. Обведи сами вещи, вместе с рамками клеток")

// appraise показывает узнанные вещи и по очереди узнаёт их цены.
func (a *App) appraise(ctx context.Context, look *worthView, things []bagThing, err error) {
	ctx = urgent(ctx) // человек ждёт, поэтому без очереди
	v := &worthView{At: time.Now().UnixMilli()}
	if err == nil && len(things) == 0 {
		err = errors.New("Клетки вижу, а вещей в них нет. Обведи клетки целиком")
	}
	if err != nil {
		v.Err = err.Error()
	}
	for _, t := range things {
		w := worthItem{Q: -1, Rank: rankOrder[t.Rank], Amount: t.Amount, Pic: t.Pic}
		if len(t.IDs) == 0 {
			w.Done, w.Verdict = true, "unknown"
			w.Say, w.Brief = "Не узнал. Такой вещи нет в официальной базе, или её нельзя продать", "не узнал, в базе такой нет"
		} else {
			w.ID, w.Also = t.IDs[0], t.IDs[1:]
			if catOf(w.ID) == "art" {
				w.Q = t.Rank // у артефактов цвет черты и есть качество
			}
		}
		v.Items = append(v.Items, w)
	}
	a.mu.Lock()
	if a.worth != look {
		a.mu.Unlock()
		return
	}
	m, gen, fee := a.market, a.gen, a.cfg.Fee
	a.worth = v
	for _, w := range v.Items {
		if w.ID != "" {
			a.track(w.ID)
		}
	}
	a.bump()
	a.mu.Unlock()

	// Одинаковые вещи могут лежать в разных клетках, а спросить о них надо один раз.
	byID := map[string][]int{}
	var ids []string
	for i, w := range v.Items {
		if w.ID == "" {
			continue
		}
		if byID[w.ID] == nil {
			ids = append(ids, w.ID)
		}
		byID[w.ID] = append(byID[w.ID], i)
	}
	var wg sync.WaitGroup
	next := make(chan string)
	for range min(len(ids), 3) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range next {
				lots, _, err := fetchLots(ctx, m, id, 2, 0)
				if errors.Is(err, errNoItem) {
					err = nil
				}
				var sales []Sale
				covered := 0.0
				if err == nil {
					sales, covered, err = fetchDeep(ctx, m, id, !uneven(id))
				}
				if errors.Is(err, errNoItem) {
					err = nil
				}
				now := time.Now()
				a.mu.Lock()
				if a.gen != gen || a.worth != v {
					a.mu.Unlock()
					continue // уже обвели что-то другое
				}
				s := &itemState{id: id, scanned: now, lots: lots, sales: sales, covered: covered}
				for _, i := range byID[id] {
					w := &v.Items[i]
					if err != nil {
						logf("оценка %s: %v", id, err)
						w.Done, w.Verdict, w.Say, w.Brief = true, "err", "Аукцион не ответил, обведи ещё раз", "аукцион не ответил"
						continue
					}
					unit, ok := a.nowUnit(&Purchase{ID: id, Q: w.Q, Amount: max(w.Amount, 1)}, s, now)
					if !ok {
						// За последние дни продаж мало, поэтому берём все две недели.
						q, _ := quoteLot(Lot{Amount: int32(max(w.Amount, 1)), V: Variant{Q: int16(w.Q)}}, -1, lots, sales,
							quoteOpts{Now: now, Days: deepDays, Covered: covered, MinSales: 3})
						unit = int64(q.Sell)
					}
					w.price(unit, lots, sales, covered, fee, now)
				}
				a.bump()
				a.mu.Unlock()
			}
		}()
	}
	for _, id := range ids {
		next <- id
	}
	close(next)
	wg.Wait()
}

func known(things []bagThing) (n int) {
	for _, t := range things {
		if len(t.IDs) > 0 {
			n++
		}
	}
	return
}

// readAndPrice узнаёт вещи на картинке и спрашивает цены. only и hint как у readBag.
func (a *App) readAndPrice(ctx context.Context, look *worthView, pic *image.RGBA, only image.Rectangle, hint float64) {
	things, ok := readBag(pic, only, hint)
	if hint > 0 && known(things) == 0 {
		// Может, клетки не того размера, какого ждали: например, игра в маленьком окне.
		if t, found := readBag(pic, only, 0); !ok || known(t) > 0 {
			things, ok = t, found
		}
	}
	var err error
	if !ok {
		err = errNoGrid
	}
	logf("обвели вещи: вижу %d, узнал %d", len(things), known(things))
	a.appraise(ctx, look, things, err)
}

// worthNow это копия для страницы и окошка.
func (a *App) worthNow() *worthView {
	if a.worth == nil {
		return nil
	}
	v := *a.worth
	v.Items = append([]worthItem{}, v.Items...)
	return &v
}
