package main

import (
	"context"
	"math"
	"slices"
	"sort"
	"time"
)

// Две подсказки, которым нужна длинная история продаж: что купить, заточить
// и продать дороже, и какой бартер сейчас выгодно фармить.

const (
	deepDays = 14            // за сколько дней смотрим
	deepTTL  = 6 * time.Hour // как часто перечитываем
)

// farmList это бартер, который можно и добыть, и продать, от редкого к простому.
var farmList = []string{
	"9dk7y", "y409k", "4k5dr", "gn976", "gn975", "w3zj3", "z30my", "z3ogm", "gnpr5", "4k3qo", "y4y33", // красный
	"dr61j", "34zvl", "gn956", "z301y", "55621", // розовый
	"34z1l", "77oy6", "y40kk", "4k5gr", "q03mj", // синий
}

// stashList это хлам и топливо из тайников и ящиков: то, что крафтерам нужно
// для убежища, а сами они сделать не могут или делают с трудом.
var stashList = []string{
	"g0vn", "z7lk", "5dgo", "y7j0", "3gqkg", "w3923", "03p1", // Канистра с бензином, Канистра с дизелем, Баллон с пропаном, Баллон с метаном, Нестабильная аномальная батарея, Сменный аккумулятор, Газовый баллон
	"klwv", "z7pn", "y7po", "g0gp", "wopo", "40vn", "qvrk", // Нефть, Ткань, Реагенты, Гнилые доски, Перчатки, Аммиак, Борная кислота
	"jl66", "ll41", "rr05", "03v1", "qvwk", "jl26", "ll11", // Защитное снаряжение, Изолента, Дрожжи, Колба с раствором, Клей, Полимеры, Сломанный прибор
	"rr45", "m2g7", "ov50", "npz3", "pry2", "vrld", "prl2", // Асбест, Текстолит, Сковорода, Кастрюля, Пластиковая бутылка, Консервная банка, Кофе
	"7rp7", "6rpy", "kl9v", "1d31", "g02p", "5dp0", "y7mo", // Чеснок, Помидор, Молоко, Банка с фасолью, Банка с горохом, Банка с пшеном, Банка с макаронами
}

func farmDefault() (out []string) {
	for _, id := range farmList {
		if rankName(id, -1) == "master" {
			out = append(out, id)
		}
	}
	return
}

func (a *App) farmed(id string) bool {
	return a.cfg.FarmOn && (slices.Contains(farmList, id) || slices.Contains(stashList, id))
}

// wantsDeep говорит, что предмету нужна длинная история.
func (a *App) wantsDeep(id string) bool {
	return a.farmed(id) || inCases(id) || (a.cfg.SharpOn && catOf(id) == "art" && !a.skip(id))
}

// fetchDeep читает историю за две недели. Заточенные артефакты продаются
// редко, поэтому их читаем подряд. Бартер продаётся тысячами, там берём
// страницы через всё большие промежутки: для обычной цены этого хватает.
func fetchDeep(ctx context.Context, m Market, id string, jump bool) ([]Sale, float64, error) {
	if inCases(id) {
		return fetchSales(ctx, m, id, caseDays, 10)
	}
	if !jump {
		return fetchSales(ctx, m, id, deepDays, 8)
	}
	var all []Sale
	now := time.Now()
	covered := 0.0
	for off, i := 0, 0; i < 9; i++ {
		s, total, err := m.History(ctx, id, off)
		if err != nil {
			return nil, 0, err
		}
		if len(s) == 0 {
			break
		}
		all = append(all, s...)
		for _, x := range s {
			covered = math.Max(covered, x.Time.Age(now).Hours()/24)
		}
		off += max(len(s), off)
		if covered > deepDays || off >= total {
			break
		}
	}
	return all, covered, nil
}

