package main

import (
	"cmp"
	"compress/gzip"
	"context"
	"encoding/gob"
	"errors"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Цены по дням за много месяцев: по ним видно, в каком месяце вещь стоит дороже и
// что с ценой, когда кейс убирают из магазина.
//
// Каждую продажу хранить незачем, хватает итога за день: обычная цена и на скольких
// продажах она держится. Аукцион помнит продажи далеко назад, но отдаёт по 200 за
// раз, а у ходовой вещи их десятки тысяч. Поэтому прошлое читаем не подряд: сначала
// страницу из середины, потом из середин того, что осталось. Так весь год виден
// сразу, только грубо, и с каждой страницей становится точнее.

const (
	dayMs      = int64(24 * time.Hour / time.Millisecond)
	moscow     = int64(3 * time.Hour / time.Millisecond) // сутки считаем по Москве
	pricesBack = 370                                     // на столько дней назад читаем прошлое
	pricesNear = 62                                      // последние два месяца подробнее
	pricesKeep = 1100                                    // а храним три года
	pricesVer  = 1

	smallHole = dayMs / 2        // короче этого дыру в истории не дочитываем
	pastEvery = 2 * time.Second  // так часто читаем прошлое, это шестая часть всех запросов
	pastRest  = 80 * time.Second // столько хранилище аукциона помнит страницу, раньше другую не даст
)

func dayOf(ms int64) int32    { return int32((ms + moscow) / dayMs) }
func dayStart(d int32) int64  { return int64(d)*dayMs - moscow }
func inDays(ms int64) float64 { return float64(ms) / float64(dayMs) }

// dayCell это один день одной разновидности.
type dayCell struct {
	Day, N int32   // день и по скольким продажам посчитали
	Mid    float32 // обычная цена за штуку
}

// dayCount это сколько всего продаж предмета было за день.
type dayCount struct {
	Day int32
	N   float32
}

// span это кусок истории, который уже прочитан. P это номер продажи, если считать от
// самой первой: по номерам видно, сколько продаж было там, куда мы не заглядывали.
type span struct {
	T0, T1 int64
	P0, P1 int32
}

type tick struct {
	T int64
	U float32
	K kind
}

type priceBook struct {
	Days  map[kind][]dayCell // от старых дней к новым
	All   []dayCount
	Spans []span
	Open  []tick // вчерашние и сегодняшние продажи: день ещё не кончился, итог считать рано
	Total int32  // сколько продаж у предмета было всего
	bad   int32  // с этого отступа аукцион историю уже не отдаёт
}

type pricesFile struct {
	Ver    int
	Region string
	Items  map[string]*priceBook
}

// archive хранит цены всех предметов одного региона.
type archive struct {
	mu     sync.Mutex
	saving sync.Mutex
	path   string // пусто, если хранить не надо: в демо цены выдуманы
	region string
	book   map[string]*priceBook
	hold   map[string]time.Time // раньше этого времени прошлое не спрашивать
	open   map[string]time.Time // что человек сейчас смотрит на странице
	dirty  bool
	pages  int           // сколько страниц прошлого прочитали с запуска
	asks   int           // и сколько раз спрашивали: бывает, что на месте страницы лежит чужая
	rest   time.Duration // как часто можно спрашивать прошлое одного предмета: запасной адрес на деле один
}

func pricesPath(dir, region string) string {
	return dir + "/prices-" + strings.ToLower(region) + ".gob.gz"
}

func openPrices(path, region string) *archive {
	r := &archive{path: path, region: region, book: map[string]*priceBook{}, hold: map[string]time.Time{}, open: map[string]time.Time{}, rest: pastRest}
	if path == "" {
		return r
	}
	book, err := readPrices(path, region)
	switch {
	case err == nil:
		r.book = book
	case !errors.Is(err, os.ErrNotExist):
		// Месяцы цен заново не соберёшь, поэтому непонятный файл не затираем.
		logf("история цен не читается, начинаю новую: %v", err)
		os.Rename(path, path+".broken")
	}
	return r
}

func readPrices(path, region string) (map[string]*priceBook, error) {
	h, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	z, err := gzip.NewReader(h)
	if err != nil {
		return nil, err
	}
	var f pricesFile
	if err := gob.NewDecoder(z).Decode(&f); err != nil {
		return nil, err
	}
	if f.Ver != pricesVer || f.Region != region {
		return nil, errors.New("файл от другой версии или региона")
	}
	for id, b := range f.Items {
		if b == nil || itemByID[id] == nil {
			delete(f.Items, id)
		} else if b.Days == nil {
			b.Days = map[kind][]dayCell{}
		}
	}
	if f.Items == nil {
		f.Items = map[string]*priceBook{}
	}
	return f.Items, nil
}

// writeGob сжимает и записывает так, чтобы старый файл пропал, только когда новый готов.
func writeGob(path string, v any) error {
	tmp := path + ".tmp"
	w, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	err = gob.NewEncoder(z).Encode(v)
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
	}
	return err
}

