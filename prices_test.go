package main

import (
	"context"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// longMarket это предмет, который продают уже давно и помногу: perDay в день, а цена
// меняется по дням. История считается на ходу, хранить её незачем.
type longMarket struct {
	now    time.Time
	days   float64
	perDay float64
	price  func(day float64) float64 // day это сколько дней назад
	limit  int                       // дальше этого отступа аукцион не отдаёт, 0 значит отдаёт всё
	asks   int
}

func (m *longMarket) History(_ context.Context, _ string, off int) (out []Sale, total int, err error) {
	m.asks++
	total = int(m.days * m.perDay)
	if m.limit > 0 && off >= m.limit {
		return nil, 0, errNoItem
	}
	for i := off; i < min(off+pageSize, total); i++ {
		day := (float64(i) + .5) / m.perDay
		noise := 1 + .1*rand.New(rand.NewSource(int64(total-i))).Float64()
		out = append(out, Sale{Amount: 2, Price: int64(2 * m.price(day) * noise), V: Variant{Q: -1},
			Time: stamp(m.now.Add(-time.Duration(day * 24 * float64(time.Hour))))})
	}
	return
}

// read читает прошлое, пока есть что читать, как это делает historian.
func (m *longMarket) read(t *testing.T, r *archive, id string, most int) {
	t.Helper()
	now := m.now
	want := []pastWant{{id, 8}}
	for i := 0; ; i++ {
		who, off := r.pick(want, now)
		if who == "" {
			return
		}
		if i > most {
			t.Fatalf("прочитал уже %d страниц и всё не кончу", i)
		}
		sales, total, err := m.History(context.Background(), id, off)
		if err != nil {
			r.book[id].bad = int32(off)
		}
		r.add(id, off, total, sales, m.now)
		now = now.Add(2 * pastRest)
	}
}

const longID = "kqgy"

// TestPrices: год истории ходовой вещи виден по паре сотен страниц из тысячи, а цена и
// число продаж в каждом месяце верные.
func TestPrices(t *testing.T) {
	now := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	wave := func(day float64) float64 { return 50000 * (1.5 + math.Sin(day/30)) }
	for _, c := range []struct {
		name         string
		days, perDay float64
		most         int
	}{{"ходовая", 500, 600, 140}, {"обычная", 500, 60, 125}, {"редкая", 300, 2, 6}, {"новая", 20, 900, 20}} {
		t.Run(c.name, func(t *testing.T) {
			m := &longMarket{now: now, days: c.days, perDay: c.perDay, price: wave}
			r := openPrices("", "RU")
			m.read(t, r, longID, c.most)
			v := r.view(longID, now)
			line := v.Days["-1/0"]
			back := min(c.days, pricesBack)
			if far := float64(now.UnixMilli()-v.From) / float64(dayMs); far < back-7 || v.Left != 0 {
				t.Fatalf("видно %.0f дней из %.0f, осталось страниц %d", far, back, v.Left)
			}
			if v.First != (c.name == "редкая") && c.days > 100 {
				t.Error("не понял, есть ли что-то раньше")
			}
			last := float64(now.UnixMilli())
			for i := len(line) - 1; i >= 0; i-- {
				x := line[i]
				day := (float64(now.UnixMilli()) - x[0]) / float64(dayMs)
				if hole := (last - x[0]) / float64(dayMs); hole > 7 && last > float64(now.UnixMilli()-pricesBack*dayMs) {
					t.Fatalf("дыра в %.1f дня, %.0f дней назад", hole, day)
				}
				last = x[0]
				if want := wave(day) * 1.05; math.Abs(x[1]/want-1) > .1 {
					t.Fatalf("%.0f дней назад цена %.0f, а была %.0f", day, x[1], want)
				}
			}
			sold := 0.
			for _, x := range v.Sold {
				if day := (float64(now.UnixMilli()) - x[0]) / float64(dayMs); day > 5 && day < 15 {
					sold += x[1]
				}
			}
			if math.Abs(sold/(10*c.perDay)-1) > .12 {
				t.Errorf("за десять дней насчитал %.0f продаж, а было %.0f", sold, 10*c.perDay)
			}
			// Второй раз читать то же самое незачем.
			asks := m.asks
			if m.read(t, r, longID, 0); m.asks != asks {
				t.Error("перечитывает прочитанное")
			}
		})
	}
}

// TestPricesTwice: одна и та же страница приходит много раз, а продажи считаются однажды.
func TestPricesTwice(t *testing.T) {
	now := time.Now()
	m := &longMarket{now: now, days: 100, perDay: 40, price: func(float64) float64 { return 1000 }}
	r := openPrices("", "RU")
	page, total, _ := m.History(context.Background(), longID, 0)
	if n := r.add(longID, 0, total, page, now); n != 200 {
		t.Fatal(n)
	}
	next, _, _ := m.History(context.Background(), longID, 150)
	if a, b, c := r.add(longID, 0, total, page, now), r.add(longID, 150, total, next, now), r.add(longID, 150, total, next, now); a != 0 || b < 149 || b > 150 || c != 0 {
		t.Error("посчитал дважды", a, b, c)
	}
	if s := r.book[longID].Spans; len(s) != 1 || s[0].P1-s[0].P0 != 349 {
		t.Error("соседние страницы не склеились", s)
	}
	// Прошло два дня, часть продаж мы не видели, но знаем, сколько их было.
	later := &longMarket{now: now.Add(10 * 24 * time.Hour), days: 110, perDay: 40, price: m.price}
	page, total, _ = later.History(context.Background(), longID, 0)
	r.add(longID, 0, total, page, later.now)
	if s := r.book[longID].Spans; len(s) != 2 || s[1].P0-s[0].P1-1 != 200 {
		t.Error("не заметил пропуск", s)
	}
	if got := r.view(longID, later.now); got.Left == 0 {
		t.Error("пропуск надо дочитать")
	}
}

// TestPricesEnd: дальше какого-то места аукцион историю не отдаёт. Находим это место и
// больше туда не ходим.
func TestPricesEnd(t *testing.T) {
	now := time.Now()
	m := &longMarket{now: now, days: 700, perDay: 100, price: func(float64) float64 { return 1000 }, limit: 10000}
	r := openPrices("", "RU")
	m.read(t, r, longID, 80)
	v := r.view(longID, now)
	if far := float64(now.UnixMilli()-v.From) / float64(dayMs); far < 90 || v.First || v.Left != 0 {
		t.Errorf("отдают сто дней, а прочитал %.0f, осталось %d", far, v.Left)
	}
}

// TestPricesJunk: вещь, переданная другу за рубль, цену дня не портит, а честный рост за
// месяцы не выглядит мусором.
func TestPricesJunk(t *testing.T) {
	now := time.Now()
	m := &longMarket{now: now, days: 60, perDay: 3, price: func(day float64) float64 { return 100000 * math.Pow(2, day/8) }}
	page, total, _ := m.History(context.Background(), longID, 0)
	for i := 4; i < len(page); i += 9 {
		page[i].Price = 2
	}
	r := openPrices("", "RU")
	r.add(longID, 0, total, page, now)
	line := r.view(longID, now).Days["-1/0"]
	if len(line) < 55 {
		t.Fatal("потерял дни:", len(line))
	}
	for _, x := range line {
		day := (float64(now.UnixMilli()) - x[0]) / float64(dayMs)
		if want := m.price(day); x[1] < want*.8 || x[1] > want*1.35 {
			t.Errorf("%.0f дней назад %.0f вместо %.0f", day, x[1], want)
		}
	}
}

// TestPricesFile: накопленное переживает перезапуск, а испорченный файл не затирается.
func TestPricesFile(t *testing.T) {
	now := time.Now()
	path := pricesPath(t.TempDir(), "RU")
	m := &longMarket{now: now, days: 300, perDay: 20, price: func(float64) float64 { return 777 }}
	r := openPrices(path, "RU")
	m.read(t, r, longID, 60)
	was := r.view(longID, now)
	r.save()
	back := openPrices(path, "RU").view(longID, now)
	if len(back.Days["-1/0"]) != len(was.Days["-1/0"]) || len(was.Days["-1/0"]) < 250 || back.From != was.From || len(back.Sold) != len(was.Sold) {
		t.Fatal("забыл:", len(back.Days["-1/0"]), len(was.Days["-1/0"]))
	}
	if err := os.WriteFile(path, []byte("каша"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := openPrices(path, "RU"); len(r.book) != 0 {
		t.Error("прочитал кашу")
	}
	if _, err := os.Stat(path + ".broken"); err != nil {
		t.Error("испорченный файл надо отложить, а не стереть", err)
	}
	if l, _ := filepath.Glob(filepath.Dir(path) + "/*.tmp"); len(l) != 0 {
		t.Error("мусор", l)
	}
}

// TestCaseBands: по графику видно, когда вещь лежала в кейсе и когда её убрали.
func TestCaseBands(t *testing.T) {
	b := caseBands(byName(t, "Контейнер «Берлога-6»"))
	if len(b) != 1 || b[0].Name != "Особый" || time.UnixMilli(b[0].To).UTC().Format("2006-01-02") != "2026-09-02" {
		t.Error(b)
	}
	if b = caseBands(byName(t, "АК-308")); len(b) != 2 || b[0].From > b[1].From {
		t.Error(b)
	}
	if b = caseBands(byName(t, "ZIVCAS Sisyphus-6")); len(b) != 2 || b[0].To != 0 {
		t.Error("когда убрали из Передового, мы не знаем", b)
	}
}
