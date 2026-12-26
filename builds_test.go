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
			a := bestBuild(&buildWish{Goal: goal}, bags[:12], parts, budget, 1000000)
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
	hold  chan struct{} // пока открыт, аукцион молчит
	lots  map[string][]Lot
	asked map[string]int
	down  bool
}

func (c *artStall) Lots(_ context.Context, id string, off int) ([]Lot, int, error) {
	if c.hold != nil {
		<-c.hold
	}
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
		a.st[id].scanned = now.Add(-90 * time.Second) // больше минуты назад, значит, выбранное надо перепроверить
	}
	a.st[swirl].lots, a.st[swirl].total = m.lots[swirl][:200], len(m.lots[swirl])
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
		s := levelBuild(&buildWish{Goal: goalSpeed}, bags, parts, x.budget, 100000)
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

// По кнопке читаем все артефакты, а обход остального аукциона в это время стоит.
func TestBuildHunt(t *testing.T) {
	now := time.Now()
	swirl, eye, spiral := artByName(t, "Вихрь"), artByName(t, "Змеиный глаз"), artByName(t, "Спираль")
	m := &artStall{lots: map[string][]Lot{}, asked: map[string]int{}, hold: make(chan struct{})}
	lot := func(q, p int16, price int64) Lot {
		return Lot{Buyout: price, Amount: 1, End: stamp(now.Add(20 * time.Hour)), V: Variant{Q: q, P: p}, Pct: int16(tierLow(int(q))*10) + 70}
	}
	for id := range stats.Art {
		m.lots[id] = []Lot{lot(3, 15, 100000)}
	}
	a := newApp(t.TempDir(), "")
	a.market, a.cfg.Overlay = m, false
	a.st = map[string]*itemState{}
	for _, it := range items {
		a.order = append(a.order, it.ID)
		a.st[it.ID] = &itemState{id: it.ID}
	}
	other := a.order[slices.IndexFunc(a.order, func(id string) bool { return catOf(id) != "art" })]
	a.cfg.Favs = []Fav{{ID: other}}
	a.rush = true
	a.st[swirl].scanned, a.st[swirl].lots, a.st[swirl].total = now.Add(-90*time.Second), m.lots[swirl], 1 // обход был тут недавно
	a.st[spiral].scanned, a.st[spiral].lots, a.st[spiral].total = now, m.lots[spiral], 900
	a.st[eye].never = true
	a.cfg.Build = buildWish{Goal: goalSpeed, Budget: 5000000, Bag: slices.Sorted(maps.Keys(stats.Bag))[0]}
	if s, _ := a.next(scout); s == nil {
		t.Fatal("обход стоит без причины")
	} else {
		s.busy = false
	}
	if err := a.makeBuild(); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for range 5 {
		if s, dig := a.next(scout); s != nil {
			got[s.id] = !dig
		}
	}
	if len(got) != 1 || !got[other] {
		t.Errorf("пока ищем артефакты, проверять надо только своё: %v", got)
	}
	if !a.rush {
		t.Error("осмотрено ещё не всё")
	}
	for end := now.Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		a.mu.Lock()
		v := a.buildNow()
		a.mu.Unlock()
		if v.Of > 0 {
			want := -2 // Вихрь видели недавно, а Змеиный глаз не продаётся
			for id := range stats.Art {
				if v.Wish.takes(id) {
					want++
				}
			}
			if v.Of != want {
				t.Errorf("читаем %d артефактов, а надо %d", v.Of, want)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("поиск артефактов не начался")
		}
	}
	close(m.hold)
	v := (*buildView)(nil)
	for end := now.Add(60 * time.Second); v == nil || v.Look; time.Sleep(20 * time.Millisecond) {
		a.mu.Lock()
		v = a.buildNow()
		a.mu.Unlock()
		if time.Now().After(end) {
			t.Fatal("подбор не закончился")
		}
	}
	if v.Err != "" || len(v.Sets) == 0 {
		t.Fatalf("сборки нет: %q", v.Err)
	}
	if m.asked[spiral] == 0 || m.asked[eye]+m.asked[raisinID]+m.asked[gumID] != 0 {
		t.Errorf("прочитал не то: %v", m.asked)
	}
	used := false
	for _, it := range v.Sets[0].Items {
		used = used || it.ID == swirl
		if !v.Wish.takes(it.ID) {
			t.Errorf("%s в сборках не носят", nameOf(it.ID))
		}
	}
	if used && m.asked[swirl] == 0 {
		t.Error("Вихрь взял в сборку, а не купили ли его, не проверил")
	}
	if s, _ := a.next(scout); s == nil {
		t.Error("сборка готова, а обход всё ещё стоит")
	}

	// Своего контейнера нет: ищем и его.
	bag := a.cfg.Build.Bag
	m.mu.Lock()
	m.lots[bag] = []Lot{{Buyout: 50000, Amount: 1, End: stamp(now.Add(20 * time.Hour))}}
	m.mu.Unlock()
	a.mu.Lock()
	a.cfg.Build.Bag = ""
	a.mu.Unlock()
	if v = waitBuild(t, a); v.Err != "" || len(v.Sets) == 0 || v.Sets[0].Bag != bag || !v.Sets[0].BagLot {
		t.Errorf("контейнер на аукционе есть, а сборки с ним нет: %q", v.Err)
	}
}

