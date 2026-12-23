package main

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"sync"
	"time"
)

// Вещи из Особого и Передового кейсов. Пока вещь лежит в кейсе, её много и она
// дешевеет, а когда кейс меняют, она обычно дорожает. Поэтому смотрим на цену за
// несколько месяцев: где сейчас низ, а где верх.

const caseDays = 120 // за сколько дней смотрим

type caseRun struct {
	from  string // когда кейс появился
	name  string
	items []string
}

// caseRuns это составы кейсов из патчноутов EXBO, от новых к старым. В патчноутах
// называют главное, а не всё подряд. Вышел новый кейс, допиши его первой строкой.
var caseRuns = []caseRun{
	{"2026-12-23", "Передовой", []string{"ZIVCAS Sisyphus-6"}}, // остальной состав на картинке
	{"2026-12-02", "Особый", []string{"Комбинезон «Ганимед»", "Бронекостюм «КЗ-4»", "Детектор узкого диапазона «Эльбрус»", "Контейнер «Фарадей»", "АК-308", "ВСК-94"}},
	{"2026-09-02", "Особый", []string{"K15", "Бронекостюм «КЗ-4»", "Детектор узкого диапазона «Эльбрус»", "Контейнер «КРАБ-6»", "HK417", "FN SCAR-H"}},
	{"2026-07-15", "Передовой", []string{"ZIVCAS Sisyphus-6", "FN Five-seveN"}},
	{"2026-06-03", "Особый", []string{"KS-12 Komrad", "Бронескелет «Альбатрос-Перехватчик»", "Контейнер «Берлога-6»", "Cheytac M300", "АК-308"}},
	{"2026-03-18", "Передовой", []string{"Бронескелет «Альбатрос-Перехватчик»", "Детектор узкого диапазона «Эльбрус»", "Детектор широкого диапазона «PIONEER-3»", "IWI Tavor X95", "HK MP7A2"}},
	{"2026-03-04", "Особый", []string{"QBU-191"}},
	{"2025-12-03", "Особый", []string{"Комбинезон «Ганимед»", "Контейнер «КРАБ-6»"}},
}

const caseSeason = 91 * 24 * time.Hour // Особый кейс меняется вместе с сезоном

// caseItem это вещь и кейс, в котором она лежала последний раз.
type caseItem struct {
	id   string
	name string // кейс
	from time.Time
}

var (
	caseOnce    sync.Once
	caseItems   []caseItem
	caseMissing []string // чего ещё нет в базе предметов
)

func loadCases() {
	byName := map[string]string{}
	for _, it := range items {
		if byName[it.Name] == "" && it.Cat != "other" {
			byName[it.Name] = it.ID
		}
	}
	seen := map[string]bool{}
	for _, r := range caseRuns {
		from, _ := time.ParseInLocation("2006-01-02", r.from, time.UTC)
		for _, n := range r.items {
			if seen[n] {
				continue
			}
			seen[n] = true
			if id := byName[n]; id != "" {
				caseItems = append(caseItems, caseItem{id, r.name, from})
			} else {
				caseMissing = append(caseMissing, n)
			}
		}
	}
}

func inCases(id string) bool {
	caseOnce.Do(loadCases)
	return slices.ContainsFunc(caseItems, func(c caseItem) bool { return c.id == id })
}

// casePrice это место нынешней цены между низом и верхом.
type casePrice struct {
	Now     int64   `json:"now"`
	Low     int64   `json:"low"`
	High    int64   `json:"high"`
	Pos     float64 `json:"pos"`   // 0 это низ, 1 это верх
	Trend   float64 `json:"trend"` // на сколько процентов цена ушла за неделю
	Days    int     `json:"days"`  // за сколько дней есть продажи
	Points  []Point `json:"points"`
	Verdict string  `json:"verdict"` // buy, wait, sell, flat, few или пусто
}

type caseView struct {
	casePrice
	ID   string  `json:"id"`
	Case string  `json:"case"`
	From int64   `json:"from"`
	In   bool    `json:"in"`   // лежит в кейсе прямо сейчас
	Gain int64   `json:"gain"` // сколько выйдет, если купить сейчас и продать на верху
	Day  float64 `json:"perDay"`
	Read bool    `json:"read"` // историю уже прочитали
}

