package main

import (
	"compress/gzip"
	"encoding/gob"
	"os"
	"slices"
	"strings"
	"time"
)

// Барыч помнит между запусками, что уже узнал: историю продаж и спрос. Лоты
// устаревают за минуты, их всегда спрашиваем заново. Зато круг не начинается с
// нуля: проверенное остаётся проверенным, а освежаем сперва самое полезное.

const (
	cacheVer  = 1
	neverLife = 30 * 24 * time.Hour // сколько помним, что предмет не продаётся
	cacheLife = 3 * 24 * time.Hour
	dealLife  = time.Hour     // сделки старше этого до новой проверки не показываем
	lotsKept  = 100           // столько самых дешёвых лотов помним у каждого предмета
	oldSales  = 6 * time.Hour // так часто перечитываем продажи там, где выгодных лотов не видно
	// Настолько старой истории хватает для первого взгляда после запуска: утром не
	// надо читать всё заново. Прежде чем показать сделку, продажи всё равно освежаем.
	daySales = 24 * time.Hour
)

type cachedSale struct {
	P int64
	T int64
	V uint16 // номер разновидности в Kinds
	N int32
}

type cachedLot struct {
	P, End int64
	From   int64
	V      uint16
	N      int32
	Off    bool
	S      int16 // проценты изученного артефакта, в десятых
}

type cachedKind struct {
	Q, P  int16
	Bonus string
}

type cachedItem struct {
	Kinds            []cachedKind
	Sales, Deep      []cachedSale
	Covered, DeepCov float64
	HistAt, DeepAt   time.Time
	Scanned          time.Time
	PerDay           float64
	Total, Found     int
	Cheapest         int64
	Farm             farmPrice
	Crate            casePrice

	Lots                 []cachedLot
	Deals, Sharps, Picks []Deal
}

type cacheFile struct {
	Ver    int
	Region string
	Saved  time.Time
	Items  map[string]cachedItem
	Never  map[string]time.Time // чего на аукционе не бывает и когда это проверяли
}

// kindOf выдаёт разновидности номер, чтобы не писать её у каждой продажи.
func (c *cachedItem) kindOf(v Variant, at map[Variant]uint16) (uint16, bool) {
	if i, ok := at[v]; ok {
		return i, true
	}
	if len(c.Kinds) > 60000 {
		return 0, false
	}
	at[v] = uint16(len(c.Kinds))
	c.Kinds = append(c.Kinds, cachedKind{v.Q, v.P, v.Bonus.String()})
	return at[v], true
}

func packSales(c *cachedItem, sales []Sale, at map[Variant]uint16) []cachedSale {
	out := make([]cachedSale, 0, len(sales))
	for _, s := range sales {
		if i, ok := c.kindOf(s.V, at); ok {
			out = append(out, cachedSale{s.Price, int64(s.Time), i, s.Amount})
		}
	}
	return out
}

func packLots(c *cachedItem, lots []Lot, at map[Variant]uint16) []cachedLot {
	var out []cachedLot
	for _, l := range lots[:min(len(lots), lotsKept)] {
		if i, ok := c.kindOf(l.V, at); ok {
			out = append(out, cachedLot{l.Buyout, int64(l.End), int64(l.From), i, l.Amount, l.Blocked, l.Pct})
		}
	}
	return out
}

func (c *cachedItem) unpack(sales []cachedSale, kinds []Variant) []Sale {
	if len(sales) == 0 {
		return nil
	}
	out := make([]Sale, 0, len(sales))
	for _, s := range sales {
		if int(s.V) < len(kinds) {
			out = append(out, Sale{Price: s.P, Time: Stamp(s.T), V: kinds[s.V], Amount: s.N})
		}
	}
	return out
}

func (a *App) cachePath() string { return a.dir + "/memory-" + strings.ToLower(a.region) + ".gob.gz" }

// saveCache записывает узнанное. Данные копируем быстро, а сжимаем уже без замка.
func (a *App) saveCache() {
	a.saving.Lock()
	defer a.saving.Unlock()
	a.mu.Lock()
	if a.market == nil || a.market.Demo() {
		a.mu.Unlock()
		return
	}
	type snap struct {
		id string
		s  itemState
		n  int
	}
	var all []snap
	never := map[string]time.Time{}
	for id, s := range a.st {
		if s.never {
			never[id] = s.scanned
			continue
		}
		if !s.scanned.IsZero() || !s.histAt.IsZero() {
			x := snap{id, *s, len(s.deals)}
			// Эти списки меняют на месте, поэтому берём себе копии.
			x.s.deals, x.s.sharps, x.s.picks = slices.Clone(s.deals), slices.Clone(s.sharps), slices.Clone(s.picks)
			all = append(all, x)
		}
	}
	path := a.cachePath()
	f := cacheFile{Ver: cacheVer, Region: a.region, Saved: time.Now(), Items: map[string]cachedItem{}, Never: never}
	a.mu.Unlock()
	if len(all)+len(never) == 0 {
		return
	}
	for _, x := range all {
		s := x.s
		c := cachedItem{Covered: s.covered, DeepCov: s.deepCov, HistAt: s.histAt, DeepAt: s.deepAt, Scanned: s.scanned, PerDay: s.perDay,
			Total: s.total, Found: x.n, Cheapest: s.cheapest, Farm: s.farm, Crate: s.crate}
		at := map[Variant]uint16{}
		c.Sales, c.Deep = packSales(&c, s.sales, at), packSales(&c, s.deep, at)
		if time.Since(s.scanned) < dealLife {
			c.Lots, c.Deals, c.Sharps, c.Picks = packLots(&c, s.lots, at), s.deals, s.sharps, s.picks
		}
		f.Items[x.id] = c
	}
	if err := writeGob(path, f); err != nil {
		logf("память не сохранилась: %v", err)
	}
}

