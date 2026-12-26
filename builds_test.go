package main

import (
	"context"
	"errors"
	"maps"
	"math"
	"math/rand"
	"slices"
	"sync"
	"testing"
	"time"
)

func artByName(t *testing.T, name string) string {
	t.Helper()
	for _, it := range items {
		if it.Name == name && it.Cat == "art" {
			return it.ID
		}
	}
	t.Fatalf("нет артефакта %s", name)
	return ""
}

// Настоящая сборка из игры: змеиных глаз три, но юла гасит пси. По худшим числам
// вышло бы 30, а с её процентами 24,8, и контейнер на 60% это держит.
func TestBuildSick(t *testing.T) {
	var sum [dims]float64
	worst := sum
	for _, a := range []struct {
		name string
		pct  int
	}{{"Юла", 1600}, {"Змеиный глаз", 1580}, {"Змеиный глаз", 1580}, {"Змеиный глаз", 1580}, {"Черная дыра", 1550}, {"Гантель", 1600}, {"Полено", 1600}} {
		for i, pct := range []int{a.pct, 0} {
			p := part{id: artByName(t, a.name), q: 4, level: 15, pct: pct}
			p.fill()
			for d := range p.s {
				if i == 0 {
					sum[d] += p.s[d]
				} else {
					worst[d] += p.s[d]
				}
			}
		}
	}
	if math.Abs(sum[dPsy]-24.8) > .1 || math.Abs(sum[dTherm]-12.5) > .1 || sum[dRad] > 0 {
		t.Fatalf("пси %.1f, температура %.1f, радиация %.1f", sum[dPsy], sum[dTherm], sum[dRad])
	}
	b := dress(bagStats{N: 7, Eff: 92.5, Prot: 60}, "", 0)
	if r := b.room(dPsy); math.Abs(r-25) > .01 || sum[dPsy] > r {
		t.Fatalf("в контейнер влезает %.1f", r)
	}
	if worst[dPsy] < 30 {
		t.Fatalf("неизученные надо считать по худшему, вышло %.1f", worst[dPsy])
	}
	if got := hp(340.81, 0); math.Abs(got-440.81) > .01 { // пример из самой игры
		t.Fatalf("приведённое здоровье %.1f", got)
	}
}

func TestStudied(t *testing.T) {
	for _, c := range []struct {
		q    int16
		add  map[string]any
		want int16
	}{{4, map[string]any{"stats_random": 2.0}, 1600}, {4, map[string]any{"stats_random": -2.0}, 1450}, {1, map[string]any{"stats_random": 0.0}, 1075},
		{4, map[string]any{}, 0}, {-1, map[string]any{"stats_random": 1.0}, 0}, {5, map[string]any{"stats_random": 9.0}, 1750}} {
		if got := studied(Variant{Q: c.q}, c.add); got != c.want {
			t.Errorf("%+v: вышло %d", c, got)
		}
	}
}

func someParts(rnd *rand.Rand, ids []string, n int) (out []part) {
	for range n {
		p := part{id: ids[rnd.Intn(len(ids))], q: 1 + rnd.Intn(4), lot: rnd.Intn(5) > 0, price: int64(50000 + rnd.Intn(900000))}
		if p.p = []int{0, 5, 10, 15}[rnd.Intn(4)]; rnd.Intn(3) > 0 {
			p.pct = int(tierLow(p.q)*10) + rnd.Intn(151)
		}
		p.level = p.p
		p.fill()
		out = append(out, p)
	}
	return
}

// На маленьких задачах сверяемся с честным полным перебором.
func TestBuildBest(t *testing.T) {
	var ids []string
	for _, n := range []string{"Юла", "Змеиный глаз", "Черная дыра", "Гантель", "Полено", "Браслет", "Спираль", "Ледяной ежик", "Призма", "Стальной Ежик"} {
		ids = append(ids, artByName(t, n))
	}
	for seed := range int64(24) {
		rnd := rand.New(rand.NewSource(seed))
		goal := []string{goalSpeed, goalFat, goalCombo}[seed%3]
		bag := bagStats{N: 3, Eff: 100, Prot: []float64{60, 78.5, 95}[rnd.Intn(3)]}
		z := newPuzzle(goal, dress(bagStats{}, "", 0), dress(bag, "", 0), someParts(rnd, ids, 20), 900000)
		top := math.Inf(-1)
		for i := -1; i < len(z.parts); i++ {
			for j := i; j < len(z.parts); j++ {
				for k := j; k < len(z.parts); k++ {
					twice := func(a, b int) bool { return z.same(a, b) && z.parts[a].lot }
					if twice(i, j) || twice(j, k) || twice(i, k) {
						continue
					}
					if c := z.count([]int{i, j, k}); z.over(&c) == 0 {
						top = max(top, z.mark(&c))
					}
				}
			}
		}
		set, got := z.solve(1, 60000)
		for s := int64(2); s <= 3; s++ {
			if set2, g := z.solve(s, 60000); g > got {
				set, got = set2, g
			}
		}
		if got < top-1e-6 {
			t.Errorf("%d %s: нашёл %.3f, а лучше %.3f", seed, goal, got, top)
		}
		if c := z.count(set); z.over(&c) != 0 || c.cost > 900000 {
			t.Errorf("%d: сборка вредит или дороже бюджета", seed)
		}
	}
}

