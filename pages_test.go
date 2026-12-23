package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// shelf это аукцион, перед которым стоит хранилище готовых ответов: пока ответ там
// лежит, его получают все, какую бы страницу ни просили.
type shelf struct {
	mu    sync.Mutex
	total int
	asks  int // сколько раз спросили
	now   time.Time
	age   int               // сколько секунд ответу, если он из хранилища
	kept  map[string]string // что лежит в хранилище
	off   bool              // хранилища нет
}

func (d *shelf) forget() {
	d.mu.Lock()
	d.kept = map[string]string{}
	d.mu.Unlock()
}

func (d *shelf) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asks++
	if body := d.kept[q.URL.Path]; body != "" && !d.off {
		w.Header().Set("Cf-Cache-Status", "HIT")
		w.Header().Set("Age", strconv.Itoa(d.age))
		io.WriteString(w, body)
		return
	}
	off, _ := strconv.Atoi(q.URL.Query().Get("offset"))
	lim, _ := strconv.Atoi(q.URL.Query().Get("limit"))
	var l []map[string]any
	lots := strings.HasSuffix(q.URL.Path, "/lots")
	for i := off; i < min(off+lim, d.total); i++ {
		at := d.now.Add(-time.Duration(i) * time.Minute).UTC().Format(time.RFC3339)
		if lots {
			l = append(l, map[string]any{"amount": 1, "startPrice": 1, "buyoutPrice": 1000 + i, "startTime": at, "endTime": at, "additional": map[string]any{}})
		} else {
			l = append(l, map[string]any{"amount": 1, "price": 1000 + i, "time": at, "additional": map[string]any{}})
		}
	}
	key := "prices"
	if lots {
		key = "lots"
	}
	body, _ := json.Marshal(map[string]any{"total": d.total, key: l})
	d.kept[q.URL.Path] = string(body)
	if !d.off {
		w.Header().Set("Cf-Cache-Status", "MISS")
	}
	w.Write(body)
}

func shelfMarket(t *testing.T, total, hosts int) ([]*shelf, *apiMarket) {
	var out []*shelf
	var urls []string
	for range hosts {
		d := &shelf{total: total, now: time.Now(), kept: map[string]string{}}
		srv := httptest.NewServer(d)
		t.Cleanup(srv.Close)
		out, urls = append(out, d), append(urls, srv.URL)
	}
	return out, newAPI(strings.Join(urls, ","), "RU", "1", "x", &limiter{budget: 1 << 30, window: time.Minute})
}

func onlyOnce(t *testing.T, sales []Sale) {
	t.Helper()
	had := map[Sale]bool{}
	for _, s := range sales {
		if had[s] {
			t.Fatal("продажа посчитана дважды:", s)
		}
		had[s] = true
	}
}

// Настоящий аукцион на просьбу «следующие 200» часто присылает те же самые.
func TestRepeatedPages(t *testing.T) {
	ctx := context.Background()
	// Адрес один: вторую страницу не взять, обходимся первой и зря не спрашиваем.
	d, m := shelfMarket(t, 5000, 1)
	sales, _, err := fetchSales(ctx, m, "x", 3, 5)
	if err != nil || len(sales) != 200 || d[0].asks != 1 {
		t.Fatal(err, len(sales), d[0].asks)
	}
	if sales, _, err = fetchDeep(ctx, m, "x", true); err != nil || len(sales) != 200 {
		t.Fatal(err, len(sales))
	}
	lots, total, err := fetchLots(ctx, m, "x", 3, 0)
	if err != nil || len(lots) != 200 || total != 5000 || lots[0].From == 0 {
		t.Fatal(err, len(lots), total)
	}
	// У второго адреса хранилище своё, там вторая страница и найдётся.
	d, m = shelfMarket(t, 5000, 2)
	for range 2 { // второй раз обе уже лежат на своих местах
		if sales, _, err = fetchSales(ctx, m, "x", 3, 5); err != nil || len(sales) != 400 {
			t.Fatal(err, len(sales))
		}
		onlyOnce(t, sales)
	}
	if lots, _, err = fetchLots(ctx, m, "x", 3, 0); err != nil || len(lots) != 400 || lots[399].Buyout != 1399 {
		t.Fatal(err, len(lots))
	}
	// Без хранилища всё как обычно.
	d, m = shelfMarket(t, 5000, 1)
	d[0].off = true
	if sales, _, err = fetchSales(ctx, m, "x", 30, 5); err != nil || len(sales) != 1000 || d[0].asks != 5 {
		t.Fatal(err, len(sales), d[0].asks)
	}
	onlyOnce(t, sales)
}