// loadCache вспоминает узнанное в прошлый раз. Вызывается под замком.
func (a *App) loadCache() {
	r, err := os.Open(a.cachePath())
	if err != nil {
		return
	}
	defer r.Close()
	z, err := gzip.NewReader(r)
	if err != nil {
		return
	}
	var f cacheFile
	if gob.NewDecoder(z).Decode(&f) != nil || f.Ver != cacheVer || f.Region != a.region || time.Since(f.Saved) < 0 {
		return
	}
	for id, at := range f.Never {
		if s := a.st[id]; s != nil && time.Since(at) < neverLife {
			s.never, s.scanned, s.histAt = true, at, at
		}
	}
	if time.Since(f.Saved) > cacheLife {
		return // цены устарели, а то, что не продаётся, помним дольше
	}
	n := 0
	for id, c := range f.Items {
		s := a.st[id]
		if s == nil {
			continue
		}
		kinds := make([]Variant, len(c.Kinds))
		for i, k := range c.Kinds {
			kinds[i] = Variant{Q: k.Q, P: k.P, Bonus: bonusOf(k.Bonus)}
			if id == moduleID && k.Bonus == "" {
				// До версии 1.22 все модули были на одно лицо, и цены у них перемешаны.
				c.Deals, c.Sales, c.HistAt = nil, nil, time.Time{}
			}
			if k.Q < 0 && catOf(id) == "art" {
				// Раньше Барыч не знал, что это артефакт. Без качества значит обычный.
				kinds[i].Q, c.Deals, c.Picks = 0, nil, nil
			}
		}
		s.sales, s.covered, s.histAt, s.perDay = c.unpack(c.Sales, kinds), c.Covered, c.HistAt, c.PerDay
		s.deep, s.deepAt, s.deepCov = c.unpack(c.Deep, kinds), c.DeepAt, c.DeepCov
		s.cheapest, s.farm, s.crate, s.lucky = c.Cheapest, c.Farm, c.Crate, c.Found > 0
		if !c.Scanned.IsZero() {
			s.scanned, s.total = c.Scanned, c.Total
		}
		if c.Total > 0 && c.Scanned.After(a.alive) {
			a.alive = c.Scanned // аукцион тогда работал, это нужно знать в probe
		}
		if time.Since(c.Scanned) < dealLife {
			for _, l := range c.Lots {
				if int(l.V) < len(kinds) {
					s.lots = append(s.lots, Lot{Buyout: l.P, From: Stamp(l.From), End: Stamp(l.End), V: kinds[l.V], Amount: l.N, Blocked: l.Off, Pct: l.S})
				}
			}
			s.deals, s.sharps, s.picks = c.Deals, c.Sharps, c.Picks
			// До версии 1.18 тут лежали и лоты под заточку.
			s.picks = slices.DeleteFunc(s.picks, func(d Deal) bool { return d.To > 0 })
		}
		// До версии 1.21 одни и те же продажи записывались по нескольку раз.
		s.sales, _ = firstOnly(s.sales)
		if deep, cut := firstOnly(s.deep); cut {
			s.deep, s.deepAt, s.deepCov, s.picks = deep, time.Time{}, 0, nil
		}
		if len(s.deals) > 0 { // правила с тех пор могли стать строже
			good := findDeals(id, s.lots, s.sales, a.opts(s, c.Scanned), a.cfg.Fee)
			s.deals = slices.DeleteFunc(s.deals, func(d Deal) bool {
				return !slices.ContainsFunc(good, func(g Deal) bool { return g.Key == d.Key })
			})
		}
		if len(s.picks) > 0 {
			worn := wornRanks(s.long())
			s.picks = slices.DeleteFunc(s.picks, func(d Deal) bool { return !worn[int16(d.Q)] })
		}
		n++
	}
	logf("вспомнил %d предметов, ещё %d не продаются", n, len(f.Never))
}

// keepCache сохраняет узнанное раз в несколько минут: программу могут закрыть
// без предупреждения.
func (a *App) keepCache() {
	for i, d := 0, 20*time.Second; ; i, d = i+1, 2*time.Minute {
		time.Sleep(d)
		a.saveCache()
		if i%5 == 1 { // история цен большая, а меняется медленно
			a.savePrices()
		}
	}
}

// saveAll записывает всё перед выходом.
func (a *App) saveAll() {
	a.saveCache()
	a.savePrices()
}

func (a *App) savePrices() {
	a.mu.Lock()
	r := a.prices
	a.mu.Unlock()
	if r != nil {
		r.save()
	}
}