// В сборку идёт только то, что люди носят: изюм по просьбе, а бубльгум никогда.
func TestBuildWorn(t *testing.T) {
	for id, name := range map[string]string{raisinID: "Изюм", gumID: "Бубльгум"} {
		if it := itemByID[id]; it == nil || it.Name != name {
			t.Fatalf("у «%s» другой номер", name)
		}
	}
	for _, c := range []struct {
		goal     string
		ask, has bool
	}{{goalSpeed, false, false}, {goalSpeed, true, true}, {goalCombo, false, false}, {goalCombo, true, true}, {goalFat, true, false}} {
		w := buildWish{Goal: c.goal, Raisin: c.ask}
		if w.takes(raisinID) != c.has {
			t.Errorf("%+v: с изюмом ошибка", c)
		}
		for id, own := range stats.Art {
			if w.takes(id) && own["speed_modifier"] < 0 {
				t.Errorf("%s: %s отнимает скорость, такое не носят", c.goal, nameOf(id))
			}
		}
		if w.takes(gumID) || !w.takes(artByName(t, "Осколок")) || w.takes(artByName(t, "Репях")) || !w.takes(artByName(t, "Черная дыра")) || !w.takes(artByName(t, "Змеиный глаз")) {
			t.Errorf("%+v: берёт не то", c)
		}
		// То, что ставят ради скорости, в жир не идёт.
		for _, name := range []string{"Вихрь", "Спираль", "Гелий", "Браслет", "Нервяк", "Ледяной ежик", "Всполох"} {
			if w.takes(artByName(t, name)) != (c.goal != goalFat) {
				t.Errorf("%s: ошибка с «%s»", c.goal, name)
			}
		}
	}
}

// Жирная сборка, которая не лечится, бесполезна. Первый подбор складывал «Комбо» из
// трёх змеиных глаз, а у них эффективность лечения ниже нуля.
func TestBuildHeals(t *testing.T) {
	if x := healing(10.01, 53.6, 0); math.Abs(x-2.5) > .01 {
		t.Errorf("лечение в секунду %.2f", x)
	}
	if x := healing(0, 50, .4); math.Abs(x-1.1) > .01 {
		t.Errorf("периодическое лечение с эффективностью %.2f", x)
	}
	base, b := dress(bagStats{}, "", 0), dress(bagStats{N: 6, Eff: 97, Prot: 60}, "", 0)
	worth := func(names ...string) float64 {
		var sum [dims]float64
		for _, name := range names {
			p := part{id: artByName(t, name), q: 4, level: 15, pct: 1520}
			p.extra = stats.Extra[p.id]
			p.fill()
			p.pack(b.eff)
			for d := range sum {
				sum[d] += p.sum[d]
			}
		}
		return worthOf(goalCombo, &base, &b, &sum)
	}
	dry := worth("Морозец", "Ледяной ежик", "Юла", "Змеиный глаз", "Змеиный глаз", "Змеиный глаз")
	if good := worth("Атом", "Змеиный глаз", "Солнце", "Гантель", "Гелий", "Опал"); good < dry*1.3 {
		t.Errorf("сборка с лечением %.1f, а без него %.1f", good, dry)
	}
	var parts []part
	for _, id := range slices.Sorted(maps.Keys(stats.Art)) {
		if w := (buildWish{Goal: goalCombo}); !w.takes(id) {
			continue
		}
		for i := range 4 {
			p := part{id: id, q: 4, p: 15, level: 15, pct: 1460 + 30*i, price: 100000, lot: true, n: len(parts), extra: stats.Extra[id]}
			p.fill()
			parts = append(parts, p)
		}
	}
	for _, goal := range []string{goalSpeed, goalCombo, goalFat} {
		z := newPuzzle(goal, base, b, parts, 1000000)
		set, _ := z.solve(1, 400000)
		s := z.count(set).sum
		if h := healing(s[dRegen], s[dEff], s[dMend]); h < 1 || s[dEff] < 10 {
			t.Errorf("%s: лечит %.2f в секунду, эффективность %.1f", goal, h, s[dEff])
		}
		if goal != goalSpeed && (s[dVit] < 4 || s[dBullet] < 25 || s[dRegen] < 1) {
			t.Errorf("%s: живучесть %.1f, пулестойкость %.1f, регенерация %.1f", goal, s[dVit], s[dBullet], s[dRegen])
		}
		// Комбо это жир и чуть-чуть скорости, а не половина на половину.
		if w := s[dWalk]; goal == goalSpeed && w < 10 || goal == goalCombo && (w < 2.5 || w > 9) {
			t.Errorf("%s: скорость %.1f", goal, w)
		}
	}
}