// Ни одна сборка не вредит, один лот не продаётся дважды, а контр-артефакты в деле.
func TestBuildRules(t *testing.T) {
	var ids []string
	for id := range stats.Art {
		if itemByID[id] != nil {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	rnd := rand.New(rand.NewSource(5))
	parts := someParts(rnd, ids, 900)
	bagIDs := slices.Sorted(maps.Keys(stats.Bag))
	var bags []bagOffer
	for _, id := range bagIDs {
		bags = append(bags, bagOffer{id: id, price: int64(rnd.Intn(500000))})
	}
	for _, goal := range []string{goalSpeed, goalFat, goalCombo} {
		last := 0.0
		for _, budget := range []int64{600000, 2000000, 6000000} {
			a := bestBuild(goal, "", 0, bags[:12], parts, budget, 1000000)
			if a.set == nil {
				t.Fatalf("%s за %d: сборки нет", goal, budget)
			}
			c, seen := a.z.count(a.set), map[int]bool{}
			if a.z.over(&c) != 0 || c.cost+a.bag.price > budget {
				t.Errorf("%s: вредит или дорого", goal)
			}
			for _, j := range a.set {
				if j < 0 {
					continue
				}
				if p := a.z.parts[j]; p.lot && seen[p.n] {
					t.Errorf("%s: один лот взят дважды", goal)
				}
				seen[a.z.parts[j].n] = true
			}
			w := worthOf(goal, &a.z.base, &a.z.b, &c.sum)
			if w < last {
				t.Errorf("%s: за %d вышло хуже, чем за меньшие деньги: %.1f и %.1f", goal, budget, w, last)
			}
			last = w
		}
	}
}

// artStall это прилавок, где лоты отдают страницами, как на настоящем аукционе.
type artStall struct {
	mu    sync.Mutex
	lots  map[string][]Lot
	asked map[string]int
	down  bool
}

func (c *artStall) Lots(_ context.Context, id string, off int) ([]Lot, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.asked[id]++; c.down {
		return nil, 0, errors.New("не отвечает")
	}
	l := c.lots[id]
	return slices.Clone(l[min(off, len(l)):min(off+pageSize, len(l))]), len(l), nil
}
func (c *artStall) History(context.Context, string, int) ([]Sale, int, error) { return nil, 0, nil }
func (c *artStall) Universe() []string                                        { return nil }
func (c *artStall) Demo() bool                                                { return false }

func waitBuild(t *testing.T, a *App) *buildView {
	t.Helper()
	if err := a.makeBuild(); err != nil {
		t.Fatal(err)
	}
	for range 1200 {
		a.mu.Lock()
		v := a.buildNow()
		a.mu.Unlock()
		if !v.Look {
			return v
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("подбор не закончился")
	return nil
}

func TestBuildLots(t *testing.T) {
	now := time.Now()
	end := stamp(now.Add(20 * time.Hour))
	swirl, hole, eye := artByName(t, "Вихрь"), artByName(t, "Черная дыра"), artByName(t, "Змеиный глаз")
	m := &artStall{lots: map[string][]Lot{}, asked: map[string]int{}}
	lot := func(q, p int16, price int64) Lot {
		return Lot{Buyout: price, Amount: 1, End: end, From: stamp(now.Add(-time.Hour)), V: Variant{Q: q, P: p}, Pct: int16(tierLow(int(q))*10) + 70}
	}
	for i := range 230 { // дешёвых много, а хороший лежит на второй странице
		m.lots[swirl] = append(m.lots[swirl], lot(1, 0, 60000+int64(i)*1000))
	}
	m.lots[swirl] = append(m.lots[swirl], lot(3, 15, 900000))
	mine := lot(4, 15, 700000) // это выставил сам человек
	mine.End = stamp(now.Add(7 * time.Hour))
	gray, soon := lot(0, 15, 1000), lot(4, 15, 2000)
	soon.End = stamp(now.Add(time.Minute))
	m.lots[eye] = []Lot{gray, soon, lot(2, 5, 200000), lot(2, 5, 210000), mine}

	a := newApp(t.TempDir(), "")
	a.market, a.st = m, map[string]*itemState{}
	a.cfg.Overlay = false
	if err := a.makeBuild(); err == nil {
		t.Fatal("ни бюджета, ни баланса, а подбор начался")
	}
	w := a.wallet()
	w.Known, w.Balance = true, 1500000
	w.Purchases = []Purchase{{N: 1, ID: eye, Q: 4, P: 15, Amount: 1, List: 700000, ListAt: now.Add(-time.Hour).UnixMilli(), Ends: int64(mine.End)}}
	for id := range stats.Art {
		a.track(id)
		a.st[id].scanned = now
	}
	a.st[swirl].lots = m.lots[swirl][:200]
	a.st[eye].lots = m.lots[eye][:4]
	a.st[hole].lots = []Lot{lot(4, 15, 50000)} // обход его видел, но лот уже купили
	for i := range 6 {
		a.st[swirl].sales = append(a.st[swirl].sales, Sale{Price: 850000, Amount: 1, Time: stamp(now.Add(-time.Duration(i+1) * time.Hour)), V: Variant{Q: 3, P: 15}})
	}
	var bag string
	for id, b := range stats.Bag {
		if b.N == 3 && b.Prot == 95 && b.Eff == 115 {
			bag = id
		}
	}
	a.cfg.Build = buildWish{Goal: goalCombo, Bag: bag, Melee: 7}
	v := waitBuild(t, a)
	if v.Err != "" || len(v.Sets) == 0 {
		t.Fatalf("сборки нет: %q", v.Err)
	}
	s := v.Sets[0]
	best := false
	for _, it := range s.Items {
		switch {
		case !it.Lot:
			t.Errorf("%s без настоящего лота", nameOf(it.ID))
		case it.ID == hole:
			t.Error("предложил уже купленный лот")
		case it.ID == eye && it.Price == 700000:
			t.Error("предложил купить твой же лот")
		case it.Q < 1 || it.Price == 2000:
			t.Errorf("предложил лишнее: %+v", it)
		}
		best = best || it.ID == swirl && it.Q == 3 && it.P == 15 && it.Pct == 137
	}
	if !best {
		t.Errorf("не нашёл хороший лот на второй странице: %+v", s.Items)
	}
	if s.Cost > 1500000 || s.Walk <= 107 || s.Run <= s.Walk {
		t.Errorf("стоит %d, скорость %.1f, бег %.1f", s.Cost, s.Walk, s.Run)
	}

	// Точит сам: лоты без заточки считаем как +15.
	a.mu.Lock()
	a.cfg.Build.Self, a.cfg.Build.Budget, a.cfg.SharpCost = true, 400000, 10000
	a.mu.Unlock()
	v = waitBuild(t, a)
	if len(v.Sets) == 0 {
		t.Fatalf("сборки нет: %q", v.Err)
	}
	for _, it := range v.Sets[0].Items {
		if it.To != 15 || it.P >= 15 {
			t.Errorf("надо точить до +15: %+v", it)
		}
	}

	// Аукцион лежит: говорим об этом, а не выдумываем.
	a.mu.Lock()
	a.shelves = map[string]rack{}
	a.mu.Unlock()
	m.mu.Lock()
	m.down = true
	m.mu.Unlock()
	if v = waitBuild(t, a); v.Err == "" || len(v.Sets) > 0 {
		t.Errorf("аукцион молчит, а сборка нашлась: %+v", v.Sets)
	}
}

// Проценты лота должны пережить перезапуск программы.
func TestPctKept(t *testing.T) {
	var c cachedItem
	at := map[Variant]uint16{}
	l := packLots(&c, []Lot{{Buyout: 5, Amount: 1, V: Variant{Q: 4, P: 15}, Pct: 1583}}, at)
	if len(l) != 1 || l[0].S != 1583 {
		t.Fatalf("%+v", l)
	}
}

// Та же сборка ещё раз: со всеми по 160% пси не влезает. Тогда подбор берёт те же
// артефакты и говорит, каким понизить проценты.
func TestBuildLowerPct(t *testing.T) {
	var parts []part
	for _, x := range []struct {
		name string
		n    int
	}{{"Юла", 1}, {"Змеиный глаз", 3}, {"Черная дыра", 1}, {"Гантель", 1}, {"Полено", 1}} {
		for range x.n {
			p := part{id: artByName(t, x.name), q: 4, p: 15, level: 15, pct: 1600, price: 100000, lot: true}
			p.fill()
			parts = append(parts, p)
		}
	}
	b := dress(bagStats{N: 7, Eff: 92.5, Prot: 60}, "", 0)
	z := newPuzzle(goalCombo, dress(bagStats{}, "", 0), b, parts, 5000000)
	set, _ := z.solve(1, 300000)
	c, eyes, low := z.count(set), 0, 0
	for _, j := range set {
		if j < 0 {
			t.Fatalf("осталось пустое место: %v", set)
		}
		p := z.parts[j]
		if p.id == artByName(t, "Змеиный глаз") {
			eyes++
		}
		if p.low > 0 {
			if low++; p.low < 1450 || p.low >= p.pct || p.s[dPsy] <= 0 {
				t.Errorf("понизил %s до %d", nameOf(p.id), p.low)
			}
		}
	}
	if z.over(&c) != 0 || c.sum[dPsy] > 25 || c.sum[dPsy] < 23 || eyes != 3 || low == 0 {
		t.Fatalf("пси %.1f, глаз %d, понижено %d", c.sum[dPsy], eyes, low)
	}
}

// Гелий из игры: +15, около 133%. В игре к нему добавлено 0,69 скорости, 1,03
// регенерации и 5 восстановления выносливости.
func TestExtraStats(t *testing.T) {
	he := artByName(t, "Гелий")
	have := func(key string) float64 {
		v, _ := extraBase(he, key)
		return artStat(key, v, 3, 15, 1327, false)
	}
	for key, want := range map[string]float64{"speed_modifier": .69, "regeneration_bonus": 1.03, "stamina_regeneration_bonus": 5} {
		if v := have(key); math.Abs(v-want) > want*.02 {
			t.Errorf("%s: %.2f, а в игре %.2f", key, v, want)
		}
	}
	if v, sure := extraBase(artByName(t, "Чертов еж"), "psycho_accumulation"); v != 0 || sure {
		t.Errorf("понадеялся на неизвестную защиту от заражения: %v", v)
	}
	if got := extraKeys("SPEED_MOD,STAMINA_REGENERATION,PSYCHO_ACC,BULLET_DMG,HEALTH_BONUS"); !slices.Equal(got, []string{"speed_modifier", "stamina_regeneration_bonus", "psycho_accumulation", "bullet_dmg_factor", "health_bonus"}) {
		t.Errorf("названия свойств: %v", got)
	}
	for id, keys := range stats.Extra {
		for _, key := range keys {
			v, _ := extraBase(id, key)
			if known := usual[key] > 0 && !isSick(key); stats.Names[key][0] == "" || v == 0 && known || v != 0 && !helps(key, v) {
				t.Errorf("%s, %s: сила %v, имя %q", nameOf(id), key, v, stats.Names[key][0])
			}
		}
	}
	// Открытое свойство прибавляется к сборке, закрытое нет.
	a := part{id: he, q: 3, p: 5, level: 5, pct: 1327}
	b := a
	b.extra = []string{"speed_modifier"}
	a.fill()
	b.fill()
	if d := b.s[dWalk] - a.s[dWalk]; math.Abs(d-.4*1.327*1.1) > 1e-6 || a.s[dBio] != b.s[dBio] {
		t.Errorf("скорость прибавилась на %.3f", d)
	}
}

// Пока денег хватает, в сборке только +15. Мало денег, тогда +10, и только потом +5.
func TestBuildLevels(t *testing.T) {
	var parts []part
	swirl := artByName(t, "Вихрь")
	for _, x := range []struct {
		p     int
		price int64
	}{{15, 2000000}, {10, 700000}, {5, 200000}, {0, 60000}} {
		for range 4 {
			p := part{id: swirl, q: 2, p: x.p, level: x.p, pct: 1280, price: x.price, lot: true, extra: stats.Extra[swirl][:x.p/5]}
			p.fill()
			parts = append(parts, p)
		}
	}
	bags := []bagOffer{}
	for id, b := range stats.Bag {
		if b.N == 3 && b.Prot == 95 && b.Eff == 115 {
			bags = append(bags, bagOffer{id: id})
			break
		}
	}
	for _, x := range []struct {
		budget int64
		least  int
	}{{50000000, 15}, {6000000, 15}, {2200000, 10}, {700000, 5}, {190000, 0}, {130000, 0}} {
		s := levelBuild(goalSpeed, "", 0, bags, parts, x.budget, 100000)
		if s.set == nil {
			t.Fatalf("за %d ничего не нашёл", x.budget)
		}
		low := 15
		for _, j := range s.set {
			if j >= 0 {
				low = min(low, s.z.parts[j].level)
			}
		}
		if low != x.least || s.holes() > 1 {
			t.Errorf("за %d самая слабая заточка +%d, а ждал +%d, пустых мест %d", x.budget, low, x.least, s.holes())
		}
	}
}
