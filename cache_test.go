package main

import (
	"compress/gzip"
	"context"
	"encoding/gob"
	"encoding/json"
	"hash/fnv"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// bigMarket изображает весь аукцион: треть предметов никто не продаёт, у
// остальных спрос очень разный, и у каждого пятнадцатого есть дешёвый лот.
type bigMarket struct {
	sync.Mutex
	hits  int
	first map[string]int // на каком запросе прочитаны лоты предмета
	lots  map[string]int
	hist  map[string]int
	good  map[string]bool
	sold  map[string]bool // раньше не продавали, а теперь начали
}

func (b *bigMarket) kind(id string) (r *rand.Rand, perDay, base float64, dead bool) {
	h := fnv.New64a()
	h.Write([]byte(id))
	r = rand.New(rand.NewSource(int64(h.Sum64())))
	dead = r.Float64() < .33
	x := r.Float64()
	return r, 1 + 400*x*x*x*x, 2000 + 200000*r.Float64(), dead
}

func (b *bigMarket) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	p := strings.Split(q.URL.Path, "/")
	id, what := p[len(p)-2], p[len(p)-1]
	if inCases(id) && len(id)%2 == 1 {
		// Некоторых вещей сервер не знает вовсе.
		b.Lock()
		b.hits++
		b.lots[id]++
		b.Unlock()
		w.WriteHeader(404)
		return
	}
	off, _ := strconv.Atoi(q.URL.Query().Get("offset"))
	r, perDay, base, dead := b.kind(id)
	now := time.Now().UTC()
	b.Lock()
	b.hits++
	if what == "lots" {
		b.lots[id]++
		if b.first[id] == 0 {
			b.first[id] = b.hits
		}
	} else {
		b.hist[id]++
	}
	good := b.good[id]
	dead = dead && !b.sold[id]
	b.Unlock()
	out := map[string]any{"total": 0}
	if !dead && what == "lots" {
		var l []map[string]any
		for i := 0; i < 20; i++ {
			price := base * (1 + float64(i)*.02)
			if i == 0 && good {
				price = base * .6
			}
			l = append(l, map[string]any{"itemId": id, "amount": 1, "startPrice": 1, "buyoutPrice": int64(price),
				"startTime": now.Format(time.RFC3339), "endTime": now.Add(30 * time.Hour).Format(time.RFC3339), "additional": map[string]any{}})
		}
		out = map[string]any{"total": len(l), "lots": l[min(off, len(l)):]}
	}
	if !dead && what == "history" {
		n := int(perDay * 20)
		l := []map[string]any{}
		for i := off; i < min(n, off+200); i++ {
			l = append(l, map[string]any{"amount": 1, "price": int64(base * (.97 + .06*r.Float64())),
				"time": now.Add(-time.Duration(float64(i) / perDay * 24 * float64(time.Hour))).Format(time.RFC3339), "additional": map[string]any{}})
		}
		out = map[string]any{"total": n, "prices": l}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func runBig(t *testing.T, dir string, until func(*App, *bigMarket) bool) (*App, *bigMarket) {
	t.Helper()
	b := &bigMarket{first: map[string]int{}, lots: map[string]int{}, hist: map[string]int{}, good: map[string]bool{}}
	for _, it := range items {
		h := fnv.New32a()
		h.Write([]byte("x" + it.ID))
		b.good[it.ID] = h.Sum32()%15 == 0
	}
	srv := httptest.NewServer(b)
	t.Cleanup(srv.Close)
	a := newApp(dir, srv.URL)
	a.cfg.ClientID, a.cfg.Secret = "1", "x"
	a.cfg.Wallets = map[string]*Wallet{a.cfg.Region: {Known: true, Balance: 50_000_000}}
	a.lim = &limiter{budget: 1 << 30, window: time.Minute}
	a.restart()
	t.Cleanup(func() { a.mu.Lock(); a.cancel(); a.mu.Unlock() })
	for end := time.Now().Add(60 * time.Second); !until(a, b); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("не дождался")
		}
	}
	return a, b
}