func (b *priceBook) clone() *priceBook {
	c := *b
	c.All, c.Spans, c.Open = slices.Clone(b.All), slices.Clone(b.Spans), slices.Clone(b.Open)
	c.Days = make(map[kind][]dayCell, len(b.Days))
	for k, l := range b.Days {
		c.Days[k] = slices.Clone(l)
	}
	return &c
}

func (r *archive) save() {
	r.saving.Lock()
	defer r.saving.Unlock()
	r.mu.Lock()
	if r.path == "" || !r.dirty {
		r.mu.Unlock()
		return
	}
	f := pricesFile{Ver: pricesVer, Region: r.region, Items: make(map[string]*priceBook, len(r.book))}
	for id, b := range r.book {
		f.Items[id] = b.clone()
	}
	r.dirty = false
	r.mu.Unlock()
	if err := writeGob(r.path, f); err != nil {
		logf("история цен не сохранилась: %v", err)
		r.mu.Lock()
		r.dirty = true
		r.mu.Unlock()
	}
}

// add записывает страницу истории, откуда бы она ни взялась. Прочитанное раньше
// второй раз не считает. Возвращает, сколько продаж оказалось новыми.
func (r *archive) add(id string, offset, total int, sales []Sale, now time.Time) int {
	if len(sales) == 0 {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.book[id]
	if b == nil {
		b = &priceBook{Days: map[kind][]dayCell{}}
		r.book[id] = b
	}
	n := b.add(offset, total, sales, now.UnixMilli())
	r.dirty = r.dirty || n > 0
	return n
}

func (b *priceBook) add(offset, total int, sales []Sale, now int64) (fresh int) {
	b.Total = int32(total)
	page := make([]tick, 0, len(sales))
	for _, s := range sales {
		page = append(page, tick{int64(s.Time), float32(s.Unit()), kind{s.V.Q, s.V.P}})
	}
	slices.SortStableFunc(page, func(x, y tick) int { return cmp.Compare(x.T, y.T) })
	last, today := int32(total-offset), dayOf(now)
	known := func(t int64) bool {
		return slices.ContainsFunc(b.Spans, func(s span) bool { return s.T0 <= t && t <= s.T1 })
	}
	var old []tick
	good := sane(page)
	for i, x := range page {
		d := dayOf(x.T)
		if d <= today-pricesKeep || known(x.T) {
			continue
		}
		fresh++
		b.count(d, 1)
		switch {
		case d >= today-1:
			b.Open = append(b.Open, x)
		case good[i]:
			old = append(old, x)
		}
	}
	b.put(old)
	b.cover(span{page[0].T, page[len(page)-1].T, last - int32(len(page)) + 1, last})
	b.close(today)
	return fresh
}

// sane отмечает продажи с обычной ценой. Друзья передают вещи за рубль, а бывает, что
// и за сто миллионов. Сравниваем с соседями по времени: за год цена могла честно
// вырасти впятеро, а за час нет.
func sane(l []tick) []bool {
	out := make([]bool, len(l))
	at := map[kind][]int{}
	for i, x := range l {
		at[x.K] = append(at[x.K], i)
	}
	for _, is := range at {
		for j, i := range is {
			var near []float64
			for _, o := range is[max(j-4, 0):min(j+5, len(is))] {
				if o != i {
					near = append(near, float64(l[o].U))
				}
			}
			slices.Sort(near)
			m, u := quantile(near, .5), float64(l[i].U)
			out[i] = len(near) < 3 || (u >= m/5 && u <= m*5)
		}
	}
	return out
}

// put добавляет продажи к итогам их дней.
func (b *priceBook) put(l []tick) {
	type cell struct {
		k kind
		d int32
	}
	by := map[cell][]float64{}
	for _, x := range l {
		c := cell{x.K, dayOf(x.T)}
		by[c] = append(by[c], float64(x.U))
	}
	for c, us := range by {
		slices.Sort(us)
		b.merge(c.k, dayCell{c.d, int32(len(us)), float32(quantile(us, .5))})
	}
}

func (b *priceBook) merge(k kind, c dayCell) {
	l := b.Days[k]
	i, ok := slices.BinarySearchFunc(l, c.Day, func(x dayCell, d int32) int { return cmp.Compare(x.Day, d) })
	if !ok {
		b.Days[k] = slices.Insert(l, i, c)
		return
	}
	n := float64(l[i].N) + float64(c.N)
	l[i].Mid = float32((float64(l[i].Mid)*float64(l[i].N) + float64(c.Mid)*float64(c.N)) / n)
	l[i].N += c.N
}

func (b *priceBook) count(d int32, n float32) {
	i, ok := slices.BinarySearchFunc(b.All, d, func(x dayCount, d int32) int { return cmp.Compare(x.Day, d) })
	if !ok {
		b.All = slices.Insert(b.All, i, dayCount{Day: d})
	}
	b.All[i].N += n
}

// spread раскладывает по дням продажи, о которых знаем только то, что они были.
func spread(t0, t1 int64, n float64, add func(d int32, n float32)) {
	if t1 <= t0 {
		return
	}
	for d := dayOf(t0); d <= dayOf(t1); d++ {
		part := min(dayStart(d+1), t1) - max(dayStart(d), t0)
		if part > 0 {
			add(d, float32(n*float64(part)/float64(t1-t0)))
		}
	}
}

// cover отмечает прочитанный кусок и склеивает его с соседними.
func (b *priceBook) cover(s span) {
	all := append(b.Spans, s)
	slices.SortStableFunc(all, func(x, y span) int { return cmp.Compare(x.T0, y.T0) })
	out := all[:1]
	for _, x := range all[1:] {
		c := &out[len(out)-1]
		gap, miss := x.T0-c.T1, x.P0-c.P1-1
		if gap > smallHole && (miss > 0 || miss < -pageSize) {
			out = append(out, x)
			continue
		}
		if gap > 0 && miss > 0 {
			spread(c.T1, x.T0, float64(miss), b.count)
		}
		if x.T1 > c.T1 {
			c.T1, c.P1 = x.T1, x.P1
		}
	}
	b.Spans = slices.Clip(out)
}

// close подводит итоги дней, которые кончились, и забывает совсем старое.
func (b *priceBook) close(today int32) {
	var done, open []tick
	for _, x := range b.Open {
		if dayOf(x.T) >= today-1 {
			open = append(open, x)
		} else {
			done = append(done, x)
		}
	}
	if len(done) > 0 {
		b.settle(done)
		b.Open = open
	}
	from := today - pricesKeep
	if len(b.All) > 0 && b.All[0].Day <= from {
		b.All = slices.DeleteFunc(b.All, func(c dayCount) bool { return c.Day <= from })
		for k, l := range b.Days {
			if l = slices.DeleteFunc(l, func(c dayCell) bool { return c.Day <= from }); len(l) == 0 {
				delete(b.Days, k)
			} else {
				b.Days[k] = l
			}
		}
	}
}

func (b *priceBook) settle(l []tick) {
	slices.SortStableFunc(l, func(x, y tick) int { return cmp.Compare(x.T, y.T) })
	good := sane(l)
	var keep []tick
	for i, x := range l {
		if good[i] {
			keep = append(keep, x)
		}
	}
	b.put(keep)
}

// hole ищет самую заметную дыру в истории и говорит, какую страницу спросить, чтобы
// её уменьшить. score больше единицы значит, что дыру стоит читать.
func (b *priceBook) hole(now int64, fine bool) (score float64, offset, left int) {
	near, far := 4., 12. // такие промежутки между страницами нас устроят, в днях
	if fine {
		near, far = 2, 6
	}
	edge, two := now-pricesBack*dayMs, now-pricesNear*dayMs
	total := int(b.Total)
	for i, s := range b.Spans {
		t0, p0 := edge, 0 // до первого прочитанного куска
		if i > 0 {
			t0, p0 = b.Spans[i-1].T1, int(b.Spans[i-1].P1)
		}
		miss, from := int(s.P0)-p0-1, max(t0, edge)
		if miss <= 0 || s.T0-from < smallHole {
			continue
		}
		w := inDays(max(s.T0-max(from, two), 0))/near + inDays(max(min(s.T0, two)-from, 0))/far
		if w <= 1 {
			continue
		}
		// first это номер самой новой продажи на странице, которую попросим.
		first := int(s.P0) - 1
		if miss > pageSize {
			per := float64(miss) / float64(s.T0-t0)
			if i == 0 { // когда была самая первая продажа, не знаем, меряем по соседнему куску
				x := b.Spans[len(b.Spans)-1]
				per = float64(x.P1-s.P0) / float64(max(x.T1-s.T0, int64(time.Minute/time.Millisecond)))
			}
			mid := float64(s.P0) - per*float64(s.T0-from)/2
			first = min(max(int(math.Max(mid, 0))+pageSize/2, p0+pageSize), first)
		}
		off := total - first
		if i == 0 && b.bad > 0 && off >= int(b.bad) {
			deep := total - int(s.P0)
			if off = (deep + int(b.bad)) / 2; int(b.bad)-deep < 2*pageSize {
				continue // дальше аукцион не отдаёт
			}
		}
		left += min(int(math.Ceil(w))-1, (miss+pageSize-1)/pageSize)
		if w > score {
			score, offset = w, max(off, 0)
		}
	}
	return
}

type pastWant struct {
	id   string
	mult float64 // во сколько раз он важнее обычного
}

// pick выбирает, чьё прошлое читать следующим.
func (r *archive) pick(want []pastWant, now time.Time) (id string, offset int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	best := 0.
	for _, w := range want {
		if now.Before(r.hold[w.id]) {
			continue
		}
		if now.Sub(r.open[w.id]) < 10*time.Minute {
			w.mult *= 1000
		}
		score, off := 2., 0 // ещё ни разу не читали
		if b := r.book[w.id]; b != nil && len(b.Spans) > 0 {
			score, off, _ = b.hole(now.UnixMilli(), w.mult > 1)
		}
		if score *= w.mult; score > w.mult && score > best {
			best, id, offset = score, w.id, off
		}
	}
	if id != "" {
		r.hold[id] = now.Add(r.rest)
		r.asks++
	}
	return
}

// turnPrices меняет историю цен на нужный регион, а прежнюю сохраняет.
func (a *App) turnPrices(path, region string) {
	if a.prices != nil {
		if a.prices.path == path && path != "" {
			return
		}
		a.prices.save()
	}
	a.prices = openPrices(path, region)
}

// keepSales записывает в историю каждую страницу продаж, для чего бы её ни читали.
func (a *App) keepSales(r *archive) func(string, int, int, []Sale) {
	return func(id string, offset, total int, sales []Sale) { r.add(id, offset, total, sales, time.Now()) }
}

// pastOf это накопленные цены обычной, незаточенной вещи.
func (a *App) pastOf(id string) []dayCell {
	if a.prices == nil {
		return nil
	}
	return a.prices.cells(id, kind{-1, 0})
}

// opened это предметы, которые человек сейчас смотрит. Их читаем, даже если сделки по
// ним выключены.
func (r *archive) opened(now time.Time) (out []pastWant) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, at := range r.open {
		if now.Sub(at) < 10*time.Minute {
			out = append(out, pastWant{id, 8})
		}
	}
	return
}

