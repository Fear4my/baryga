package main

import (
	"math"
	"sort"
	"time"
)

// Какие артефакты нужны людям на самом деле. Смотрим не на чужие советы, а на
// продажи: если вещь хорошо собирается в сборки, её разбирают, а если нет, она
// висит на аукционе.

// artLevels это заточки, которые есть смысл продавать. -1 значит «любая».
var artLevels = []int{-1, 0, 5, 10, 15}

// demand это спрос на артефакт одной заточки.
type demand struct {
	Sold  int     `json:"sold"`  // сколько продали за это время
	Day   float64 `json:"day"`   // сколько уходит в день
	Stock int     `json:"stock"` // сколько таких лотов стоит, -1 если не знаем
	Wait  float64 `json:"wait"`  // за сколько дней разберут то, что стоит; -1 если никогда или не знаем
	Grade string  `json:"grade"` // hot, ok, slow, dead
	Q     int     `json:"q"`     // какое качество берут чаще всего
	QDay  float64 `json:"qDay"`
	Price int64   `json:"price"` // и почём
}

type artView struct {
	ID     string   `json:"id"`
	Days   float64  `json:"days"` // за сколько дней посчитано
	Levels []demand `json:"levels"`
}

type kind struct{ Q, P int16 }

// gradeOf решает, нужна ли вещь. Важно и сколько продаётся, и не завалено ли ей всё.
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

// demandOf считает спрос на артефакт. stock может быть nil, если лотов видно не все.
func demandOf(sales []Sale, stock map[kind]int, days float64, now time.Time) []demand {
	days = math.Min(math.Max(days, .25), deepDays)
	by := map[kind][]Sale{}
	for _, s := range sales {
		if s.Time.Age(now).Hours() <= days*24 {
			k := kind{s.V.Q, s.V.P}
			by[k] = append(by[k], s)
		}
	}
	for k, l := range by {
		by[k] = dropJunk(l) // передачи между своими за рубль это не спрос
	}
	out := make([]demand, 0, len(artLevels))
	for _, p := range artLevels {
		d := demand{Stock: -1, Wait: -1, Q: -1}
		perQ := map[int16][]Sale{}
		for k, l := range by {
			if p < 0 || int(k.P) == p {
				d.Sold += len(l)
				perQ[k.Q] = append(perQ[k.Q], l...)
			}
		}
		d.Day = float64(d.Sold) / days
		if stock != nil {
			d.Stock = 0
			for k, n := range stock {
				if p < 0 || int(k.P) == p {
					d.Stock += n
				}
			}
			if d.Sold > 0 {
				d.Wait = float64(d.Stock) / d.Day
			}
		}
		for q, l := range perQ {
			if day := float64(len(l)) / days; day > d.QDay || (day == d.QDay && int(q) < d.Q) {
				d.Q, d.QDay = int(q), day
				d.Price = int64(quantile(units(l), .5))
			}
		}
		if p < 0 {
			d.Price = 0 // у разной заточки цены разные, одна на всех ничего не скажет
		}
		d.Grade = gradeOf(d.Day, math.Max(d.Wait, 0))
		out = append(out, d)
	}
	return out
}

func (a *App) artViews() []artView {
	out := []artView{}
	for _, id := range a.order {
		if s := a.st[id]; catOf(id) == "art" && len(s.need) > 0 && !a.banned(id) {
			out = append(out, artView{id, math.Min(s.deepCov, deepDays), s.need})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// artsLeft это сколько артефактов ещё не посчитано.
func (a *App) artsLeft() (n int) {
	for _, id := range a.order {
		if catOf(id) == "art" && len(a.st[id].need) == 0 && !a.skip(id) {
			n++
		}
	}
	return
}