func found(a *App) (deals, scanned, total int) {
	v := a.view()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.st {
		for _, d := range s.deals {
			if d.Percent >= a.cfg.MinPercent {
				deals++
			}
		}
	}
	return deals, v.Scanned, v.Total
}

// TestRemember: первый круг дешёвый, а после перезапуска сделки находятся сразу.
func TestRemember(t *testing.T) {
	dir := t.TempDir()
	at := map[string]map[int]int{}
	report := func(name string) func(*App, *bigMarket) bool {
		marks := map[int]int{}
		at[name] = marks
		return func(a *App, b *bigMarket) bool {
			d, s, n := found(a)
			b.Lock()
			h := b.hits
			b.Unlock()
			for _, k := range []int{1, 10, 30, 50} {
				if d >= k && marks[k] == 0 {
					marks[k] = h
				}
			}
			if s >= n {
				marks[0], marks[-1] = h, d
				return true
			}
			return false
		}
	}
	a, first := runBig(t, dir, report("с нуля"))
	was := a.view()
	a.mu.Lock()
	a.cfg.Paused = true
	a.mu.Unlock()
	first.Lock()
	for id, n := range first.lots {
		if n > 10 {
			t.Errorf("%s за первый круг спросили %d раз", id, n)
		}
	}
	first.Unlock()
	a.saveCache()
	one := at["с нуля"]
	t.Log(one)
	// В хвост круга на медленной машине попадают и проверки пустых предметов.
	if one[0] > 4000 {
		t.Errorf("первый круг стоил %d запросов", one[0])
	}

	// Сразу после перезапуска: всё проверено, сделки на месте, запросов почти нет.
	c, b := runBig(t, dir, func(*App, *bigMarket) bool { return true })
	now := c.view()
	b.Lock()
	hits := b.hits
	b.Unlock()
	if now.Scanned != now.Total || now.Total < was.Total-50 || len(now.Deals)+len(now.Small) < len(was.Deals)+len(was.Small)-3 || hits > 60 {
		t.Errorf("после перезапуска проверено %d из %d, сделок %d, а было %d; запросов %d", now.Scanned, now.Total, len(now.Deals)+len(now.Small), len(was.Deals)+len(was.Small), hits)
	}
	c.mu.Lock()
	c.cfg.Paused = true
	c.mu.Unlock()

	// Компьютер выключали на ночь: проверенное помним, но сделки показываем только
	// после новой проверки, и начинаем как раз с них.
	age(t, a.cachePath(), 10*time.Hour)
	marks := map[int]int{}
	d, _ := runBig(t, dir, func(a *App, b *bigMarket) bool {
		v := a.view()
		if v.Scanned != v.Total {
			t.Fatal("забыл проверенное", v.Scanned, v.Total)
		}
		n, _, _ := found(a)
		b.Lock()
		defer b.Unlock()
		if marks[-1] == 0 {
			marks[-1] = n + 1
			marks[-2] = v.Stale
		}
		for _, k := range []int{10, 50} {
			if n >= k && marks[k] == 0 {
				marks[k] = b.hits
			}
		}
		if v.Stale == 0 {
			marks[0] = b.hits
		}
		return v.Stale == 0
	})
	t.Log("утром", marks)
	if marks[-1] > 20 || marks[-2] < 500 || marks[50] == 0 || marks[50] > 400 || marks[0] > 3500 {
		t.Error("утром", marks)
	}
	if n, _, _ := found(d); n < one[-1] {
		t.Error("сделок стало меньше", n, one[-1])
	}
}

