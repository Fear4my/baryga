package main

import (
	"context"
	"testing"
	"time"
)

func arts(now time.Time, q, p int, every time.Duration, prices ...int64) (out []Sale) {
	for i, v := range prices {
		out = append(out, Sale{Amount: 1, Price: v, Time: stamp(now.Add(-time.Duration(i)*every - time.Minute)), V: Variant{Q: int16(q), P: int16(p)}})
	}
	return
}

func artLot(now time.Time, buy int64, q, p int) Lot {
	return Lot{Amount: 1, Buyout: buy, End: stamp(now.Add(20 * time.Hour)), V: Variant{Q: int16(q), P: int16(p)}}
}

func TestSharp(t *testing.T) {
	now := time.Now()
	id := pickItem(t, "art", "default")
	sales := append(arts(now, 2, 15, 10*time.Hour, 1000000, 1010000, 990000, 1000000, 1000000, 1005000), arts(now, 2, 0, time.Hour, 400000, 410000, 390000)...)
	lots := []Lot{artLot(now, 500000, 2, 0), artLot(now, 300000, 2, 0), artLot(now, 350000, 2, 5), artLot(now, 340000, 2, 0), artLot(now, 200000, 3, 0), artLot(now, 1100000, 2, 15)}
	lots = append(lots, Lot{Amount: 1, Buyout: 1000, End: lots[0].End, V: Variant{Q: 2}, Blocked: true})
	ds := sharpDeals(id, lots, sales, 14, 15, 100000, 5, now)
	if len(ds) != 3 {
		t.Fatal("нужны три самых дешёвых лота нужного качества", len(ds), ds)
	}
	d := ds[0]
	// Продать за миллион, минус 5% комиссии, минус лот за 300 тысяч, минус заточка за 100.
	if d.Buy != 300000 || d.SellTotal != 1000000 || d.Profit != 550000 || d.To != 15 || d.Cost != 100000 || d.ByLots != 0 {
		t.Fatalf("%+v", d)
	}
	if d.Percent != 137.5 {
		t.Fatal("процент считается от всех вложенных денег", d.Percent)
	}
	if ds[1].Buy != 340000 || ds[2].Buy != 350000 || ds[2].P != 5 {
		t.Fatal(ds)
	}
	// Дорогая заточка съедает всю прибыль.
	if x := sharpDeals(id, lots, sales, 14, 15, 700000, 5, now); len(x) != 0 {
		t.Fatal(x)
	}
	// Конкуренты продают +15 дешевле, значит и нам дороже не продать.
	cheap := append(lots, artLot(now, 700000, 2, 15), artLot(now, 700000, 2, 15), artLot(now, 700000, 2, 15))
	if x := sharpDeals(id, cheap, sales, 14, 15, 0, 5, now); x[0].SellTotal != 700000 {
		t.Fatal(x[0])
	}
	// Продаж +15 нет, есть только чужие лоты: берём самый дешёвый и помечаем оценку грубой.
	only := []Lot{artLot(now, 100000, 1, 0), artLot(now, 900000, 1, 15), artLot(now, 600000, 1, 15)}
	x := sharpDeals(id, only, nil, 14, 15, 0, 5, now)
	if len(x) != 1 || x[0].SellTotal != 600000 || !x[0].Rough || x[0].ByLots != 2 {
		t.Fatal(x)
	}
	if x := sharpDeals(id, only[:2], nil, 14, 15, 0, 5, now); len(x) != 0 {
		t.Fatal("по одному чужому лоту цену не узнать", x)
	}
}

func TestSharpBuyAndSell(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.market = newDemo(1)
	a.cfg.SharpCost = 100000
	now := time.Now()
	id := pickItem(t, "art", "default")
	s := &itemState{id: id, scanned: now, covered: 3, deepAt: now, deepCov: 14,
		deep: arts(now, 2, 15, 10*time.Hour, 1000000, 1000000, 1000000, 1000000, 1000000, 1000000),
		lots: []Lot{artLot(now, 300000, 2, 0)}}
	a.st, a.order = map[string]*itemState{id: s}, []string{id}
	a.sharpen(s, now)
	v := a.view()
	if len(v.Sharps) != 1 || !v.Sharps[0].Afford {
		t.Fatal(v.Sharps)
	}
	if _, err := a.buy(v.Sharps[0].Key); err != nil {
		t.Fatal(err)
	}
	if v = a.view(); len(v.Sharps) != 0 || v.Wallet.Balance != 1700000 {
		t.Fatal("баланс и список после покупки", v.Wallet.Balance, v.Sharps)
	}
	h := v.Wallet.Hold[0]
	if h.To != 15 || h.NowUnit != 1000000 || h.NowNet-h.Buy != 550000 {
		t.Fatalf("купленное под заточку ценится как заточенное: %+v", h)
	}
	if gain, err := a.sell(1, 1000000); err != nil || gain != "550000" || a.wallet().Balance != 2650000 || a.wallet().earned() != 550000 {
		t.Fatal(gain, err, a.wallet().Balance, a.wallet().earned())
	}
	a.cfg.ArtRanks = []string{"master"}
	s.lots = []Lot{artLot(now, 310000, 2, 0)}
	if a.sharpen(s, now); len(s.sharps) != 1 || len(a.view().Sharps) != 0 {
		t.Fatal("фильтр по качеству не действует")
	}
}

