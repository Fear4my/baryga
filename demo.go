package main

import (
	"context"
	"math"
	"math/rand"
	"sort"
	"sync"
	"time"
)

// Выдуманный аукцион. Нужен, чтобы посмотреть программу без ключа.
// Предметы настоящие, а все цены и лоты придуманы.

type demoItem struct {
	id     string
	base   float64
	perDay float64
	stack  []int32
	art    bool
	up     bool
	lots   []Lot
	sales  []Sale // от новых к старым
	last   time.Time
}

type demoMarket struct {
	mu  sync.Mutex
	rnd *rand.Rand
	m   map[string]*demoItem
	ids []string

	onSales func(id string, offset, total int, sales []Sale)
}

func (d *demoMarket) Demo() bool         { return true }
func (d *demoMarket) Universe() []string { return d.ids }

func newDemo(seed int64) *demoMarket {
	d := &demoMarket{rnd: rand.New(rand.NewSource(seed)), m: map[string]*demoItem{}}
	quota := map[string]int{"art": 36, "weapon": 26, "armor": 16, "ammo": 20, "supply": 20, "attach": 14, "misc": 14, "bags": 8, "other": 6}
	perm := d.rnd.Perm(len(items))
	for _, i := range perm {
		it := items[i]
		if quota[it.Cat] == 0 || it.Icon == "" || it.Odd != 0 {
			continue
		}
		quota[it.Cat]--
		d.add(it)
	}
	return d
}

func (d *demoMarket) add(it Item) {
	rank := map[string]float64{"default": 1, "newbie": 2.6, "stalker": 8, "veteran": 34, "master": 130, "legend": 300}
	x := &demoItem{id: it.ID, stack: []int32{1}}
	r := rank[it.Rank]
	spread := math.Exp(d.rnd.NormFloat64() * 0.45)
	switch it.Cat {
	case "art":
		x.art, x.base, x.perDay = true, 90000*spread, 30+d.rnd.Float64()*70
		if d.rnd.Float64() < .4 {
			x.perDay = 1 + d.rnd.Float64()*5 // никому не нужный, такие тоже бывают
		}
	case "weapon", "armor":
		x.up, x.base, x.perDay = true, 45000*r*spread, 3+d.rnd.Float64()*22
	case "ammo":
		x.base, x.perDay, x.stack = 160*spread*math.Sqrt(r), 60+d.rnd.Float64()*160, []int32{30, 60, 120, 180, 300}
	case "supply":
		x.base, x.perDay, x.stack = 900*spread*math.Sqrt(r), 50+d.rnd.Float64()*120, []int32{1, 5, 10, 20, 50}
	case "misc":
		x.base, x.perDay, x.stack = 2600*spread*math.Sqrt(r), 40+d.rnd.Float64()*90, []int32{1, 5, 10, 25, 50}
	default:
		x.base, x.perDay = 16000*r*spread, 4+d.rnd.Float64()*26
	}
	d.fill(x)
	d.m[it.ID] = x
	d.ids = append(d.ids, it.ID)
}

// ensure придумывает цены предмету, если его ещё нет.
func (d *demoMarket) ensure(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.m[id] == nil && itemByID[id] != nil {
		d.add(*itemByID[id])
	}
}

// take убирает купленный лот с рынка.
func (d *demoMarket) take(id string, lot Lot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if x := d.m[id]; x != nil {
		for i, l := range x.lots {
			if l == lot {
				x.lots = append(x.lots[:i:i], x.lots[i+1:]...)
				return
			}
		}
	}
}

func (d *demoMarket) variant(x *demoItem) (Variant, float64) {
	switch {
	case x.art:
		q := int(math.Min(5, math.Floor(math.Abs(d.rnd.NormFloat64())*1.5)))
		p := []int{0, 0, 0, 5, 10, 15}[d.rnd.Intn(6)]
		return Variant{Q: int16(q), P: int16(p)}, math.Pow(2.6, float64(q)) * (1 + float64(p)/12)
	case x.up:
		p := []int{0, 0, 0, 0, 5, 10}[d.rnd.Intn(6)]
		return Variant{Q: -1, P: int16(p)}, 1 + float64(p)/8
	}
	return Variant{Q: -1}, 1
}

func (d *demoMarket) price(x *demoItem, k, spread float64) float64 {
	return x.base * k * math.Exp(d.rnd.NormFloat64()*spread)
}

func roundPrice(v float64) int64 {
	n := int64(v)
	switch {
	case n > 1000000:
		return n / 10000 * 10000
	case n > 100000:
		return n/1000*1000 - 1
	case n > 1000:
		return n / 100 * 100
	}
	if n < 1 {
		return 1
	}
	return n
}

