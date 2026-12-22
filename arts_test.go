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
