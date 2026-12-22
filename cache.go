package main

import (
	"compress/gzip"
	"encoding/gob"
	"os"
	"strings"
	"time"
)

// Барыч помнит между запусками, что уже узнал: историю продаж и спрос. Лоты
// устаревают за минуты, их всегда спрашиваем заново. Зато сразу понятно, что
// продаётся часто, и первый круг начинается с самого полезного.

const (
	cacheVer  = 1
	neverLife = 30 * 24 * time.Hour // сколько помним, что предмет не продаётся
	cacheLife = 24 * time.Hour
	oldSales  = 6 * time.Hour // настолько старой истории хватает для первого взгляда
)

type cachedSale struct {
	P int64
	T int64
	V uint16 // номер разновидности в Kinds
	N int32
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
	Need             []demand
}

type cacheFile struct {
	Ver    int
	Region string
	Saved  time.Time
	Items  map[string]cachedItem
	Never  map[string]time.Time // чего на аукционе не бывает и когда это проверяли
}

func packSales(c *cachedItem, sales []Sale, at map[Variant]uint16) []cachedSale {
	out := make([]cachedSale, 0, len(sales))
	for _, s := range sales {
		i, ok := at[s.V]
		if !ok {
			if len(c.Kinds) > 60000 {
				continue
			}
			i = uint16(len(c.Kinds))
			at[s.V] = i
			c.Kinds = append(c.Kinds, cachedKind{s.V.Q, s.V.P, s.V.Bonus.String()})
		}
		out = append(out, cachedSale{s.Price, int64(s.Time), i, s.Amount})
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
			all = append(all, snap{id, *s, len(s.deals)})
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
			Total: s.total, Found: x.n, Cheapest: s.cheapest, Farm: s.farm, Crate: s.crate, Need: s.need}
		at := map[Variant]uint16{}
		c.Sales, c.Deep = packSales(&c, s.sales, at), packSales(&c, s.deep, at)
		f.Items[x.id] = c
	}
	tmp := path + ".tmp"
	w, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		logf("память не сохранилась: %v", err)
		return
	}
	z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	err = gob.NewEncoder(z).Encode(f)
	if e := z.Close(); err == nil {
		err = e
	}
	if e := w.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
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
		}
		s.sales, s.covered, s.histAt, s.perDay = c.unpack(c.Sales, kinds), c.Covered, c.HistAt, c.PerDay
		s.deep, s.deepAt, s.deepCov = c.unpack(c.Deep, kinds), c.DeepAt, c.DeepCov
		s.cheapest, s.farm, s.crate, s.need, s.lucky = c.Cheapest, c.Farm, c.Crate, c.Need, c.Found > 0
		if c.PerDay == 0 && c.Total == 0 {
			s.scanned = c.Scanned // его и вчера не продавали, сейчас не до него
			a.knew++
			a.knew++
		}
		n++
	}
	logf("вспомнил %d предметов, ещё %d не продаются", n, len(f.Never))
}

// keepCache сохраняет узнанное раз в несколько минут: программу могут закрыть
// без предупреждения.
func (a *App) keepCache() {
	for d := time.Minute; ; d = 5 * time.Minute {
		time.Sleep(d)
		a.saveCache()
	}
}
