package main

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func pickItem(t *testing.T, cat, rank string) string {
	for _, it := range items {
		if it.Cat == cat && it.Rank == rank {
			return it.ID
		}
	}
	t.Fatal("нет предмета", cat, rank)
	return ""
}

// Продажи раз в step, от новых к старым.
func soldAt(now time.Time, step time.Duration, prices ...int64) (out []Sale) {
	for i, p := range prices {
		out = append(out, Sale{Amount: 1, Price: p, Time: stamp(now.Add(-time.Duration(i)*step - time.Minute)), V: Variant{Q: -1}})
	}
	return
}

func TestRankFilter(t *testing.T) {
	// Старые настройки без новых полей получают розовое, красное и жёлтое.
	dir := t.TempDir()
	os.WriteFile(dir+"/config.json", []byte(`{"region":"EU","off":["ammo"]}`), 0o600)
	a := newApp(dir, "")
	a.market = newDemo(1)
	a.cfg.Auto, a.cfg.MinProfit, a.cfg.MinPercent = false, 1, 1
	d := func(id string, q int) Deal { return Deal{ID: id, Q: q, Profit: 50000, Percent: 40} }
	for rank, want := range map[string]bool{"default": false, "newbie": false, "stalker": false, "veteran": true, "master": true, "legend": true} {
		for _, cat := range []string{"armor", "weapon", "attach", "bags"} {
			id := pickItem(t, cat, rank)
			if a.wanted(d(id, -1)) != want || a.skip(id) == want {
				t.Error(cat, rank)
			}
		}
		if id := pickItem(t, "supply", rank); !a.wanted(d(id, -1)) {
			t.Error("еду фильтр редкости трогать не должен", rank)
		}
	}
	if a.wanted(d(pickItem(t, "ammo", "master"), -1)) {
		t.Error("выключенная категория видна")
	}
	a.cfg.ArtRanks = []string{"master"}
	art := pickItem(t, "art", "default")
	if a.wanted(d(art, 0)) || !a.wanted(d(art, 4)) || a.skip(art) {
		t.Error("качество артефактов")
	}
	// За чем следишь сам, то видно всегда, пока не попросил спрятать предмет.
	trash := pickItem(t, "bags", "default")
	a.st = map[string]*itemState{}
	if a.setFav(trash, true, -1, -1, 0, 0) != nil || !a.wanted(d(trash, -1)) {
		t.Error("избранное спряталось")
	}
	if a.ban(trash, true) != nil || a.wanted(d(trash, -1)) {
		t.Error("спрятанный предмет виден")
	}
	if a.ban(trash, false) != nil || !a.wanted(d(trash, -1)) || len(a.cfg.Banned) != 0 {
		t.Error("предмет не вернулся")
	}
}

func TestLivePrice(t *testing.T) {
	now := time.Now()
	any := func(Variant, int32) bool { return true }
	old := []int64{1000, 1010, 990, 1000, 1005, 995, 1000, 1000}
	try := func(want float64, ok bool, lots []Lot, prices ...int64) {
		t.Helper()
		if v, got := livePrice(any, lots, soldAt(now, 2*time.Hour, append(prices, old...)...), now); got != ok || v < want*.98 || v > want*1.02 {
			t.Errorf("%v %v, а ждали %v", v, got, want)
		}
	}
	try(1000, true, nil)
	try(1000, true, nil, 3000) // одна дорогая продажа ещё не взлёт
	try(1500, true, nil, 1500, 1510, 1490)
	try(1200, true, []Lot{{Buyout: 1200, Amount: 1}, {Buyout: 1200, Amount: 1}, {Buyout: 9000, Amount: 1}}, 1500, 1510, 1490)
	if _, ok := livePrice(any, nil, soldAt(now, time.Hour, 5, 5), now); ok {
		t.Error("по двум продажам судить рано")
	}
	if _, ok := livePrice(any, nil, soldAt(now.Add(-100*time.Hour), time.Hour, 5, 5, 5, 5), now); ok {
		t.Error("старые продажи не считаются")
	}
}