// age состаривает файл с памятью, как будто программу закрыли давно.
func age(t *testing.T, path string, by time.Duration) {
	t.Helper()
	r, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	z, _ := gzip.NewReader(r)
	var f cacheFile
	if err := gob.NewDecoder(z).Decode(&f); err != nil {
		t.Fatal(err)
	}
	r.Close()
	f.Saved = f.Saved.Add(-by)
	for id, c := range f.Items {
		c.Scanned = c.Scanned.Add(-by)
		for _, at := range []*time.Time{&c.HistAt, &c.DeepAt} {
			if !at.IsZero() {
				*at = at.Add(-by)
			}
		}
		f.Items[id] = c
	}
	w, _ := os.Create(path)
	y := gzip.NewWriter(w)
	gob.NewEncoder(y).Encode(f)
	y.Close()
	w.Close()
}

// TestNever: чего на аукционе не бывает, то узнаём один раз и больше не трогаем.
func TestNever(t *testing.T) {
	dir := t.TempDir()
	settled := func(a *App, b *bigMarket) bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, id := range a.order {
			if s := a.st[id]; !a.skip(id) && (s.scanned.IsZero() || (s.mute() && !inCases(id))) {
				return false
			}
		}
		return true
	}
	a, b := runBig(t, dir, settled)
	v := a.view()
	dead := 0
	a.mu.Lock()
	for _, id := range a.order {
		_, _, _, d := b.kind(id)
		s := a.st[id]
		if s.never && !d {
			t.Errorf("%s продаётся, а мы решили, что нет", id)
		}
		if s.never {
			dead++
		}
	}
	a.cfg.Paused = true
	a.mu.Unlock()
	if dead < 400 || v.Never != dead || v.Scanned != v.Total {
		t.Fatal(dead, v.Never, v.Scanned, v.Total)
	}
	a.saveCache()

	c, d := runBig(t, dir, settled)
	d.Lock()
	for id := range d.lots {
		if _, _, _, dead := d.kind(id); dead && !c.farmed(id) && !inCases(id) && !c.wantsDeep(id) {
			t.Errorf("%s не продаётся, а его проверили снова", id)
		}
	}
	d.Unlock()
	if w := c.view(); w.Never != dead || w.Total != v.Total {
		t.Fatal(w.Never, w.Total, v.Total)
	}

	t.Logf("не продаётся %d, второй круг за %d запросов", dead, d.hits)

	// Через четыре дня цены уже забыты, а это нет.
	age(t, a.cachePath(), 96*time.Hour)
	e := newApp(dir, "http://127.0.0.1:1")
	e.cfg.ClientID, e.cfg.Secret, e.cfg.Paused = "1", "x", true
	e.restart()
	defer func() { e.mu.Lock(); e.cancel(); e.mu.Unlock() }()
	var id string
	kept := 0
	for x, s := range e.st {
		if s.never {
			kept++
			if !c.wantsDeep(x) {
				id = x
			}
		} else if !s.histAt.IsZero() {
			t.Fatal("старые цены вспоминать нельзя", x)
		}
	}
	if kept != dead {
		t.Error(kept, dead)
	}

	// Проверяем такие раз в неделю, не чаще.
	c.mu.Lock()
	if every := c.interval(c.st[id], false, 0); every != 7*24*time.Hour {
		t.Error("проверяем раз в", every)
	}
	c.mu.Unlock()

	// А если вещь начали продавать, это видно.
	d.Lock()
	d.sold = map[string]bool{id: true}
	d.Unlock()
	c.mu.Lock()
	gen, one := c.gen, c.st[id]
	c.mu.Unlock()
	if err := c.scan(context.Background(), one, gen, false); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if one.never || one.total == 0 {
		t.Error("вещь начали продавать, а мы не заметили")
	}

	// Если аукцион сломался и всем отвечает «пусто», на неделю ничего не решаем.
	var sick *itemState
	for x, s := range c.st {
		if s.never && !c.wantsDeep(x) {
			sick = s
			break
		}
	}
	for _, broken := range []bool{true, false} {
		sick.never, sick.histAt, sick.scanned, c.alive = false, time.Time{}, time.Now(), time.Now()
		if broken {
			c.alive = time.Now().Add(-time.Hour)
		}
		c.mu.Unlock()
		err := c.probe(context.Background(), c.market, sick, gen)
		c.mu.Lock()
		if err != nil || sick.never == broken || sick.scanned.IsZero() != broken {
			t.Error("сломан:", broken, err, sick.never, sick.scanned)
		}
	}
}