func TestFarm(t *testing.T) {
	now := time.Now()
	flat := func(id string, usual, today int64) *itemState {
		s := &itemState{id: id, scanned: now, deepAt: now, deepCov: 7}
		for d := 1; d <= 6; d++ {
			for k := 0; k < 5; k++ {
				s.deep = append(s.deep, Sale{Amount: 1, Price: usual, Time: stamp(now.Add(-time.Duration(d*24+k) * time.Hour)), V: Variant{Q: -1}})
			}
		}
		for k := 1; k < 8; k++ {
			s.deep = append(s.deep, Sale{Amount: 1, Price: today, Time: stamp(now.Add(-time.Duration(k) * 20 * time.Minute)), V: Variant{Q: -1}})
		}
		s.farm = farmOf(id, nil, s.long(), now)
		return s
	}
	a := newApp(t.TempDir(), "")
	a.market = newDemo(1)
	a.st = map[string]*itemState{"9dk7y": flat("9dk7y", 100000, 124000), "y409k": flat("y409k", 100000, 104000), "gn976": flat("gn976", 100000, 80000), "dr61j": flat("dr61j", 1000, 9000)}
	up := a.farmNews(now)
	if len(up) != 1 || up[0].ID != "9dk7y" || up[0].Now != 124000 || up[0].Usual != 100000 || up[0].Percent < 23.9 || up[0].Percent > 24.1 {
		t.Fatalf("%+v", up)
	}
	if len(a.cfg.Farm) != 11 {
		t.Fatal("по умолчанию только красный бартер", a.cfg.Farm)
	}
	// Подорожала пара вещей из тайников: это ещё не повод бегать.
	for i, id := range stashList {
		p := int64(1000)
		if i < 3 {
			p = 3000
		}
		a.st[id] = flat(id, 1000, p)
	}
	if up = a.farmNews(now); len(up) != 1 || up[0].Stash {
		t.Fatalf("%+v", up)
	}
	// А теперь почти всё сразу.
	for i, id := range stashList {
		if i%5 != 0 {
			a.st[id] = flat(id, 1000, 1180+int64(i))
		}
	}
	if up = a.farmNews(now); len(up) != 2 || !up[0].Stash || up[0].Percent < 17 || up[0].Percent > 22 || len(up[0].Top) != 3 || up[0].Top[0].Percent < up[0].Top[1].Percent {
		t.Fatalf("%+v", up)
	}
	// Крестик прячет на полсуток и переживает перезапуск.
	a.hideFarm(true)
	if len(a.farmNews(now)) != 0 || len(a.farmNews(now.Add(13*time.Hour))) != 2 || len(loadConfig(a.dir+"/config.json").FarmHide) != 2 {
		t.Fatal("крестик")
	}
	if a.hideFarm(false); len(a.farmNews(now)) != 2 {
		t.Fatal("возврат")
	}
	a.cfg.StashOn = false
	if up = a.farmNews(now); len(up) != 1 || up[0].Stash {
		t.Fatal("тайники выключены")
	}
	// За один день обычную цену не узнать.
	s := &itemState{deepAt: now, deep: []Sale{{Amount: 1, Price: 5, Time: stamp(now.Add(-time.Hour))}}}
	if f := farmOf("9dk7y", nil, s.long(), now); f.Usual != 0 {
		t.Fatal(f)
	}
}

// bigHistory это предмет, который продаётся по штуке в минуту.
type bigHistory struct {
	demoMarket
	now  time.Time
	asks int
}

func (b *bigHistory) History(_ context.Context, _ string, off int) (out []Sale, total int, err error) {
	b.asks++
	for i := off; i < off+pageSize && i < 60000; i++ {
		out = append(out, Sale{Amount: 1, Price: 100, Time: stamp(b.now.Add(-time.Duration(i) * time.Minute))})
	}
	return out, 60000, nil
}

func TestDeepHistory(t *testing.T) {
	b := &bigHistory{now: time.Now()}
	s, covered, err := fetchDeep(context.Background(), b, "x", true)
	if err != nil || covered < deepDays || b.asks > 9 {
		t.Fatal(err, covered, b.asks)
	}
	days := map[int]bool{}
	for _, x := range s {
		days[int(x.Time.Age(b.now).Hours()/24)] = true
	}
	if len(days) < 5 {
		t.Fatal("мало разных дней", days)
	}
}
