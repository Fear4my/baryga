package main

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Здесь вся математика выгоды. Сеть и окно сюда не лезут,
// поэтому этот файл удобно читать и проверять отдельно.

// quantile возвращает значение, ниже которого лежит доля q чисел.
// quantile(xs, 0.5) это медиана. Список должен быть отсортирован.
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := q * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	return sorted[lo] + (sorted[hi]-sorted[lo])*(pos-float64(lo))
}

// samePack говорит, что пачки похожего размера, и цену за штуку в них можно сравнивать.
// Десять штук берут дороже, чем пятьдесят: 40 психореагентов Барыч однажды посоветовал
// продать по цене десятка, а рядом 50 штук стоили дешевле всей этой пачки.
func samePack(a, b int32) bool {
	lo, hi := max(min(a, b), 1), max(a, b, 1)
	if lo == 1 {
		return hi == 1
	}
	return float64(hi) <= float64(lo)*packStep
}

const packStep = 1.6

// ceiling это цена за штуку, выше которой просить бесполезно: за те же деньги
// рядом лежит пачка побольше.
func ceiling(lot Lot, self int, lots []Lot) float64 {
	top := math.Inf(1)
	for i, l := range lots {
		if i != self && l.Buyout > 0 && l.Amount > lot.Amount && l.V.like(lot.V) {
			top = math.Min(top, float64(l.Buyout)*.95/float64(max(lot.Amount, 1)))
		}
	}
	return top
}

func units(sales []Sale) []float64 {
	out := make([]float64, 0, len(sales))
	for _, s := range sales {
		out = append(out, s.Unit())
	}
	sort.Float64s(out)
	return out
}

// dropJunk выкидывает продажи за 1 рубль и прочие передачи между своими.
func dropJunk(sales []Sale) []Sale {
	if len(sales) < 4 {
		return sales
	}
	m := quantile(units(sales), 0.5)
	out := make([]Sale, 0, len(sales))
	for _, s := range sales {
		if u := s.Unit(); u >= m/5 && u <= m*5 {
			out = append(out, s)
		}
	}
	return out
}

// Quote это ответ на вопрос «за сколько такой лот реально уйдёт».
type Quote struct {
	Sell   float64 // цена за штуку, по которой выставлять
	Median float64 // обычная цена продажи за штуку
	Capped bool    // цену опустили из-за дешёвых конкурентов
	Rough  bool    // точно таких же продаж мало, оценка грубая
	Sales  int     // на скольких продажах держится оценка
	PerDay float64 // сколько таких лотов продаётся в день
	Ahead  int     // сколько лотов стоит дешевле и уйдёт раньше
	Falls  bool    // цена прямо сейчас валится, верить ей нельзя
}

// lotLag это насколько опаздывают новые лоты: в игре их видно сразу, а официальный
// API показывает только через десять минут (замерили 23 декабря 2026).
const lotLag = 10 * time.Minute

