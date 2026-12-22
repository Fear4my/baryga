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
	a, _ := runBig(t, dir, report("с нуля"))
	a.saveCache()
	runBig(t, dir, report("снова"))
	one, two := at["с нуля"], at["снова"]
	t.Log(one, two)
	// В хвост круга на медленной машине попадают и проверки пустых предметов.
	if one[0] > 4000 {
		t.Errorf("первый круг стоил %d запросов", one[0])
	}
	if two[30] == 0 || two[30] > 300 || two[-1] < one[-1] {
		t.Errorf("после перезапуска сделки нашлись поздно: %v, было %v", two, one)
	}
}

// TestNever: чего на аукционе не бывает, то узнаём один раз и больше не трогаем.
func TestNever(t *testing.T) {
	dir := t.TempDir()
	settled := func(a *App, b *bigMarket) bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, id := range a.order {
			if s := a.st[id]; !a.skip(id) && (s.scanned.IsZero() || s.mute()) {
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

	// Через три дня цены уже забыты, а это нет.
	r, err := os.Open(a.cachePath())
	if err != nil {
		t.Fatal(err)
	}
	z, _ := gzip.NewReader(r)
	var f cacheFile
	if err := gob.NewDecoder(z).Decode(&f); err != nil {
		t.Fatal(err)
	}
	r.Close()
	f.Saved = time.Now().Add(-72 * time.Hour)
	w, _ := os.Create(a.cachePath())
	y := gzip.NewWriter(w)
	gob.NewEncoder(y).Encode(f)
	y.Close()
	w.Close()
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
		got, dig := a.next(false)
		if got != want || dig {
			t.Fatalf("на шаге %d взяли %v, а ждали %v", i, got.id, want.id)
		}
	}
	if s, _ := a.next(false); s != nil {
		t.Error("всё проверено, а мы снова взяли", s.id)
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
	s.histAt, s.scanned, s.covered, s.perDay, s.total = now, now, 2, 9, 5
	want := append([]Sale{}, s.sales...)
	a.mu.Unlock()
	a.saveCache()

	b := mk("RU")
	got := b.st[id]
	if len(got.sales) != 2 || got.sales[0] != want[0] || got.sales[1] != want[1] || got.perDay != 9 || !got.histAt.Equal(now) || !got.scanned.IsZero() {
		t.Fatalf("вспомнил не то: %+v", got)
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
	for n := 0; n < 4000; n++ {
		var lots []Lot
		var sales []Sale
		spread := .02 + r.Float64()*.5
		pick := func() (Variant, int32) {
			return Variant{Q: int16(r.Intn(2)), P: int16(r.Intn(2) * 5)}, []int32{1, 1, 1, 50}[r.Intn(4)]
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
