package main

import (
	"math"
	"time"
)

// Вкладка «Ликвид»: выгодные лоты на артефакты, которые люди ставят в сборки.
// Остальные тоже продают, но в основном задёшево и на разбор, и с ними легко
// остаться на руках.

type kind struct{ Q, P int16 }

// demand это спрос на один вид артефакта.
type demand struct {
	Day   float64 // сколько уходит в день
	Grade string  // hot, ok, slow, dead
}

// liquid это артефакты, которые нужны людям. Список составили игроки, других в
// «Ликвиде» нет.
var liquid = map[string]bool{
	"kqgy": true, // Браслет
	"wg53": true, // Атом
	"gyq5": true, // Спираль
	"y5k0": true, // Вихрь
	"49zn": true, // Нервяк
	"5r5g": true, // Ледяной ежик
	"kqr0": true, // Гелий
	"5rd1": true, // Стальной Ежик
	"w4jo": true, // Черная дыра
	"g34p": true, // Юла
	"qo06": true, // Трансформатор
	"kqoj": true, // Каблук
	"y5w3": true, // Призма
	"ljn2": true, // Морозец
	"qodk": true, // Бубльгум
	"4lml": true, // Змеиный глаз
	"9n7z": true, // Рубик
	"q10k": true, // Звено
	"7z77": true, // Желе
	"qoq6": true, // Солнце
	"ljpq": true, // Многогранник
	"4lpo": true, // Статик
	"wgr3": true, // Темный кристалл
	"zypm": true, // Золотистая Прима
	"rn1z": true, // Опал
	"ljrj": true, // Радиатор
	"kqp0": true, // Жар-птица
	"j306": true, // Всполох
	"y5yw": true, // Гантель
	"j3p6": true, // Смольник
	"51l0": true, // Харя
	"k3rv": true, // Чертов еж
	"wglp": true, // Ветка Калины
	"kq4v": true, // Темная калина
	"yq3o": true, // Личинка
	"y5jk": true, // Жильник
	"gy06": true, // Ершик
	"5rpq": true, // Янтарник
	"5rwq": true, // Осколок
	"5rg1": true, // Проклятая роза
	"5rzo": true, // Корка
	"gyv6": true, // Роза
}

// artFrom это самое низкое качество, которое ещё носят, если игроки сказали точно.
// Корка и роза полезны только от исключительных, редкие стоят копейки.
var artFrom = map[string]int{"5rzo": 4, "gyv6": 4}

// wornRanks это качества, в которых артефакт носят. Обычные не носит никто, ведь
// есть необычные. А у остальных смотрим, точат ли их: корку редкого качества
// покупают сотнями, но до +15 доводят одну из пятнадцати, а исключительную
// каждую четвёртую.
func wornRanks(sales []Sale) map[int16]bool {
	all, done := map[int16]float64{}, map[int16]float64{}
	for _, s := range sales {
		if all[s.V.Q]++; s.V.P >= 15 {
			done[s.V.Q]++
		}
	}
	out, any := map[int16]bool{}, map[int16]bool{}
	for q, n := range all {
		if q > 0 {
			any[q] = true
			if done[q] >= n*.12 {
				out[q] = true
			}
		}
	}
	if len(out) == 0 {
		return any // не точат совсем, как Рубик, но людям он нужен
	}
	return out
}

// goodPick говорит, показывать ли этот лот в «Ликвиде».
func (a *App) goodPick(s *itemState, d Deal) bool {
	return d.Percent >= a.cfg.ArtPercent && d.Q > 0 && d.Q >= artFrom[s.id] && liquid[s.id]
}

// gradeOf решает, берут ли вещь. Важно и сколько продаётся, и не завалено ли ей всё.
func gradeOf(day, wait float64) string {
	switch {
	case day >= 2 && wait <= 7:
		return "hot"
	case day >= .5 && wait <= 21:
		return "ok"
	case day >= .15:
		return "slow"
	}
	return "dead"
}

// countLots считает, сколько лотов каждого вида стоит на аукционе.
func countLots(lots []Lot) map[kind]int {
	out := map[kind]int{}
	for _, l := range lots {
		if l.Buyout > 0 {
			out[kind{l.V.Q, l.V.P}]++
		}
	}
	return out
}

// wantedKinds это спрос на каждый вид артефакта отдельно: и качество, и заточка.
func wantedKinds(sales []Sale, stock map[kind]int, days float64, now time.Time) map[kind]demand {
	days = math.Min(math.Max(days, .25), deepDays)
	by := map[kind][]Sale{}
	for _, s := range sales {
		if s.Time.Age(now).Hours() <= days*24 {
			k := kind{s.V.Q, s.V.P}
			by[k] = append(by[k], s)
		}
	}
	out := map[kind]demand{}
	for k, l := range by {
		day := float64(len(dropJunk(l))) / days
		wait := 0.0
		if day > 0 {
			wait = float64(stock[k]) / day
		}
		if g := gradeOf(day, wait); g == "hot" || g == "ok" {
			out[k] = demand{Day: day, Grade: g}
		}
	}
	return out
}

// artPicks собирает артефакты, которые выгодно купить и продать как есть: уже
// заточенные или без заточки, но только такие, которые людям правда нужны.
// Лоты под заточку живут в «Сделках». quick это обычные сделки. Дорогие
// артефакты продаются редко, за пару дней продаж не набирается, поэтому их ищем
// ещё и по длинной истории.
func artPicks(id string, lots []Lot, quick []Deal, sales []Sale, stock map[kind]int, days float64, minSales int, fee float64, now time.Time) []Deal {
	need, worn := wantedKinds(sales, stock, days, now), wornRanks(sales)
	if len(need) == 0 {
		return nil
	}
	var out []Deal
	had := map[string]bool{}
	add := func(l []Deal) {
		for _, d := range l {
			_, ok := need[kind{int16(d.Q), int16(d.P)}]
			if !ok || had[d.Key] || !worn[int16(d.Q)] {
				continue
			}
			had[d.Key] = true
			out = append(out, d)
		}
	}
	add(quick)
	add(findDeals(id, lots, sales, quoteOpts{Now: now, Days: deepDays, Covered: days, MinSales: minSales}, fee))
	return out
}