// TestOrder: сначала первый круг, потом пустые предметы, мебель в самом конце.
func TestOrder(t *testing.T) {
	a := newApp(t.TempDir(), "http://127.0.0.1:1")
	a.cfg.ClientID, a.cfg.Secret, a.cfg.Paused = "1", "x", true
	a.cfg.FarmOn, a.cfg.StashOn = false, false
	a.restart()
	a.mu.Lock()
	a.cancel()
	// Работники уже запущены. Если снять паузу здесь, один из них может проснуться
	// и забрать предмет раньше проверки. Поэтому берём копию, у неё работников нет.
	// Настройки тоже копируем, иначе пауза снимется и у работников.
	cfg := *a.cfg
	b := newApp(t.TempDir(), "")
	b.cfg, b.market, b.st, b.order = &cfg, a.market, a.st, a.order
	a.mu.Unlock()
	a = b
	a.mu.Lock()
	a.cfg.Paused = false
	now := time.Now()
	var plain, mute, odd, never *itemState
	for _, id := range a.order {
		s := a.st[id]
		if a.skip(id) || a.wantsDeep(id) || a.farmed(id) {
			s.busy = true
			continue
		}
		s.scanned, s.histAt, s.total, s.perDay = now, now, 5, 30
		switch isOdd := itemByID[id].Odd != 0; {
		case isOdd && odd == nil:
			odd, s.scanned, s.histAt = s, time.Time{}, time.Time{}
		case !isOdd && plain == nil:
			plain, s.scanned, s.histAt = s, time.Time{}, time.Time{}
			s.perDay = 0
		case !isOdd && mute == nil:
			mute, s.histAt, s.total, s.perDay = s, time.Time{}, 0, 0
		case !isOdd && never == nil:
			never, s.never, s.total, s.perDay, s.scanned = s, true, 0, 0, now.Add(-20*24*time.Hour)
		}
	}
	odd.perDay = 0
	a.mu.Unlock()
	for i, want := range []*itemState{plain, odd, mute, never} {
		got, dig := a.next(watcher)
		if got != want || dig {
			t.Fatalf("на шаге %d взяли %v, а ждали %v", i, got.id, want.id)
		}
	}
	if s, _ := a.next(watcher); s != nil {
		t.Error("всё проверено, а мы снова взяли", s.id)
	}
}