// long это вся известная история: длинная и то, что продалось после неё.
func (s *itemState) long() []Sale {
	if s.deepAt.IsZero() {
		return s.sales
	}
	out := slices.Clone(s.deep)
	for _, x := range s.sales {
		if x.Time.After(s.deepAt) {
			out = append(out, x)
		}
	}
	return out
}

// sharpDeals ищет артефакты, которые выгодно купить, заточить до +to и продать.
// cost это сколько стоит заточить один; берём её целиком, даже если артефакт
// уже чуть-чуть заточен: лучше ошибиться в осторожную сторону.
func sharpDeals(id string, lots []Lot, sales []Sale, covered float64, to int, cost int64, fee float64, now time.Time) []Deal {
	var out []Deal
	for q := range qualityNames {
		done := Variant{Q: int16(q), P: int16(to)}
		var sold []Sale
		for _, s := range sales {
			if s.V.Q == done.Q && s.V.P == done.P && s.Time.Age(now) <= deepDays*24*time.Hour {
				sold = append(sold, s)
			}
		}
		sold = dropJunk(sold)
		var others []float64
		var raw []Lot
		for _, l := range lots {
			switch {
			case l.Buyout <= 0 || l.V.Q != done.Q:
			case l.V.P == done.P:
				others = append(others, l.Unit())
			case l.V.P < done.P && !l.Blocked && l.Amount == 1:
				raw = append(raw, l)
			}
		}
		if len(raw) == 0 {
			continue
		}
		sort.Float64s(others)
		// Цена заточенного зависит ещё и от доп. свойств, поэтому берём ниже средней.
		price, byLots := 0.0, 0
		switch {
		case len(sold) >= 3:
			price = quantile(units(sold), .4)
			if len(others) > 0 {
				price = math.Min(price, quantile(others, .25))
			}
		case len(others) >= 2:
			price, byLots = others[0], len(others)
		default:
			continue
		}
		ahead := 0
		for _, u := range others {
			if u < price {
				ahead++
			}
		}
		perDay := float64(len(sold)) / math.Min(math.Max(covered, 1), deepDays)
		sort.SliceStable(raw, func(i, j int) bool { return raw[i].Buyout < raw[j].Buyout })
		for i, l := range raw {
			if i == 3 {
				break // дальше только дороже
			}
			d := makeDeal(id, l, Quote{Sell: price, Median: price, Sales: len(sold), PerDay: perDay, Ahead: ahead, Rough: len(sold) < 5}, fee)
			d.Profit -= cost
			d.Percent = float64(d.Profit) / float64(l.Buyout+cost) * 100
			d.To, d.Cost, d.ByLots = to, cost, byLots
			if d.Profit <= 0 || d.Percent < 1 {
				break
			}
			d.Key = "z_" + lotKey(id, l) + "_" + itoa(int64(i))
			out = append(out, d)
		}
	}
	return out
}

// sharpen пересчитывает заточку одного артефакта.
func (a *App) sharpen(s *itemState, now time.Time) {
	found := map[string]int64{}
	for _, d := range s.sharps {
		found[d.Key] = d.Found
	}
	s.sharps = nil
	if !a.cfg.SharpOn || catOf(s.id) != "art" || s.scanned.IsZero() {
		return
	}
	covered := s.covered
	if !s.deepAt.IsZero() {
		covered = s.deepCov
	}
	s.sharps = sharpDeals(s.id, s.lots, s.long(), covered, a.cfg.SharpTo, a.cfg.SharpCost, a.cfg.Fee, now)
	for i := range s.sharps {
		if t := found[s.sharps[i].Key]; t != 0 {
			s.sharps[i].Found = t
		} else {
			s.sharps[i].Found = now.UnixMilli()
		}
	}
}

func (a *App) wantedSharp(d Deal) bool {
	return !a.skip(d.ID) && slices.Contains(a.cfg.ArtRanks, rankName(d.ID, d.Q)) && a.passes(d)
}