type pastKey struct{}

// past это запросы за прошлым. Они идут на запасной адрес: на основном старая страница
// на минуту закрыла бы всем свежие продажи.
func past(ctx context.Context) context.Context { return context.WithValue(ctx, pastKey{}, true) }

// pastWants это предметы, чьё прошлое нужно, и насколько. Вызывается под замком.
func (a *App) pastWants() []pastWant {
	held := a.held()
	out := make([]pastWant, 0, len(a.order))
	for _, id := range a.order {
		s := a.st[id]
		main := held[id] || inCases(id) || a.isFav(id)
		if s.never || (!main && !a.patched[id] && (a.skip(id) || (s.total == 0 && s.perDay == 0))) {
			continue
		}
		w := pastWant{id, 1}
		switch {
		case main:
			w.mult = 8
		case liquid[id] || a.farmed(id) || a.patched[id]:
			w.mult = 4
		}
		out = append(out, w)
	}
	return out
}

// historian понемногу читает прошлое, когда аукцион уже осмотрен.
func (a *App) historian(ctx context.Context, gen int) {
	tick := time.NewTicker(pastEvery)
	defer tick.Stop()
	flying := make(chan struct{}, 8)
	var told time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		a.mu.Lock()
		if a.gen != gen {
			a.mu.Unlock()
			return
		}
		idle := a.cfg.Paused || a.fatal != nil || a.rush || a.hunts() || a.partial() || time.Now().Before(a.pastStop)
		m, r := a.market, a.prices
		var want []pastWant
		if !idle {
			want = a.pastWants()
		}
		a.mu.Unlock()
		if idle {
			continue
		}
		if time.Since(told) > time.Hour {
			told = time.Now()
			logf("история цен: %s", r.sum())
		}
		id, off := r.pick(append(want, r.opened(time.Now())...), time.Now())
		if id == "" {
			continue
		}
		select {
		case flying <- struct{}{}:
		default:
			r.wait(id, 0)
			continue // аукцион отвечает медленно, не копим очередь
		}
		go func() {
			defer func() { <-flying }()
			a.readPast(ctx, m, r, id, off)
		}()
	}
}