func TestPriceRise(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.market = newDemo(1)
	id := pickItem(t, "armor", "default") // белое спрятано фильтром, но купленное всё равно под присмотром
	a.st = map[string]*itemState{}
	now := time.Now()
	s := &itemState{id: id, scanned: now, covered: 3}
	a.st[id], a.order = s, []string{id}
	set := func(p int64) {
		s.sales = append(soldAt(now, time.Hour, p, p, p, p, p, p, p), soldAt(now.Add(-24*time.Hour), 2*time.Hour, 1000000, 1000000, 1000000, 1000000, 1000000, 1000000, 1000000)...)
	}
	step := func(p int64, want int) {
		t.Helper()
		set(p)
		was := len(a.alerts)
		a.announce(s, map[string]int64{}, false)
		if len(a.alerts)-was != want {
			t.Fatalf("цена %d: сообщений %d, а ждали %d", p, len(a.alerts)-was, want)
		}
	}
	if _, err := a.own("нет", 0, 0, 1, 5, 0); err == nil {
		t.Fatal("записал несуществующее")
	}
	if _, err := a.own(id, 3, 0, 1, 900000, 0); err != nil {
		t.Fatal(err)
	}
	if a.wallet().Balance != 2000000 || a.wallet().invested() != 900000 {
		t.Fatal("баланс при ручной записи трогать нельзя")
	}
	a.cfg.Paused = false
	s.scanned = time.Time{}
	if n, _ := a.next(watcher); n == nil || n.id != id {
		t.Fatal("купленное не проверяется")
	}
	s.busy, s.scanned = false, now
	step(1000000, 0) // первая цена, от неё и считаем
	if p := a.wallet().Purchases[0]; p.Target != 1000000 || p.Q != -1 {
		t.Fatal(p)
	}
	step(1060000, 0)
	step(1300000, 1)
	step(1300000, 0) // второй раз о том же не говорим
	step(1350000, 0)
	step(1500000, 1)
	step(1000000, 0) // упало
	step(1200000, 1) // и снова взлетело
	al := a.alerts[len(a.alerts)-1]
	if al.N != 1 || al.Text != "Выставляй за "+money(1200000)+", чистыми выйдет +"+money(240000) {
		t.Fatal(al)
	}
	if h := a.view().Wallet.Hold[0]; h.NowUnit != 1200000 || h.Told != 1200000 || h.TellAt != 1320000 {
		t.Fatal(h)
	}
	if len(a.notes) != 3 {
		t.Fatal("в Дискорд ушло не всё", len(a.notes))
	}

	// Своя цена: ждём именно её.
	if a.setGoal(1, 2000000) != nil {
		t.Fatal("цель")
	}
	step(1800000, 0)
	step(2050000, 1)
	was := len(a.alerts)
	if a.setGoal(1, 1900000); len(a.alerts) != was+1 || a.alerts[was].Head != "Дошло до твоей цены" {
		t.Fatal("цена уже такая, а сообщения нет")
	}
	a.setGoal(1, 2000000)
	b := loadConfig(a.dir + "/config.json")
	if p := b.Wallets["demo"].Purchases[0]; p.Goal != 2000000 || p.Told != 2050000 {
		t.Fatal("после перезапуска повторит то же самое", p)
	}
	a.sell(1, 2050000)
	step(4000000, 0) // продано, больше не следим

	// В минус само не советует.
	a.own(id, -1, 0, 1, 9000000, 0)
	step(1000000, 0)
	step(1500000, 0)
	a.sell(2, 5)

	// «Слежу»: сообщить, если дороже.
	a.setFav(id, true, -1, -1, 0, 1400000)
	step(1300000, 0)
	step(1450000, 1)
	step(1450000, 0)
	if v := a.view().Favs[0]; !v.HitUp || v.Live != 1450000 {
		t.Fatal(v)
	}
	step(1000000, 0)
	step(1450000, 1)
}

func TestAlertPicture(t *testing.T) {
	for _, s := range []float64{1, 1.5} {
		img, hits := drawAlert(alert{ID: "9nd0", Q: 5, Head: "Цена взлетела", Short: "Выставляй за 999,99 млрд, чистыми +999,99 млрд и ещё длиннее"}, "black", s)
		for _, h := range hits {
			if !h.r.In(img.Rect) {
				t.Error(h, img.Rect)
			}
		}
	}
}

// Заточенный артефакт стоит в разы дороже, цены смешивать нельзя.
func TestLevels(t *testing.T) {
	a, _ := lotsApp(t)
	id, now := byName(t, "Жар-птица"), time.Now()
	s := &itemState{id: id, scanned: now, covered: 3}
	a.st[id] = s
	for p, price := range map[int16]int64{0: 100000, 10: 300000, 15: 900000} {
		for i := 0; i < 6; i++ {
			s.sales = append(s.sales, Sale{Amount: 1, Price: price, Time: stamp(now.Add(-time.Duration(i+1) * time.Hour)), V: Variant{Q: 1, P: p}})
		}
		s.lots = append(s.lots, Lot{Amount: 1, Buyout: price + 5, End: stamp(now.Add(time.Hour)), V: Variant{Q: 1, P: p}})
	}
	a.setFav(id, true, -1, -1, 0, 0)
	v := a.favView(a.cfg.Favs[0], now)
	if len(v.Levels) != 3 || v.Levels[1] != (level{10, 300000}) || v.Live != 100000 {
		t.Errorf("%+v", v)
	}
	a.setFav(id, true, 1, 15, 0, 0)
	if v := a.favView(a.cfg.Favs[0], now); v.Live != 900000 || v.Market != 900000 || v.Cheapest != 900005 {
		t.Errorf("%+v", v)
	}
	// В настройках прошлых версий заточки нет: значит, любая.
	var f Fav
	if json.Unmarshal([]byte(`{"id":"x","q":2,"below":5}`), &f) != nil || f.P != -1 || f.Q != 2 || f.Below != 5 {
		t.Errorf("%+v", f)
	}
}
