package main

import (
	"math"
	"testing"
	"time"
)

func TestCases(t *testing.T) {
	caseOnce.Do(loadCases)
	if len(caseItems) < 17 || len(caseMissing) > 1 {
		t.Error("вещи из кейсов не нашлись в базе", len(caseItems), caseMissing)
	}
	id, now := byName(t, "Комбинезон «Ганимед»"), time.Now()
	if !inCases(id) || inCases(byName(t, "Реагенты")) {
		t.Error("что в кейсах")
	}
	// Цена ходит волной от 700 тысяч до 1,3 миллиона.
	try := func(want string, size float64, price func(day float64) float64) casePrice {
		t.Helper()
		var sales []Sale
		for h := 2.0; h < 110*24; h += 6 {
			p := 1e6 * (1 + size*price(h/24))
			sales = append(sales, Sale{Price: int64(p), Amount: 1, Time: stamp(now.Add(-time.Duration(h * float64(time.Hour)))), V: Variant{Q: -1}},
				Sale{Price: 9e6, Amount: 1, Time: stamp(now.Add(-time.Duration(h * float64(time.Hour)))), V: Variant{Q: -1, P: 15}}) // заточенный не в счёт
		}
		c := caseOf(id, nil, sales, nil, now)
		if c.Verdict != want || c.Days < 100 || c.Low > c.Now || c.High < c.Now {
			t.Errorf("ждал %q, вышло %+v", want, c)
		}
		return c
	}
	wave := func(phase float64) func(float64) float64 {
		return func(d float64) float64 { return math.Cos((d - phase) / 60 * 2 * math.Pi) }
	}
	if c := try("buy", .3, wave(35)); c.Low < 680000 || c.Low > 760000 || c.High < 1240000 || c.High > 1310000 {
		t.Errorf("%+v", c)
	}
	try("sell", .3, wave(0))
	try("", .3, wave(45)) // посередине
	try("wait", .3, wave(27))
	try("flat", .02, wave(0))
	if c := caseOf(id, nil, soldAt(now, time.Hour, 5, 5, 5, 5), nil, now); c.Verdict != "few" {
		t.Errorf("%+v", c)
	}
}