func (r *archive) wait(id string, d time.Duration) {
	r.mu.Lock()
	r.hold[id] = time.Now().Add(d)
	r.mu.Unlock()
}

func (a *App) readPast(ctx context.Context, m Market, r *archive, id string, off int) {
	before := r.seen(id)
	sales, _, err := m.History(past(ctx), id, off) // запишет цены сам рынок, см. onSales
	switch {
	case ctx.Err() != nil:
	case errors.Is(err, errPage): // там лежит чужая страница, она скоро уйдёт
	case errors.Is(err, errNoItem), err == nil && len(sales) == 0:
		r.mu.Lock()
		if b := r.book[id]; b != nil && off > 0 {
			b.bad = int32(off)
		}
		r.mu.Unlock()
		if off == 0 {
			r.wait(id, 24*time.Hour)
		}
	case err != nil:
		a.mu.Lock()
		a.pastStop = time.Now().Add(time.Minute) // у обхода дела важнее
		a.mu.Unlock()
	default:
		r.mu.Lock()
		r.pages++
		if n := r.pages; n == 1 || n == 10 || n == 100 || n == 1000 {
			logf("прошлое, страница %d с %d попыток: %s, отступ %d, продажи от %s", n, r.asks, id, off, time.UnixMilli(int64(sales[len(sales)-1].Time)).Format("2006-01-02 15:04"))
		}
		r.mu.Unlock()
		if r.seen(id) == before {
			r.wait(id, time.Hour) // ничего нового, не долбим
		} else {
			r.wait(id, r.rest+time.Second) // считаем от ответа: раньше хранилище отдаст эту же страницу
		}
	}
}