// TestScouts: сколько бы найденных лотов ни ждало новой проверки, до предметов,
// которых ещё не видели, очередь доходит. Раньше обход из-за этого вставал на
// трети круга.
func TestScouts(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.cfg.FarmOn, a.cfg.StashOn = false, false
	a.market = newAPI("http://127.0.0.1:1", "RU", "1", "2", a.lim)
	a.st = map[string]*itemState{}
	now := time.Now()
	for _, it := range items {
		if s := (&itemState{id: it.ID}); !a.skip(it.ID) && !a.wantsDeep(it.ID) && it.Odd == 0 {
			a.st[it.ID], a.order = s, append(a.order, it.ID)
			switch n := len(a.order); {
			case n <= 200: // выгодный лот, проверить пора давным-давно
				s.scanned, s.histAt, s.total, s.perDay = now.Add(-time.Hour), now, 5, 30
				s.deals = []Deal{{ID: it.ID, Buy: 1000, Profit: 900000, Percent: 50}}
			case n <= 220: // лотов нет, а продают ли вообще, ещё не спросили
				s.scanned = now.Add(-9 * time.Hour)
			}
		}
	}
	if len(a.order) < 300 {
		t.Fatal("мало предметов для проверки", len(a.order))
	}
	// Пока идёт первый круг, помогают и остальные, но первая четвёрка при своём деле.
	if s, _ := a.next(watcher); s == nil || len(s.deals) == 0 {
		t.Error("в первый круг за найденным никто не следит")
	}
	left := len(a.order) - 200
	for i := 0; i < left; i++ {
		who := scout
		if left-i > 20 { // последние двадцать уже видели, это не первый круг
			who = []job{scout, watcher | helper, digger | helper}[i%3]
		}
		s, _ := a.next(who)
		if s == nil || len(s.deals) > 0 {
			t.Fatalf("разведчик бросил новое, когда оставалось %d", left-i)
		}
	}
	if s, _ := a.next(scout); s == nil || len(s.deals) == 0 {
		t.Error("новое кончилось, а разведчик не помогает остальным")
	}
	if s, _ := a.next(watcher | helper); s == nil || len(s.deals) == 0 {
		t.Error("круг кончился, а за найденным никто не следит")
	}

	// После запуска с памятью: сначала прежние находки, потом новое, потом
	// остальное знакомое. Помогают все, кроме первой четвёрки.
	a.started = now
	for i, id := range a.order {
		*a.st[id] = itemState{id: id, scanned: now.Add(-10 * time.Hour), histAt: now.Add(-10 * time.Hour), total: 5, perDay: 30, lucky: i < 5}
		if i >= 5 && i < 10 {
			*a.st[id] = itemState{id: id}
		}
	}
	dear := a.order[len(a.order)-1]
	a.cfg.Favs = []Fav{{ID: dear}}
	if s, _ := a.next(scout); s == nil || s.id != dear {
		t.Error("после запуска избранное должно идти первым")
	}
	for i := range a.order[1:] {
		s, _ := a.next([]job{scout, watcher | helper, digger | helper}[i%3])
		if s == nil || s.lucky != (i < 5) || s.scanned.IsZero() != (i >= 5 && i < 10) {
			t.Fatalf("после запуска на шаге %d взяли не то: %+v", i, s)
		}
	}

	// Своё сторожа проверяют раз в минуту, сколько бы другой работы ни накопилось.
	for i, id := range a.order {
		*a.st[id] = itemState{id: id, scanned: now.Add(-10 * time.Hour), histAt: now, total: 5, perDay: 30, lucky: i%2 == 0}
	}
	a.st[dear].scanned = now.Add(-2 * time.Minute)
	if s, _ := a.next(watcher | helper); s == nil || s.id != dear {
		t.Error("сторож не проверил своё в срок")
	}
	a.st[dear].busy, a.st[dear].scanned = false, now.Add(-20*time.Second)
	if s, _ := a.next(watcher | helper); s == nil || s.id == dear {
		t.Error("своё проверяем чаще, чем надо")
	}

	// Каждые две минуты проверяем только то, что человек увидит на странице.
	s := &itemState{id: "x", histAt: now, scanned: now, perDay: 30, deals: []Deal{{Profit: 100, Percent: 2}}}
	if d := a.interval(s, false, 0); d != 4*time.Minute {
		t.Error("прибыль в два процента никому не видна, а проверяем раз в", d)
	}
	s.deals[0].Percent = 12
	if d := a.interval(s, false, 0); d != 2*time.Minute {
		t.Error("за выгодным лотом надо следить, а проверяем раз в", d)
	}
}