func (d *demoMarket) newLot(x *demoItem, now time.Time, cheap bool) Lot {
	v, k := d.variant(x)
	amt := x.stack[d.rnd.Intn(len(x.stack))]
	mul := 1.02 + math.Abs(d.rnd.NormFloat64())*0.16
	if cheap {
		mul = 0.58 + d.rnd.Float64()*0.24
	}
	u := x.base * k * mul
	life := time.Duration(1+d.rnd.Intn(47)) * time.Hour
	l := Lot{Amount: amt, Buyout: roundPrice(u * float64(amt)), End: stamp(now.Add(life + time.Duration(d.rnd.Intn(3600))*time.Second)), V: v}
	if x.art && l.End%3 != 0 { // остальные ещё не изучены
		l.Pct = int16(tierLow(int(v.Q))*10) + int16(l.End/1000%151)
	}
	return l
}

func (d *demoMarket) sale(x *demoItem, t time.Time, drift float64) Sale {
	v, k := d.variant(x)
	amt := x.stack[d.rnd.Intn(len(x.stack))]
	return Sale{Amount: amt, Price: roundPrice(d.price(x, k*drift, 0.06) * float64(amt)), Time: stamp(t), V: v}
}

func (d *demoMarket) fill(x *demoItem) {
	now := time.Now()
	n := int(math.Min(900, x.perDay*14))
	wave := inCases(x.id) // вещи из кейсов то взлетают, то падают
	if wave {
		x.perDay = 9
		n = 900
	}
	phase := d.rnd.Float64() * 6
	walk := 0.0
	for i := 0; i < n; i++ {
		walk += d.rnd.NormFloat64() * 0.012
		walk *= 0.995
		age := time.Duration(float64(i) / x.perDay * 24 * float64(time.Hour))
		age += time.Duration(d.rnd.Intn(1800)) * time.Second
		drift := math.Exp(walk)
		if wave {
			drift *= 1 + .3*math.Sin(phase+age.Hours()/24/14)
		}
		x.sales = append(x.sales, d.sale(x, now.Add(-age), drift))
	}
	sort.Slice(x.sales, func(a, b int) bool { return x.sales[a].Time > x.sales[b].Time })
	for i := 0; i < 5+d.rnd.Intn(24); i++ {
		x.lots = append(x.lots, d.newLot(x, now, d.rnd.Float64() < 0.035))
	}
	x.last = now
}

// step оживляет рынок: что-то продаётся, что-то выставляют.
func (d *demoMarket) step(x *demoItem) {
	now := time.Now()
	dt := now.Sub(x.last).Hours() / 24
	x.last = now
	keep := x.lots[:0]
	for _, l := range x.lots {
		fast := x.perDay * dt * 0.15
		if l.Unit() < x.base*0.85 {
			fast *= 6
		}
		if l.End.Before(now) || d.rnd.Float64() < fast {
			x.sales = append([]Sale{{Amount: l.Amount, Price: l.Buyout, Time: stamp(now), V: l.V}}, x.sales...)
			continue
		}
		keep = append(keep, l)
	}
	x.lots = keep
	if d.rnd.Float64() < 0.25 {
		x.lots = append(x.lots, d.newLot(x, now, d.rnd.Float64() < 0.06))
	}
	if len(x.lots) > 60 {
		x.lots = x.lots[len(x.lots)-60:]
	}
	if len(x.sales) > 1000 {
		x.sales = x.sales[:1000]
	}
}

func (d *demoMarket) Lots(ctx context.Context, id string, offset int) ([]Lot, int, error) {
	sleep(ctx, 40*time.Millisecond)
	d.mu.Lock()
	defer d.mu.Unlock()
	x := d.m[id]
	if x == nil {
		return nil, 0, nil
	}
	d.step(x)
	out := append([]Lot(nil), x.lots...)
	sort.Slice(out, func(a, b int) bool { return out[a].Buyout < out[b].Buyout })
	if offset >= len(out) {
		return nil, len(out), nil
	}
	return out[offset:], len(x.lots), nil
}

func (d *demoMarket) History(ctx context.Context, id string, offset int) ([]Sale, int, error) {
	sleep(ctx, 40*time.Millisecond)
	d.mu.Lock()
	defer d.mu.Unlock()
	x := d.m[id]
	if x == nil || offset >= len(x.sales) {
		return nil, 0, nil
	}
	end := min(offset+pageSize, len(x.sales))
	out := append([]Sale(nil), x.sales[offset:end]...)
	if d.onSales != nil {
		d.onSales(id, offset, len(x.sales), out)
	}
	return out, len(x.sales), nil
}