// Кто-то другой попросил вторую страницу, а нам её выдают за первую. Без проверки
// твой лот показался бы пропавшим, а адрес сломанным.
func TestStrangerPage(t *testing.T) {
	ctx := context.Background()
	stranger := func(m *apiMarket, item, what string) {
		res, err := http.Get(m.hosts[0].url + m.path(item, what) + "?limit=200&offset=200")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	// Хвост: 5 лотов из 205. Так было 23 декабря 2026: «отдал 5 из 405».
	d, m := shelfMarket(t, 205, 2)
	stranger(m, "x", "lots")
	lots, _, err := m.Lots(ctx, "x", 0)
	if err != nil || len(lots) != 200 || lots[0].Buyout != 1000 || m.hosts[0].broken || m.Partial() {
		t.Fatal(err, len(lots), m.hosts[0].broken)
	}
	// Полная вторая страница: видно по цене, ведь первую мы уже встречали.
	d, m = shelfMarket(t, 900, 2)
	for _, what := range []string{"lots", "history"} {
		read := func() (first int64, err error) {
			if what == "lots" {
				l, _, e := m.Lots(ctx, "x", 0)
				if e != nil {
					return 0, e
				}
				return l[0].Buyout, nil
			}
			l, _, e := m.History(ctx, "x", 0)
			if e != nil {
				return 0, e
			}
			return l[0].Price, nil
		}
		if first, err := read(); err != nil || first != 1000 {
			t.Fatal(what, err, first)
		}
		d[0].forget()
		d[0].age = 30
		stranger(m, "x", what)
		if first, err := read(); err != nil || first != 1000 {
			t.Fatal(what, err, first)
		}
	}
	// Верной страницы нет нигде: так и говорим, а не выдумываем.
	d, m = shelfMarket(t, 205, 1)
	stranger(m, "x", "lots")
	if _, _, err = m.Lots(ctx, "x", 0); err != errPage || m.hosts[0].broken {
		t.Fatal(err)
	}
	d[0].forget()
	if lots, _, err = m.Lots(ctx, "x", 0); err != nil || len(lots) != 200 {
		t.Fatal(err, len(lots))
	}
	// Работник на такое не обижается, а просто зайдёт позже.
	id := byName(t, "Реагенты")
	stranger(m, id, "lots")
	a, _ := lotsApp(t)
	a.market = m
	a.track(id)
	if err := a.scan(ctx, a.st[id], a.gen, false); err != errPage {
		t.Fatal(err)
	}
}

// Два настоящих случая от 23 декабря 2026: после обновления игры цены рухнули, а Барыч
// звал покупать, потому что новые лоты аукцион показывает только через десять минут.
func TestPriceDrop(t *testing.T) {
	now := time.Now()
	ago := func(m float64) Stamp { return stamp(now.Add(-time.Duration(m * float64(time.Minute)))) }
	lot := func(price int64, m float64) Lot {
		return Lot{Buyout: price, Amount: 1, From: ago(m), End: stamp(now.Add(30 * time.Hour))}
	}
	var day []Sale // продажи до обновления, последняя пять часов назад
	for i := 0; i < 120; i++ {
		day = append(day, Sale{Price: 1_990_000 + int64(i%7)*10_000, Amount: 1, Time: ago(300 + float64(i)*30)})
	}
	o := quoteOpts{Now: now, Days: 3, Covered: 3, MinSales: 5}
	old := []Lot{lot(1_899_999, 700), lot(1_999_999, 400), lot(2_000_000, 600), lot(2_099_998, 800), lot(2_099_999, 900), lot(2_150_000, 1000)}
	drop := append([]Lot{lot(1_400_040, 12.3), lot(1_600_000, 12.3), lot(1_650_000, 13.5), lot(1_700_000, 18)}, old...)
	if d := findDeals("x", drop, day, o, 5); len(d) != 0 {
		t.Errorf("глушитель: цена валится, а совет есть: %+v", d[0])
	}
	// Дешёвый лот один. Показать его можно, но жирным он не будет: пять часов никто не покупал.
	if d := findDeals("x", append([]Lot{lot(1_000_000, 12)}, old...), day, o, 5); len(d) != 1 || !d[0].Rough {
		t.Errorf("РМО-93: %+v", d)
	}
	// Продажи уже пошли по новой цене: верим им, а не вчерашним.
	sold := append([]Sale{{Price: 900_000, Amount: 1, Time: ago(2)}, {Price: 950_000, Amount: 1, Time: ago(5)}, {Price: 1_000_000, Amount: 1, Time: ago(9)}}, day...)
	if q, ok := quoteLot(lot(890_000, 11), -1, old, sold, o); !ok || q.Sell != 950_000 {
		t.Errorf("свежая цена: %+v", q)
	}
	// А это удача: берут часто, и кто-то сбросил три пачки по одной цене.
	var often []Sale
	for i := 0; i < 200; i++ {
		often = append(often, Sale{Price: 46_000, Amount: 50, Time: ago(float64(i) * 20)})
	}
	pack := func(price int64, m float64) Lot { l := lot(price, m); l.Amount = 50; return l }
	cheap := []Lot{pack(19_888, 12), pack(19_999, 13), pack(20_000, 13), pack(45_900, 100), pack(46_500, 300), pack(47_000, 400), pack(47_000, 500), pack(48_000, 600),
		pack(48_000, 600), pack(48_000, 700), pack(48_000, 800), pack(48_000, 900)}
	if d := findDeals("x", cheap, often, o, 5); len(d) != 3 || d[0].Rough || d[0].Profit < 20_000 {
		t.Errorf("дешёвые пачки пропали: %+v", d)
	}
}

// Протоартефакт это артефакт: у обычного и редкого цены отличаются в тридцать раз.
// Цены здесь такие, какие были на настоящем аукционе 23 декабря 2026.
func TestProtoartifact(t *testing.T) {
	id := byName(t, "Протоартефакт")
	usual := []int64{2000, 5999, 21499, 61000}
	now := time.Now()
	var sales []Sale
	var lots []Lot
	for q, price := range usual {
		add := map[string]any{}
		if q > 0 {
			add["qlt"] = float64(q) // у обычного аукцион качество не пишет
		}
		v := parseVariant(catOf(id), add)
		if int(v.Q) != q || rankName(id, int(v.Q)) != qualityRank[q] || v.label() != qualityNames[q] {
			t.Error(q, v, rankName(id, int(v.Q)), v.label())
		}
		for i := 0; i < 40; i++ {
			sales = append(sales, Sale{Price: price, Amount: 1, V: v, Time: stamp(now.Add(-time.Duration(i*4+q) * 10 * time.Minute))})
		}
		for i := int64(0); i < 5; i++ {
			lots = append(lots, Lot{Buyout: price + i*price/100, Amount: 1, V: v, End: stamp(now.Add(time.Hour * time.Duration(5+i)))})
		}
	}
	// Дешёвый редкий: на вид дороже обычных, а на деле выгодный.
	lots = append(lots, Lot{Buyout: 30000, Amount: 1, V: Variant{Q: 3}, End: stamp(now.Add(3 * time.Hour))})
	deals := findDeals(id, lots, sales, quoteOpts{Now: now, Days: 3, Covered: 2, MinSales: 5}, 5)
	if len(deals) != 1 || deals[0].Q != 3 || deals[0].Buy != 30000 {
		t.Errorf("выгодный один, а нашёл: %+v", deals)
	}
	// На планшете редкость видно по цвету названия.
	inks := []color.RGBA{{230, 230, 230, 255}, {124, 238, 124, 255}, {95, 169, 239, 255}, {220, 120, 240, 255}}
	var rows []fakeLot
	for q, c := range inks {
		rows = append(rows, fakeLot{"Протоартефакт", c, 70000 + int64(q), fmt.Sprintf("%d ч 1 мин 2 с", 5+q)})
	}
	page, _ := readLots(fakePDA(rows, 1, 5))
	mine, _, _ := matchLots(page.Lots, nil, now, nil)
	if len(mine) != 4 {
		t.Fatal(len(mine))
	}
	for q, l := range mine {
		if l.id != id || int(l.v.Q) != q {
			t.Errorf("ждал %s, прочитал %s %+v", qualityNames[q], nameOf(l.id), l.v)
		}
	}
	// Покупка, записанная до того, как Барыч узнал про редкость.
	a, _ := lotsApp(t)
	a.wallet().Purchases = []Purchase{{N: 1, ID: id, Q: -1, Amount: 1}, {N: 2, ID: byName(t, "Реагенты"), Q: -1, Amount: 1}}
	a.learn()
	if p := a.wallet().Purchases; p[0].Q != 0 || p[1].Q != -1 {
		t.Error(p)
	}
}

// В памяти прошлых версий одни и те же продажи лежат по нескольку раз.
func TestOldMemory(t *testing.T) {
	a, _ := lotsApp(t)
	a.dir = t.TempDir()
	id, now := byName(t, "Протоартефакт"), time.Now()
	var page []Sale
	for i := 0; i < 200; i++ {
		page = append(page, Sale{Price: int64(1000 + i), Amount: 1, V: Variant{Q: int16(i%3) - 1}, Time: stamp(now.Add(-time.Duration(i) * time.Minute))})
	}
	fresh := Sale{Price: 5, Amount: 1, V: Variant{Q: 1}, Time: stamp(now)}
	twice := append(append([]Sale{}, page...), page...)
	a.track(id)
	s := a.st[id]
	s.scanned, s.histAt, s.deepAt, s.covered, s.deepCov = now, now, now, .14, .14
	s.sales = append(append(append([]Sale{}, twice...), fresh), page[:199]...) // пока листали, что-то продалось
	s.deep = twice
	s.deals = []Deal{{ID: id, Q: -1}}
	a.saveCache()
	a.st[id] = &itemState{id: id}
	a.loadCache()
	s = a.st[id]
	if len(s.sales) != 200 || !s.deepAt.IsZero() || len(s.deals) != 0 {
		t.Fatal(len(s.sales), s.deepAt, s.deals)
	}
	for _, x := range s.sales {
		if x.V.Q < 0 {
			t.Fatal("артефакт без качества", x)
		}
	}
	// Совет, который дала прошлая версия, а по новым правилам он плохой.
	re := byName(t, "Реагенты")
	a.track(re)
	s = a.st[re]
	s.scanned, s.histAt, s.covered, s.sales = now, now, 3, nil
	for i := 0; i < 40; i++ {
		price := int64(1000)
		if i < 5 {
			price = 400 // только что цена рухнула
		}
		s.sales = append(s.sales, Sale{Price: price, Amount: 1, V: Variant{Q: -1}, Time: stamp(now.Add(-time.Duration(i*20) * time.Minute))})
	}
	s.lots = []Lot{{Buyout: 500, Amount: 1, V: Variant{Q: -1}, End: stamp(now.Add(9 * time.Hour))}, {Buyout: 200, Amount: 1, V: Variant{Q: -1}, End: stamp(now.Add(8 * time.Hour))}}
	bad, good := lotKey(re, s.lots[0])+"_1", lotKey(re, s.lots[1])+"_1"
	s.deals = []Deal{{ID: re, Key: bad, Q: -1}, {ID: re, Key: good, Q: -1}}
	a.saveCache()
	a.st[re] = &itemState{id: re}
	a.loadCache()
	if d := a.st[re].deals; len(d) != 1 || d[0].Key != good {
		t.Errorf("старые советы: %+v", d)
	}
	if ok, cut := firstOnly(page); cut || len(ok) != 200 {
		t.Error("хорошую историю обрезал", len(ok))
	}
}