func TestCacheFile(t *testing.T) {
	dir := t.TempDir()
	id := items[0].ID
	now := time.Now()
	mk := func(region string) *App {
		a := newApp(dir, "http://127.0.0.1:1")
		a.cfg.ClientID, a.cfg.Secret, a.cfg.Region = "1", "x", region
		a.cfg.Paused = true
		a.restart()
		t.Cleanup(func() { a.mu.Lock(); a.cancel(); a.mu.Unlock() })
		return a
	}
	a := mk("RU")
	v := Variant{Q: 3, P: 12, Bonus: bonusOf("b,a")}
	a.mu.Lock()
	s := a.st[id]
	s.sales = []Sale{{Price: 100, Time: stamp(now.Add(-time.Hour)), V: v, Amount: 7}, {Price: 90, Time: stamp(now.Add(-2 * time.Hour)), V: Variant{Q: -1}, Amount: 1}}
	for i := range 6 {
		s.sales = append(s.sales, Sale{Price: 90, Time: stamp(now.Add(-time.Duration(3+i) * time.Hour)), V: Variant{Q: -1}, Amount: 1})
	}
	s.histAt, s.scanned, s.covered, s.perDay, s.total = now, now, 2, 9, 5
	s.lots = []Lot{{Buyout: 70, End: stamp(now.Add(time.Hour)), V: v, Amount: 3, Blocked: true},
		{Buyout: 50, From: stamp(now.Add(-time.Hour)), End: stamp(now.Add(time.Hour)), V: Variant{Q: -1}, Amount: 1}}
	s.deals = findDeals(id, s.lots, s.sales, a.opts(s, now), a.cfg.Fee)
	if len(s.deals) != 1 {
		t.Fatal(s.deals)
	}
	deal, lots := s.deals[0], slices.Clone(s.lots)
	want := append([]Sale{}, s.sales...)
	a.mu.Unlock()
	a.saveCache()

	b := mk("RU")
	got := b.st[id]
	if !slices.Equal(got.sales, want) || got.perDay != 9 || !got.histAt.Equal(now) || !got.scanned.Equal(now) ||
		got.total != 5 || !slices.Equal(got.lots, lots) || len(got.deals) != 1 || got.deals[0] != deal {
		t.Fatalf("вспомнил не то: %+v", got)
	}
	if !b.alive.Equal(now) {
		t.Error("забыл, что аукцион только что работал:", b.alive)
	}
	if c := mk("EU"); !c.st[id].histAt.IsZero() {
		t.Error("цены одного региона попали в другой")
	}
	path := a.cachePath()
	raw, _ := os.ReadFile(path)
	os.WriteFile(path, raw[:len(raw)/2], 0o600)
	if c := mk("RU"); !c.st[id].histAt.IsZero() || len(c.order) < 100 {
		t.Error("битый файл не должен ничего портить")
	}
}

// TestPromising: быстрый взгляд на лоты не должен терять ни одной сделки.
func TestPromising(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.restart()
	defer func() { a.mu.Lock(); a.cancel(); a.mu.Unlock() }()
	r := rand.New(rand.NewSource(7))
	now := time.Now()
	yes, no := 0, 0
	for n := 0; n < 12000; n++ {
		var lots []Lot
		var sales []Sale
		spread := .02 + r.Float64()*.5
		pick := func() (Variant, int32) {
			return Variant{Q: int16(r.Intn(2)), P: int16(r.Intn(2) * 5)}, []int32{1, 1, 1, 1, 1, 10, 40, 50}[r.Intn(8)]
		}
		for i := r.Intn(12) + 1; i > 0; i-- {
			v, k := pick()
			lots = append(lots, Lot{Buyout: int64(1000 * float64(k) * (1 + spread*r.Float64())), Amount: k, V: v, End: stamp(now.Add(10 * time.Hour))})
		}
		for i := 0; i < 120; i++ {
			v, k := pick()
			sales = append(sales, Sale{Price: int64(1000 * float64(k) * (1 + spread*r.Float64())), Amount: k, V: v, Time: stamp(now.Add(-time.Duration(i) * time.Hour))})
		}
		ok := a.promising(lots)
		for _, d := range findDeals("x", lots, sales, quoteOpts{Now: now, Days: 7, Covered: 5, MinSales: 5}, a.cfg.Fee) {
			if a.passes(d) || d.Percent >= a.cfg.MinPercent {
				yes++
				if !ok {
					t.Fatalf("потеряли сделку %+v", d)
				}
				break
			}
		}
		if !ok {
			no++
		}
	}
	if yes < 100 || no < 100 {
		t.Errorf("проверка ни о чём: сделок %d, отсеяно %d", yes, no)
	}
}
