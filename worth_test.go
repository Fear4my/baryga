package main

import (
	"context"
	"errors"
	"image"
	"strings"
	"testing"
	"time"
)

// twoWeeks это продажи за две недели, по шесть в день. price говорит, почём
// вещь брали столько дней назад.
func twoWeeks(now time.Time, v Variant, amount int32, price func(day int) float64) (out []Sale) {
	for i := 0; i < 14*6; i++ {
		day := i / 6
		wobble := 1 + float64(i%3-1)*.01
		out = append(out, Sale{Amount: amount, Price: int64(price(day) * wobble * float64(amount)), Time: stamp(now.Add(-time.Duration(i*4)*time.Hour - time.Hour)), V: v})
	}
	return
}

func TestAdvice(t *testing.T) {
	flat := func(int) float64 { return 1000 }
	for _, c := range []struct {
		name, want string
		cheap      float64 // цена соседних лотов, 0 если их нет
		price      func(day int) float64
	}{
		{"ровно", "ok", 0, flat},
		{"взлетело", "sell", 0, func(d int) float64 {
			if d < 2 {
				return 1300
			}
			return 1000
		}},
		{"просело вчера", "wait", 0, func(d int) float64 {
			if d < 2 {
				return 850
			}
			return 1000
		}},
		{"падает вторую неделю", "fall", 0, func(d int) float64 { return 700 + 30*float64(d) }},
		{"начало дорожать", "rise", 0, func(d int) float64 {
			if d < 2 {
				return 1060
			}
			return 1000
		}},
		// Продажи ровные, но рядом уже стоят дешёвые лоты: по обычной цене не возьмут.
		{"соседи дешевле", "wait", 880, flat},
	} {
		w := worthItem{ID: "7l127", Q: -1, Amount: 20}
		list := twoWeeks(t0, plain, 20, c.price)
		unit := c.price(0)
		var lots []Lot
		if c.cheap > 0 {
			unit = c.cheap
			lots = []Lot{lot(int64(c.cheap*20), 20, plain)}
		}
		w.price(int64(unit), lots, list, 14, 5, t0)
		if w.Verdict != c.want || w.Say == "" || w.Brief == "" || !w.Done {
			t.Errorf("%s: вышло %q (%s), а ждали %q", c.name, w.Verdict, w.Say, c.want)
		}
		if w.Total != int64(unit)*20 || w.Net != netOf(w.Total, 5) || w.Net >= w.Total {
			t.Errorf("%s: деньги %d и %d", c.name, w.Total, w.Net)
		}
		if w.PerDay < 5 || w.PerDay > 7 {
			t.Errorf("%s: в день продаётся %.1f, а ждали 6", c.name, w.PerDay)
		}
	}
	// Продаж почти нет, значит, и совета нет.
	w := worthItem{ID: "7l127", Q: -1, Amount: 1}
	w.price(0, []Lot{lot(5000, 1, plain)}, sales(2, 1000, 1, plain), 14, 5, t0)
	if w.Verdict != "few" || w.Net != 0 {
		t.Error("две продажи", w)
	}
	w = worthItem{ID: "7l127", Q: -1, Amount: 1}
	w.price(0, nil, nil, 14, 5, t0)
	if w.Verdict != "never" {
		t.Error("вещи нет на аукционе", w)
	}
}

// TestWorth: от картинки до цен.
func TestWorth(t *testing.T) {
	a, m := lotsApp(t)
	now := time.Now()
	dust, leaf := byName(t, "Аномальная пыль"), byName(t, "Янтарная полынь")
	m.sales[dust] = twoWeeks(now, plain, 100, func(d int) float64 {
		if d < 2 {
			return 1300
		}
		return 1000
	})
	m.sales[leaf] = twoWeeks(now, plain, 20, func(int) float64 { return 5000 })
	img := openPicture(t, "testdata/bag1.png")
	a.readAndPrice(context.Background(), a.lookWorth(), img, image.Rect(150, 25, 365, 95), 1)
	v := a.worthNow()
	if v == nil || v.Look || v.Err != "" || len(v.Items) != 3 {
		t.Fatalf("%+v", v)
	}
	ball, d, l := v.Items[0], v.Items[1], v.Items[2]
	if ball.ID != "" || ball.Verdict != "unknown" || ball.Pic == "" || !ball.Done {
		t.Error("незнакомая вещь", ball.ID, ball.Verdict)
	}
	if d.ID != dust || d.Amount != 138 || d.Verdict != "sell" || d.Unit < 1200 || d.Unit > 1350 || d.Usual < 950 || d.Usual > 1050 {
		t.Errorf("пыль %+v", d)
	}
	if l.ID != leaf || l.Amount != 18 || l.Verdict != "ok" || l.Total != l.Unit*18 {
		t.Errorf("полынь %+v", l)
	}

	// Размер клеток угадали неверно, например игра в маленьком окне. Всё равно узнаём.
	a.readAndPrice(context.Background(), a.lookWorth(), img, image.Rect(150, 25, 365, 95), .45)
	if v := a.worthNow(); len(v.Items) != 3 || v.Items[1].ID != dust {
		t.Error("при неверной подсказке", v.Err, len(v.Items))
	}

	// Пока смотрели старую картинку, обвели новую. Старый ответ уже не нужен.
	old, fresh := a.lookWorth(), a.lookWorth()
	a.readAndPrice(context.Background(), old, img, img.Rect, 1)
	if got := a.worthNow(); !got.Look || len(got.Items) != 0 {
		t.Error("старая картинка затёрла новую")
	}
	blank := image.NewRGBA(image.Rect(0, 0, 300, 200))
	a.readAndPrice(context.Background(), fresh, blank, blank.Rect, 1)
	if got := a.worthNow(); got.Look || got.Err != errNoGrid.Error() {
		t.Error("на пустой картинке", got)
	}
}

type brokenMarket struct{ testMarket }

func (m *brokenMarket) Lots(context.Context, string, int) ([]Lot, int, error) {
	return nil, 0, errors.New("нет связи")
}

func TestWorthOffline(t *testing.T) {
	a, _ := lotsApp(t)
	a.market = &brokenMarket{}
	a.appraise(context.Background(), a.lookWorth(), []bagThing{{IDs: []string{"7l127"}, Rank: 2, Amount: 5}}, nil)
	if w := a.worthNow().Items[0]; w.Verdict != "err" || w.Unit != 0 {
		t.Errorf("%+v", w)
	}
}

func TestPickKey(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range overlayKeys {
		if p := pickKey(k); seen[p] || !strings.HasPrefix(p, "Ctrl+") || p == "Ctrl+Insert" {
			t.Error(k, p)
		} else {
			seen[p] = true
		}
	}
}