// seen это сколько продаж предмета записано.
func (r *archive) seen(id string) (n float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b := r.book[id]; b != nil {
		for _, c := range b.All {
			n += float64(c.N)
		}
	}
	return
}

// sum говорит для журнала, сколько всего накопили.
func (r *archive) sum() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	days, month, year := 0, 0, 0
	now := time.Now().UnixMilli()
	for _, b := range r.book {
		for _, l := range b.Days {
			days += len(l)
		}
		if len(b.Spans) == 0 {
			continue
		}
		s := b.Spans[0]
		if s.P0 <= 1 || s.T0 < now-30*dayMs {
			month++
		}
		if s.P0 <= 1 || s.T0 < now-pricesBack*dayMs {
			year++
		}
	}
	return itoa(int64(len(r.book))) + " предметов, " + itoa(int64(days)) + " дневных цен, месяц виден у " + itoa(int64(month)) + ", год у " + itoa(int64(year)) + ", страниц прошлого " + itoa(int64(r.pages))
}

// cells это цены одной разновидности по дням, вместе со вчера и сегодня.
func (r *archive) cells(id string, k kind) []dayCell {
	r.mu.Lock()
	defer r.mu.Unlock()
	if b := r.book[id]; b != nil {
		return calm(b.whole().Days[k])
	}
	return nil
}

