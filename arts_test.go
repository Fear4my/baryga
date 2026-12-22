package main

import (
	"testing"
	"time"
)

func TestDemand(t *testing.T) {
	now := time.Now()
	var sales []Sale
	sell := func(q, p int16, price int64, n int) {
		for i := 0; i < n; i++ {
			sales = append(sales, Sale{Amount: 1, Price: price, V: Variant{Q: q, P: p}, Time: stamp(now.Add(-time.Duration(i*13*24/n) * time.Hour))})
		}
	}
	sell(2, 15, 3000000, 42) // три в день
	sell(1, 15, 900000, 14)
	sell(1, 0, 50000, 10)
	sell(1, 10, 1, 5) // передали между своими за рубль
	sell(1, 10, 400000, 8)
	lots := []Lot{{Buyout: 1, V: Variant{Q: 2, P: 15}}, {V: Variant{Q: 2, P: 15}}} // второй без выкупа
	for i := 0; i < 27; i++ {
		lots = append(lots, Lot{Buyout: 4000000, V: Variant{Q: 2, P: 15}})
	}
	for i := 0; i < 300; i++ {
		lots = append(lots, Lot{Buyout: 60000, V: Variant{Q: 1}})
	}
	d := demandOf(sales, countLots(lots), 14, now)
	any, raw, five, ten, done := d[0], d[1], d[2], d[3], d[4]
	if done.Sold != 56 || done.Day != 4 || done.Stock != 28 || done.Wait != 7 || done.Grade != "hot" || done.Q != 2 || done.Price != 3000000 {
		t.Errorf("+15: %+v", done)
	}
	if raw.Grade != "slow" || raw.Stock != 300 || raw.Wait < 400 {
		t.Errorf("продаётся, но завалено: %+v", raw)
	}
	if ten.Sold != 8 || ten.Grade != "ok" || ten.Price != 400000 {
		t.Errorf("+10: %+v", ten)
	}
	if five.Grade != "dead" || five.Wait != -1 || five.Q != -1 {
		t.Errorf("+5: %+v", five)
	}
	if any.Sold != 74 || any.Price != 0 {
		t.Errorf("любая: %+v", any)
	}
	// Не видно всех лотов, значит, судим только по продажам.
	if d := demandOf(sales, nil, 14, now)[4]; d.Stock != -1 || d.Wait != -1 || d.Grade != "hot" {
		t.Errorf("%+v", d)
	}
}

// TestArtPicks: во вкладку попадают только выгодные лоты и только на то, что берут.
func TestArtPicks(t *testing.T) {
	now := time.Now()
	var sales []Sale
	put := func(q, p int16, price int64, perDay float64) {
		for h := 1.0; h < 14*24; h += 24 / perDay {
			sales = append(sales, Sale{Price: price, Amount: 1, V: Variant{Q: q, P: p}, Time: stamp(now.Add(-time.Duration(h * float64(time.Hour))))})
		}
	}
	put(1, 0, 100_000, 10)   // берут хорошо
	put(3, 15, 9_000_000, 1) // дорогой, продаётся раз в день: за три дня продаж мало
	put(2, 0, 100_000, .1)   // никому не нужен
	put(4, 0, 100_000, 3)    // берут, но завален
	lot := func(q, p int16, price int64) Lot {
		return Lot{Buyout: price, Amount: 1, V: Variant{Q: q, P: p}, End: stamp(now.Add(20 * time.Hour))}
	}
	lots := []Lot{lot(1, 0, 60_000), lot(1, 0, 101_000), lot(3, 15, 6_000_000), lot(2, 0, 10_000)}
	for i := 0; i < 90; i++ {
		lots = append(lots, lot(4, 0, 50_000+int64(i)*2000))
	}
	var fresh []Sale
	for _, s := range sales {
		if s.Time.Age(now) < 72*time.Hour {
			fresh = append(fresh, s)
		}
	}
	quick := findDeals("9nd0", lots, fresh, quoteOpts{Now: now, Days: 3, Covered: 3, MinSales: 5}, 5)
	sharp := []Deal{{Key: "z_1", Q: 3, P: 0, To: 15, Buy: 5, Profit: 9}, {Key: "z_2", Q: 2, P: 0, To: 15, Buy: 5, Profit: 9}}
	got := map[string]Deal{}
	for _, d := range artPicks("9nd0", lots, quick, sharp, sales, countLots(lots), 14, 5, 5, now) {
		if d.Profit <= 0 || d.Need == "" || d.NeedDay <= 0 {
			t.Errorf("%+v", d)
		}
		got[itoa(int64(d.Q))+"+"+itoa(int64(d.P))+">"+itoa(int64(d.To))] = d
	}
	if len(got) != 3 || got["1+0>0"].Buy != 60_000 || got["3+15>0"].Buy != 6_000_000 || got["3+0>15"].Key != "z_1" {
		t.Errorf("%+v", got)
	}
	if got["1+0>0"].Need != "hot" || got["3+15>0"].Need != "ok" {
		t.Error(got["1+0>0"].Need, got["3+15>0"].Need)
	}
}