// lately это последние продажи за пару часов, самые новые первыми.
func lately(sales []Sale, now time.Time) []Sale {
	var out []Sale
	for _, s := range sales {
		if s.Time.Age(now) <= 2*time.Hour {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out[:min(len(out), 15)]
}

// quiet говорит, что вещь вдруг перестали покупать: обычно следующую продажу
// столько не ждут. Значит, прежняя цена людей уже не устраивает.
func quiet(sales []Sale, covered float64, now time.Time) bool {
	if len(sales) == 0 {
		return true
	}
	last := sales[0].Time.Age(now)
	for _, s := range sales {
		last = min(last, s.Time.Age(now))
	}
	usual := time.Duration(covered * 24 / float64(len(sales)) * float64(time.Hour))
	return last > max(2*time.Hour, 6*usual)
}

// falling говорит, что цена валится: за последние минуты такие же вещи одну за другой
// выставляют всё дешевле. Один дешёвый лот или несколько по одной цене это удача, а
// ступеньки вниз это обвал, и в игре уже наверняка есть лоты ещё дешевле.
func falling(kind func(Lot) bool, lots []Lot, base float64, now time.Time) bool {
	floor := base
	var fresh []float64
	for _, l := range lots {
		if l.Buyout <= 0 || l.From == 0 || !kind(l) {
			continue
		}
		if l.From.Age(now) <= lotLag+20*time.Minute {
			fresh = append(fresh, l.Unit())
		} else {
			floor = math.Min(floor, l.Unit())
		}
	}
	sort.Float64s(fresh)
	steps, at := 0, 0.0
	for _, u := range fresh {
		if u < floor*.93 && u > at*1.05 {
			steps, at = steps+1, u
		}
	}
	return steps >= 2
}

// livePrice говорит, почём берут прямо сейчас. Обычная оценка смотрит на
// несколько дней и взлёт замечает поздно, а эта берёт последние продажи.
// Одной дорогой продажи мало: нужно хотя бы три.
func livePrice(pick func(Variant, int32) bool, lots []Lot, sales []Sale, now time.Time) (float64, bool) {
	var use []Sale
	for _, s := range sales {
		if pick(s.V, s.Amount) && s.Time.Age(now) <= 72*time.Hour {
			use = append(use, s)
		}
	}
	use = dropJunk(use)
	sort.SliceStable(use, func(i, j int) bool { return use[i].Time > use[j].Time })
	n := 0
	for n < len(use) && (n < 3 || (n < 15 && use[n].Time.Age(now) <= 6*time.Hour)) {
		n++
	}
	if n < 3 {
		return 0, false
	}
	price := quantile(units(use[:n]), 0.5)
	// Если соседи продают дешевле, по этой цене не возьмут.
	var others []float64
	for _, l := range lots {
		if l.Buyout > 0 && pick(l.V, l.Amount) {
			others = append(others, l.Unit())
		}
	}
	if len(others) > 0 {
		sort.Float64s(others)
		price = math.Min(price, quantile(others, 0.25))
	}
	return price, true
}

type quoteOpts struct {
	Now      time.Time
	Days     float64 // за сколько дней смотрим продажи
	Covered  float64 // сколько дней реально покрывает история
	MinSales int
}

// quoteLot оценивает лот по продажам и по конкурентам.
func quoteLot(lot Lot, self int, lots []Lot, sales []Sale, o quoteOpts) (Quote, bool) {
	cut := o.Now.Add(-time.Duration(o.Days * 24 * float64(time.Hour)))
	module := lot.V.Bonus.concept() != 0
	var exact, loose []Sale
	for _, s := range sales {
		if s.Time.Before(cut) || s.V.Q != lot.V.Q || s.V.P != lot.V.P || (s.V.Bonus.concept() != 0) != module {
			continue
		}
		if float64(s.Amount)*packStep >= float64(lot.Amount) { // в мелких пачках штука дороже, по ним судить нельзя
			loose = append(loose, s)
		}
		if s.V.like(lot.V) && samePack(s.Amount, lot.Amount) {
			exact = append(exact, s)
		}
	}
	exact, loose = dropJunk(exact), dropJunk(loose)

	q := Quote{}
	use := exact
	if len(exact) < o.MinSales {
		if len(loose) < o.MinSales || module { // соседние модули стоят совсем других денег
			return q, false
		}
		use, q.Rough = loose, true
	}
	covered := math.Min(math.Max(o.Covered, 1.0/24), o.Days)
	if module || quiet(use, covered, o.Now) { // первые два слова тоже меняют цену модуля
		q.Rough = true
	}
	us := units(use)
	q.Sales = len(use)
	q.Median = quantile(us, 0.5)
	base := q.Median
	if q.Rough {
		base = quantile(us, 0.25) // не уверены, поэтому считаем осторожно
	}

	// Если за сутки цена просела, верим свежей цене.
	var fresh []Sale
	for _, s := range use {
		if s.Time.Age(o.Now) <= 24*time.Hour {
			fresh = append(fresh, s)
		}
	}
	if len(fresh) >= 5 {
		base = math.Min(base, quantile(units(fresh), 0.5))
	}
	// А после обновления игры она может рухнуть и за час.
	last := lately(use, o.Now)
	if len(last) >= 3 {
		base = math.Min(base, quantile(units(last), 0.5))
	}
	if len(last) < 10 { // если берут каждые десять минут, продажи сами всё скажут
		q.Falls = falling(func(l Lot) bool { return l.V.like(lot.V) && samePack(l.Amount, lot.Amount) }, lots, base, o.Now)
	}

	// Дороже конкурентов не продать.
	var others []float64
	for i, l := range lots {
		if i != self && l.Buyout > 0 && l.V.like(lot.V) && samePack(l.Amount, lot.Amount) {
			others = append(others, l.Unit())
		}
	}
	sort.Float64s(others)
	q.Sell = base
	if len(others) > 0 {
		if top := quantile(others, 0.25); top < base {
			q.Sell, q.Capped = top, true
		}
	}
	if top := ceiling(lot, self, lots); top < q.Sell {
		q.Sell, q.Capped = top, true
	}
	for _, u := range others {
		if u < q.Sell {
			q.Ahead++
		}
	}
	q.PerDay = float64(len(use)) / covered
	return q, true
}

// Deal это лот, который можно купить дешевле, чем он продаётся.
type Deal struct {
	Key       string  `json:"key"`
	Name      string  `json:"name,omitempty"` // своё имя лота, если общее ничего не говорит
	ID        string  `json:"id"`
	Q         int     `json:"q"`
	P         int     `json:"p"`
	Bonus     int     `json:"bonus"`
	Amount    int     `json:"amount"`
	Buy       int64   `json:"buy"`
	SellUnit  int64   `json:"sellUnit"`
	SellTotal int64   `json:"sellTotal"`
	Fee       int64   `json:"fee"`
	Profit    int64   `json:"profit"`
	Percent   float64 `json:"percent"`
	Median    int64   `json:"median"`
	PerDay    float64 `json:"perDay"`
	Hours     float64 `json:"hours"`
	Ahead     int     `json:"ahead"`
	Sales     int     `json:"sales"`
	Rough     bool    `json:"rough"`
	Capped    bool    `json:"capped"`
	Ends      int64   `json:"ends"`
	Found     int64   `json:"found"`
	Afford    bool    `json:"afford"`
	Plan      bool    `json:"plan"`
	Fat       bool    `json:"fat"` // очень выгодный: и в процентах, и в рублях

	// Для заточки: до скольки точить, сколько это стоит и по скольким чужим
	// лотам взята цена, если продаж не нашлось.
	To   int   `json:"to"`
	Cost int64 `json:"cost"`
}

// makeDeal считает прибыль: продажа минус комиссия минус покупка.
func makeDeal(id string, lot Lot, q Quote, feePct float64) Deal {
	unit := int64(math.Floor(q.Sell))
	total := unit * int64(lot.Amount)
	fee := int64(math.Ceil(float64(total) * feePct / 100))
	profit := total - fee - lot.Buyout
	hours := 24 * float64(q.Ahead+1) / math.Max(q.PerDay, 0.01)
	return Deal{
		ID: id, Name: lot.V.Bonus.moduleName(), Q: int(lot.V.Q), P: int(lot.V.P), Bonus: lot.V.bonusCount(), Amount: int(lot.Amount),
		Buy: lot.Buyout, SellUnit: unit, SellTotal: total, Fee: fee, Profit: profit,
		Percent: float64(profit) / float64(lot.Buyout) * 100, Median: int64(q.Median),
		PerDay: q.PerDay, Hours: hours, Ahead: q.Ahead, Sales: q.Sales,
		Rough: q.Rough, Capped: q.Capped, Ends: int64(lot.End),
	}
}

// findDeals проходит по лотам предмета и оставляет те, где есть прибыль.
func findDeals(id string, lots []Lot, sales []Sale, o quoteOpts, feePct float64) []Deal {
	var out []Deal
	seen := map[string]int{}
	for i, l := range lots {
		if l.Buyout <= 0 || l.Amount <= 0 || l.Blocked || l.End.Left(o.Now) < 2*time.Minute {
			continue
		}
		q, ok := quoteLot(l, i, lots, sales, o)
		if !ok || q.Sell <= 0 || q.Falls {
			continue
		}
		d := makeDeal(id, l, q, feePct)
		if d.Profit <= 0 || d.Percent < 1 {
			continue
		}
		k := lotKey(id, l)
		seen[k]++
		d.Key = k + "_" + itoa(int64(seen[k]))
		out = append(out, d)
	}
	return out
}

// title это имя, под которым лот видно в игре.
func (d Deal) title() string { return titleOf(d.ID, d.Name) }

func titleOf(id, name string) string {
	if name != "" {
		return name
	}
	return nameOf(id)
}

func lotKey(id string, l Lot) string {
	return strings.Join([]string{id, itoa(int64(l.V.Q)), itoa(int64(l.V.P)), itoa(int64(l.Amount)),
		itoa(l.Buyout), itoa(int64(l.End) / 1000)}, "_")
}

// score показывает, насколько сделка хороша для роста: прибыль важна,
// но если лот будет висеть неделю, деньги всё это время заморожены.
func score(d Deal) float64 {
	s := float64(d.Profit) / (1 + d.Hours/24)
	if d.Rough {
		s *= 0.6
	}
	return s
}

const planMax = 6 // больше шести лотов за раз руками не потянуть

// pickPlan подбирает набор лотов, который за эти деньги даст больше всего.
// Это классическая «задача о рюкзаке»: место в рюкзаке это деньги.
func pickPlan(deals []Deal, money int64) []int {
	if money <= 0 {
		return nil
	}
	// Сначала пробуем не вкладывать в один лот больше половины денег:
	// если он зависнет, остальные продолжат крутиться. Но когда один крупный
	// лот заметно выгоднее россыпи, берём его.
	best := knapsack(deals, money, money/2)
	if all := knapsack(deals, money, money); planScore(deals, all) > planScore(deals, best)*1.2 {
		best = all
	}
	return best
}

func planScore(deals []Deal, idx []int) (s float64) {
	for _, i := range idx {
		s += score(deals[i])
	}
	return
}

func knapsack(deals []Deal, money, maxOne int64) []int {
	type cand struct {
		i int
		s float64
	}
	var cs []cand
	perItem := map[string]int{}
	for i, d := range deals {
		if d.Buy <= maxOne && d.Buy > 0 {
			cs = append(cs, cand{i, score(d)})
		}
	}
	sort.Slice(cs, func(a, b int) bool { return cs[a].s > cs[b].s })
	kept := cs[:0]
	for _, c := range cs {
		// Не больше двух одинаковых: если цена упадёт, не упадёт всё сразу.
		if perItem[deals[c.i].ID] < 2 {
			perItem[deals[c.i].ID]++
			kept = append(kept, c)
		}
		if len(kept) == 80 {
			break
		}
	}
	cs = kept
	if len(cs) == 0 {
		return nil
	}
	const steps = 500
	cell := float64(money) / steps
	w := make([]int, len(cs))
	for i, c := range cs {
		w[i] = int(math.Ceil(float64(deals[c.i].Buy) / cell)) // вверх, чтобы точно хватило денег
	}
	// val[k][m]: лучший счёт, если взять ровно не больше k лотов на m шагов денег
	val := make([][]float64, planMax+1)
	for k := range val {
		val[k] = make([]float64, steps+1)
	}
	take := make([]bool, len(cs)*(planMax+1)*(steps+1))
	at := func(i, k, m int) int { return (i*(planMax+1)+k)*(steps+1) + m }
	for i := range cs {
		for k := planMax; k >= 1; k-- {
			for m := steps; m >= w[i]; m-- {
				if v := val[k-1][m-w[i]] + cs[i].s; v > val[k][m] {
					val[k][m] = v
					take[at(i, k, m)] = true
				}
			}
		}
	}
	var out []int
	k, m := planMax, steps
	for i := len(cs) - 1; i >= 0; i-- {
		if k > 0 && take[at(i, k, m)] {
			out = append(out, cs[i].i)
			m -= w[i]
			k--
		}
	}
	return out
}

// autoMinProfit подбирает порог прибыли под кошелёк: бедному важны
// и пятьсот рублей, а с миллионами на мелочь отвлекаться незачем.
func autoMinProfit(money int64, known bool) int64 {
	if !known {
		return 5000
	}
	p := money / 100
	switch {
	case p < 300:
		return 300
	case p > 200000:
		return 200000
	case p >= 10000:
		return p / 1000 * 1000
	}
	return p / 100 * 100
}

// autoFatProfit это сколько рублей прибыли уже «жирно» при таких деньгах:
// лот должен заметно поднять кошелёк, а не добавить мелочь.
func autoFatProfit(money int64, known bool) int64 {
	if !known {
		return 100000
	}
	p := min(max(money*15/100, 5000), 3000000)
	if p >= 100000 {
		return p / 10000 * 10000
	}
	return p / 1000 * 1000
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