// caseOf считает низ и верх. Продаж у редких вещей мало, поэтому складываем их
// по три дня. А у ходовых последние продажи это всего пара часов, и месяцы берём из
// накопленных цен, это past.
func caseOf(id string, lots []Lot, sales []Sale, past []dayCell, now time.Time) casePrice {
	c := casePrice{Points: []Point{}, Verdict: "few"}
	plain := func(v Variant, _ int32) bool { return v.P == 0 } // заточенные стоят своих денег
	var use []Sale
	for _, s := range sales {
		if plain(s.V, 0) && s.Time.Age(now) <= caseDays*24*time.Hour {
			use = append(use, s)
		}
	}
	const step = 3
	parts := make([][]Sale, caseDays/step+1)
	for _, s := range use {
		i := max(int(s.Time.Age(now).Hours()/24/step), 0)
		parts[min(i, len(parts)-1)] = append(parts[min(i, len(parts)-1)], s)
	}
	saved := make([][]dayCell, len(parts))
	for _, c := range past {
		if i := max(int(inDays(now.UnixMilli()-dayStart(c.Day)-dayMs/2)/step), 0); i < len(saved) {
			saved[i] = append(saved[i], c)
		}
	}
	var vs []float64
	for i := len(parts) - 1; i >= 0; i-- {
		p := dropJunk(parts[i])
		v, n := midOf(saved[i])
		if len(p) > n {
			v, n = quantile(units(p), .5), len(p)
		}
		if n >= 3 {
			vs = append(vs, v)
			c.Points = append(c.Points, Point{now.Add(-time.Duration(i*step*24+step*12) * time.Hour).UnixMilli(), int64(v)})
			c.Days = max(c.Days, (i+1)*step)
		}
	}
	if v, ok := livePrice(plain, lots, sales, now); ok {
		c.Now = int64(v)
	}
	if len(vs) < 5 || c.Now == 0 {
		return c
	}
	week := vs[max(len(vs)-3, 0)]
	c.Trend = (float64(c.Now)/week - 1) * 100
	sort.Float64s(vs)
	low, high := quantile(vs, .1), quantile(vs, .9)
	c.Low, c.High = int64(math.Min(low, float64(c.Now))), int64(math.Max(high, float64(c.Now)))
	if c.High > c.Low {
		c.Pos = float64(c.Now-c.Low) / float64(c.High-c.Low)
	}
	switch {
	case high < low*1.12:
		c.Verdict = "flat" // весь размах съест комиссия
	case c.Pos <= .3 && c.Trend < -4:
		c.Verdict = "wait" // дёшево, но ещё падает
	case c.Pos <= .3:
		c.Verdict = "buy"
	case c.Pos >= .8:
		c.Verdict = "sell"
	default:
		c.Verdict = ""
	}
	return c
}

// midOf это обычная цена за несколько дней и по скольким продажам она посчитана.
func midOf(l []dayCell) (float64, int) {
	l = slices.Clone(l)
	slices.SortFunc(l, func(x, y dayCell) int { return cmp.Compare(x.Mid, y.Mid) })
	n, half := 0, 0
	for _, c := range l {
		n += int(c.N)
	}
	for _, c := range l {
		if half += int(c.N); half*2 >= n {
			return float64(c.Mid), n
		}
	}
	return 0, 0
}

func (a *App) caseViews(now time.Time) []caseView {
	caseOnce.Do(loadCases)
	out := []caseView{}
	for _, c := range caseItems {
		s := a.st[c.id]
		if s == nil {
			continue
		}
		v := caseView{casePrice: s.crate, ID: c.id, Case: c.name, From: c.from.UnixMilli(), Day: s.perDay, Read: !s.deepAt.IsZero()}
		if v.Points == nil {
			v.Points = []Point{} // ещё не считали
		}
		v.In = c.name == "Особый" && now.Before(c.from.Add(caseSeason))
		if v.High > 0 {
			v.Gain = netOf(v.High, a.cfg.Fee) - v.Now
		}
		out = append(out, v)
	}
	rank := map[string]int{"buy": 0, "sell": 1, "wait": 2, "": 3, "flat": 4, "few": 5}
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if rank[x.Verdict] != rank[y.Verdict] {
			return rank[x.Verdict] < rank[y.Verdict]
		}
		return x.Pos < y.Pos
	})
	return out
}