// farmPrice сравнивает, почём берут сейчас, с обычной ценой за прошлые дни.
type farmPrice struct {
	ID      string  `json:"id"`
	Now     int64   `json:"now"`
	Usual   int64   `json:"usual"`
	Percent float64 `json:"percent"` // насколько сейчас дороже
	PerDay  float64 `json:"perDay"`  // сколько лотов уходит в день
}

func farmOf(id string, lots []Lot, sales []Sale, now time.Time) farmPrice {
	f := farmPrice{ID: id}
	if v, ok := livePrice(func(Variant, int32) bool { return true }, lots, sales, now); ok {
		f.Now = int64(v)
	}
	// Для каждого прошлого дня берём среднюю цену, а потом среднюю из дней:
	// так один бурный день не перевесит остальные.
	days := map[int][]Sale{}
	for _, s := range sales {
		if d := int(s.Time.Age(now).Hours() / 24); d >= 1 && d <= deepDays {
			days[d] = append(days[d], s)
		}
	}
	var mids []float64
	for _, l := range days {
		if l = dropJunk(l); len(l) >= 3 {
			mids = append(mids, quantile(units(l), .5))
		}
	}
	if len(mids) < 2 || f.Now == 0 {
		return f
	}
	sort.Float64s(mids)
	f.Usual = int64(quantile(mids, .5))
	if f.Usual > 0 {
		f.Percent = (float64(f.Now)/float64(f.Usual) - 1) * 100
	}
	return f
}

// farmTip это одна подсказка: или про конкретный бартер, или про тайники целиком.
type farmTip struct {
	farmPrice
	Stash bool        `json:"stash"`
	Top   []farmPrice `json:"top"` // что в тайниках подорожало сильнее всего
}

const stashKey = "stash"

// farmNews это то, что сейчас заметно дороже обычного и не закрыто крестиком.
func (a *App) farmNews(now time.Time) []farmTip {
	out := []farmTip{}
	if !a.cfg.FarmOn {
		return out
	}
	open := func(key string) bool { return now.UnixMilli() > a.cfg.FarmHide[key] }
	// Тайники: одна вещь может подорожать случайно, поэтому смотрим на все сразу.
	if a.cfg.StashOn && open(stashKey) {
		if up, all := a.farmPrices(stashList), []float64(nil); len(up) >= 8 {
			for _, f := range up {
				all = append(all, f.Percent)
			}
			sort.Float64s(all)
			if mid := quantile(all, .5); mid >= a.cfg.FarmPercent {
				sort.SliceStable(up, func(i, j int) bool { return up[i].Percent > up[j].Percent })
				out = append(out, farmTip{farmPrice: farmPrice{Percent: mid}, Stash: true, Top: up[:3]})
			}
		}
	}
	var one []farmTip
	for _, f := range a.farmPrices(a.cfg.Farm) {
		if f.Percent >= a.cfg.FarmPercent && open(f.ID) {
			one = append(one, farmTip{farmPrice: f})
		}
	}
	sort.SliceStable(one, func(i, j int) bool { return one[i].Percent > one[j].Percent })
	return append(out, one...)
}

// farmPrices это предметы из списка, для которых уже известна обычная цена.
func (a *App) farmPrices(ids []string) []farmPrice {
	out := []farmPrice{}
	for _, id := range ids {
		if s := a.st[id]; s != nil && s.farm.Usual > 0 {
			f := s.farm
			f.PerDay = s.perDay
			out = append(out, f)
		}
	}
	return out
}

// hideFarm закрывает подсказку крестиком на полсуток или возвращает её.
func (a *App) hideFarm(on bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.cfg.FarmHide == nil {
		a.cfg.FarmHide = map[string]int64{}
	}
	if on {
		for _, f := range a.farmNews(now) {
			key := f.ID
			if f.Stash {
				key = stashKey
			}
			a.cfg.FarmHide[key] = now.Add(12 * time.Hour).UnixMilli()
		}
	} else {
		clear(a.cfg.FarmHide)
	}
	a.save()
	a.bump()
}