// Лечение брони, аптечек и точные силы дополнительных свойств. Лечат сами Зивка (так
// зовут ZIVCAS M2-C), мастерская Зивка и АО-6, у остальных смотрим, что ничего лишнего.
func TestBuildKits(t *testing.T) {
	for id, mend := range map[string]float64{"m03w7": 3, "g43rp": 3, "ok3q0": 0} {
		b := dress(bagStats{}, id, 15)
		if b.s[dMend] != mend || b.s[dBullet] < 200 {
			t.Errorf("%s: периодическое лечение %v, пулестойкость %v", nameOf(id), b.s[dMend], b.s[dBullet])
		}
	}
	if len(stats.Kit) < 6 {
		t.Fatalf("аптечек всего %d", len(stats.Kit))
	}
	for id, k := range stats.Kit {
		if itemByID[id] == nil || k.Mend < 1 || k.Mend > 20 || k.Time < 3 {
			t.Errorf("странная аптечка %s: %+v", nameOf(id), k)
		}
	}
	// С «ТОПОТом» и без всего остального лечит ровно 10% в секунду.
	stomp := stats.Kit[stompID]
	if x := healing(stomp.Regen, 0, stomp.Mend); nameOf(stompID) != "«ТОПОТ»" || math.Abs(x-10) > .01 {
		t.Errorf("%s лечит %.2f", nameOf(stompID), x)
	}
	for id, want := range map[string]float64{"w4jo": 1.8, "q10k": 1.8, "51l0": 1.4} {
		if v, sure := extraBase(id, "regeneration_bonus"); v != want || !sure {
			t.Errorf("%s: регенерация %v", nameOf(id), v)
		}
	}
	for id, by := range told {
		for key, v := range by {
			if !slices.Contains(stats.Extra[id], key) || !helps(key, v) {
				t.Errorf("%s: свойства %s у него нет", nameOf(id), key)
			}
		}
	}
	w := buildWish{Goal: goalFat, Kit: "нет такой"}
	if w.clamp(); w.Kit != "" {
		t.Error("неизвестная аптечка осталась")
	}
	// Эффективность нужна и под обычной бронёй, и под Зивкой, которая лечит сама.
	gain := func(armor string) float64 {
		base, b := dress(bagStats{}, armor, 15), dress(bagStats{N: 6, Eff: 100, Prot: 78.5}, armor, 15)
		var low, high [dims]float64
		low[dVit], low[dBullet], low[dRegen], low[dEff] = 10, 50, 4, 20
		high = low
		high[dEff] = 60
		return worthOf(goalFat, &base, &b, &high) / worthOf(goalFat, &base, &b, &low)
	}
	if ziv, plain := gain("m03w7"), gain(""); ziv < 1.15 || plain < 1.15 {
		t.Errorf("эффективность 60 вместо 20: под Зивкой лучше в %.2f, без брони в %.2f", ziv, plain)
	}
}

// Формулы: полезное умножаем на проценты, заточку и контейнер, а приведённое
// здоровье это (100 + пулестойкость) на живучесть.
func TestBuildNumbers(t *testing.T) {
	p := part{id: artByName(t, "Браслет"), q: 2, p: 15, level: 15, pct: 1300}
	p.fill()
	p.pack(1.05)
	if x := p.sum[dRun]; math.Abs(x-1.6*1.3*1.3*1.05) > .01 {
		t.Errorf("бег от браслета %.3f", x)
	}
	// На странице написано, откуда взялась скорость: в сумме должно выйти всё.
	const mover = "ok3q0" // «Альбатрос-Перехватчик», он сам даёт 4%
	p = part{id: p.id, q: 2, p: 15, level: 15, pct: 1300, price: 1, lot: true}
	p.fill()
	a := levelBuild(&buildWish{Goal: goalSpeed, Armor: mover, Up: 15}, []bagOffer{{id: "o335"}}, []part{p}, 100, 1000) // «КЗС-2У» гасит почти всё
	if s := a.show(buildWish{Armor: mover, Melee: 7}); math.Abs(100+7+s.WalkBody+s.WalkBag+s.WalkArt-s.Walk) > .001 || s.WalkBody != 4 || s.WalkArt < 1.5 {
		t.Errorf("скорость %.2f, от брони %.2f, от контейнера %.2f, от артефактов %.2f", s.Walk, s.WalkBody, s.WalkBag, s.WalkArt)
	}
	if x := hp(303.03, .89); math.Abs(x-406.6) > .1 {
		t.Errorf("приведённое здоровье %.2f", x)
	}
}

// Поиск артефактов обгоняет обход, но свои лоты и кнопки пропускает вперёд.
func TestHuntQueue(t *testing.T) {
	l := &limiter{budget: 20, window: time.Hour, spare: 8}
	take := func(ctx context.Context) (n int) {
		for {
			ctx, stop := context.WithTimeout(ctx, 20*time.Millisecond)
			err := l.wait(ctx)
			if stop(); err != nil {
				return
			}
			n++
		}
	}
	all := context.Background()
	if a, b, c, d := take(all), take(hunting(urgent(all))), take(dear(all)), take(urgent(all)); a != 12 || b != 2 || c != 2 || d != 4 {
		t.Errorf("обход %d, артефакты %d, свои лоты %d, кнопки %d", a, b, c, d)
	}
}
