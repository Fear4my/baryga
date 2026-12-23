package main

import (
	"encoding/json"
	"testing"
	"time"
)

// TestModuleName: ответ настоящего аукциона, слова в нём идут как попало.
func TestModuleName(t *testing.T) {
	read := func(s string) Variant {
		var add map[string]any
		if err := json.Unmarshal([]byte(s), &add); err != nil {
			t.Fatal(err)
		}
		return parseVariant(catOf(moduleID), add)
	}
	v := read(`{"attributes":[{"definitionId":"wiggle_suf","statsRandom":-0.48,"type":1},{"definitionId":"aiming_speed_modifier_pre","statsRandom":-0.85},{"definitionId":"surge","quality":2,"statsRandom":-1.39,"type":2}],"personal_on_get":0,"qlt":2}`)
	if v.Q != 2 || v.Bonus.moduleName() != "Фокусный Люфтящий Пробойник" || v.bonusCount() != 0 {
		t.Error(v, v.Bonus.moduleName(), v.bonusCount())
	}
	if rankName(moduleID, 2) != "stalker" || rankName(moduleID, -1) != "default" {
		t.Error("цвет модуля:", rankName(moduleID, 2), rankName(moduleID, -1))
	}
	if v = read(`{"attributes":[{"definitionId":"new_word_pre"},{"definitionId":"wiggle_suf","type":1},{"definitionId":"surge","type":2}],"qlt":0}`); v.Bonus.moduleName() != "" || v.Bonus == 0 {
		t.Error("незнакомое слово:", v.Bonus.moduleName())
	}
	if d := makeDeal(moduleID, Lot{Buyout: 1, Amount: 1, V: v}, Quote{Sell: 2, PerDay: 1}, 5); d.title() != "Оружейный модуль" {
		t.Error(d.title())
	}
	if len(moduleWords) != 48 {
		t.Error("слов", len(moduleWords))
	}
	if !moduleOf("Горизонтальный Люфтящий Деком...") || !moduleOf("фокусный люфтящий пробойник") || moduleOf("Компрессор") || moduleOf("Угловая рукоятка РК-1") {
		t.Error("имя с экрана")
	}
}

// TestModulePrice: цену берём только у модулей с тем же качеством и третьим словом.
func TestModulePrice(t *testing.T) {
	now := time.Now()
	mod := func(q int, a, b, c string) Variant {
		return Variant{Q: int16(q), Bonus: bonusOf("mod|" + a + "|" + b + "|" + c)}
	}
	first := []string{"recoil_pre", "wiggle_pre", "draw_time_pre", "spread_pre"}
	second := []string{"recoil_suf", "wiggle_suf", "draw_time_suf"}
	var sales []Sale
	for i := range 40 {
		at := stamp(now.Add(-time.Duration(i) * 2 * time.Minute))
		a, b := first[i%4], second[i%3]
		sales = append(sales, Sale{Price: 3500000, Amount: 1, Time: at, V: mod(2, a, b, "sledgehammer")},
			Sale{Price: 135000, Amount: 1, Time: at, V: mod(0, a, b, "sledgehammer")},
			Sale{Price: 900000, Amount: 1, Time: at, V: mod(2, a, b, "berserk")})
	}
	lot := func(price int64, v Variant) Lot {
		return Lot{Buyout: price, Amount: 1, V: v, End: stamp(now.Add(9 * time.Hour))}
	}
	lots := []Lot{
		lot(880000, mod(2, "recoil_pre", "recoil_suf", "berserk")),       // обычная цена, а не втрое дешевле «Перфоратора»
		lot(2000000, mod(2, "recoil_pre", "recoil_suf", "sledgehammer")), // вот этот правда дешёвый
		lot(60000, mod(0, "recoil_pre", "recoil_suf", "gyroscope")),      // таких не продавали, судить не по чему
		lot(60000, Variant{Q: 0}),                                        // имя не пришло
		lot(3600000, mod(2, "wiggle_pre", "wiggle_suf", "sledgehammer")),
	}
	deals := findDeals(moduleID, lots, sales, quoteOpts{Now: now, Days: 3, Covered: .06, MinSales: 5}, 5)
	if len(deals) != 1 || deals[0].Buy != 2000000 || deals[0].SellTotal != 3500000 || !deals[0].Rough || deals[0].title() != "Вертикальный Уходящий Перфоратор" {
		t.Fatalf("%+v", deals)
	}

	// Память прошлых версий имён не знала, и советы из неё неверные.
	dir := t.TempDir()
	a := newApp(dir, "http://127.0.0.1:1")
	a.cfg.ClientID, a.cfg.Secret, a.cfg.Region, a.cfg.Paused = "1", "x", "RU", true
	a.restart()
	defer func() { a.mu.Lock(); a.cancel(); a.mu.Unlock() }()
	a.track(moduleID)
	s := a.st[moduleID]
	s.scanned, s.histAt, s.total, s.covered = now, now, 2, 1
	for i := range 20 {
		s.sales = append(s.sales, Sale{Price: 80000, Amount: 1, Time: stamp(now.Add(-time.Duration(i) * time.Minute))})
	}
	s.lots = []Lot{lot(60000, Variant{}), lot(90000, Variant{})}
	s.deals = []Deal{{ID: moduleID, Key: lotKey(moduleID, s.lots[0]) + "_1", Buy: 60000}}
	a.saveCache()
	a.st[moduleID] = &itemState{id: moduleID}
	a.loadCache()
	if s = a.st[moduleID]; len(s.deals) != 0 || len(s.sales) != 0 || !s.histAt.IsZero() {
		t.Errorf("старая память: %+v", s)
	}

	// Цвет модуля зависит от качества, и фильтр смотрит на него.
	a.cfg.Off, a.cfg.GearRanks = nil, []string{"stalker"}
	if a.skip(moduleID) || !a.chosen(deals[0]) || a.chosen(Deal{ID: moduleID, Q: 0}) {
		t.Error("фильтр по цвету")
	}
}