// whole это копия, где посчитаны и ещё не закрытые дни.
func (b *priceBook) whole() *priceBook {
	c := b.clone()
	c.settle(c.Open)
	c.Open = nil
	return c
}

// calm убирает дни, где цена держится на одной-двух продажах и совсем не похожа на соседние.
func calm(l []dayCell) []dayCell {
	out := make([]dayCell, 0, len(l))
	for i, c := range l {
		if c.N < 3 {
			var near []float64
			for j := max(i-4, 0); j < min(i+5, len(l)); j++ {
				if j != i {
					near = append(near, float64(l[j].Mid))
				}
			}
			slices.Sort(near)
			if m := quantile(near, .5); len(near) >= 3 && (float64(c.Mid) < m/2.5 || float64(c.Mid) > m*2.5) {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// caseBand это время, когда вещь лежала в кейсе.
type caseBand struct {
	Name string `json:"name"`
	From int64  `json:"from"`
	To   int64  `json:"to"` // 0, если точно не знаем, когда убрали
}

// caseBands говорит, когда вещь лежала в кейсах. Особый кейс меняют раз в сезон, и
// старый уходит, когда приходит новый. Про Передовой такого в патчноутах нет.
func caseBands(id string) []caseBand {
	out := []caseBand{}
	next := map[string]int64{}
	for _, r := range caseRuns {
		at, _ := time.ParseInLocation("2006-01-02", r.from, time.UTC)
		b := caseBand{r.name, at.UnixMilli(), 0}
		if r.name == "Особый" {
			if b.To = next[r.name]; b.To == 0 {
				b.To = at.Add(caseSeason).UnixMilli()
			}
		}
		next[r.name] = b.From
		if it := itemByID[id]; it != nil && slices.Contains(r.items, it.Name) {
			out = append(out, b)
		}
	}
	slices.Reverse(out)
	return out
}

type pricesView struct {
	Days  map[string][][3]float64 `json:"days"` // по разновидностям: когда, почём, по скольким продажам
	Sold  [][2]float64            `json:"sold"` // сколько всего продавали в каждый день
	From  int64                   `json:"from"` // с какого времени есть цены
	First bool                    `json:"first"`
	Left  int                     `json:"left"` // сколько страниц прошлого ещё читать
	Wait  float64                 `json:"wait"` // и сколько это минут, если смотреть на него
	Idle  bool                    `json:"idle"` // прошлое сейчас не читаем: пауза, демо или идёт первый обход
	Bands []caseBand              `json:"bands"`
}

// view готовит историю предмета для страницы.
func (r *archive) view(id string, now time.Time) pricesView {
	v := pricesView{Days: map[string][][3]float64{}, Sold: [][2]float64{}, Bands: caseBands(id)}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.open[id] = now
	b := r.book[id]
	if b == nil || len(b.Spans) == 0 {
		return v
	}
	b = b.whole()
	noon := func(d int32) float64 { return float64(dayStart(d) + dayMs/2) }
	for k, l := range b.Days {
		var out [][3]float64
		for _, c := range calm(l) {
			out = append(out, [3]float64{noon(c.Day), math.Round(float64(c.Mid)*100) / 100, float64(c.N)})
		}
		v.Days[itoa(int64(k.Q))+"/"+itoa(int64(k.P))] = out
	}
	for i := 1; i < len(b.Spans); i++ { // куда не заглядывали, там знаем только количество
		if miss := b.Spans[i].P0 - b.Spans[i-1].P1 - 1; miss > 0 {
			spread(b.Spans[i-1].T1, b.Spans[i].T0, float64(miss), b.count)
		}
	}
	for _, c := range b.All {
		v.Sold = append(v.Sold, [2]float64{noon(c.Day), math.Round(float64(c.N)*10) / 10})
	}
	v.From, v.First = b.Spans[0].T0, b.Spans[0].P0 <= 1
	_, _, v.Left = b.hole(now.UnixMilli(), true)
	v.Wait = float64(v.Left) * r.rest.Minutes()
	return v
}
