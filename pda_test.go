package main

import (
	"image"
	"image/color"
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

// Настоящий снимок планшета с восемью лотами. У четвёртого на времени стоит курсор.
func TestReadLots(t *testing.T) {
	page, ok := readLots(openPicture(t, "testdata/lots.png"))
	if !ok || page.Rows != 8 || len(page.Lots) != 8 || page.Money != 952752 {
		t.Fatal(ok, page.Rows, len(page.Lots), page.Money)
	}
	at := func(h, m, s int) time.Duration {
		return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second
	}
	want := []pdaLot{
		{Rank: 1, Amount: 50, Price: 50000, Left: at(44, 31, 34)},
		{Rank: 1, Amount: 50, Price: 50000, Left: at(44, 31, 40)},
		{Rank: 1, Amount: 1, Price: 119999, Left: at(44, 34, 34)},
		{Rank: 1, Amount: 1, Price: 119999},
		{Rank: 1, Amount: 1, Price: 119999, Left: at(44, 34, 51)},
		{Rank: 1, Amount: 1, Price: 119999, Left: at(44, 35, 0)},
		{Rank: 1, Amount: 50, Price: 50000, Left: at(44, 31, 29)},
		{Rank: 4, Amount: 1, Price: 562000, Left: at(46, 28, 19)},
	}
	names := strings.Split("Реагенты Реагенты Стальной_Ежик Стальной_Ежик Стальной_Ежик Стальной_Ежик Реагенты Жар-птица", " ")
	for i, l := range page.Lots {
		w := want[i]
		if nameOf(l.IDs[0]) != strings.ReplaceAll(names[i], "_", " ") || len(l.IDs) != 1 || l.Rank != w.Rank || l.Amount != w.Amount || l.Price != w.Price || l.Left != w.Left || l.Plus != 0 {
			t.Errorf("лот %d: прочитал %s %+v, а там %s %+v", i+1, nameOf(l.IDs[0]), l, names[i], w)
		}
	}
	// А здесь среди лотов есть заточенный, игра пишет его «Харя | +15».
	page, _ = readLots(openPicture(t, "testdata/lots2.png"))
	if page.Rows != 9 || len(page.Lots) != 9 || page.Money != 428837 {
		t.Fatal(page.Rows, len(page.Lots), page.Money)
	}
	if l := page.Lots[1]; nameOf(l.IDs[0]) != "Харя" || l.Plus != 15 || l.Rank != 3 || l.Price != 4000000 || l.Amount != 1 || l.Left != at(47, 56, 15) {
		t.Errorf("заточенный: %+v", l)
	}
	// Длинное название обрезано точками, а лот под курсором светлее и вдвое выше.
	page, _ = readLots(openPicture(t, "testdata/lots3.png"))
	if page.Rows != 8 || len(page.Lots) != 8 {
		t.Fatal(page.Rows, len(page.Lots))
	}
	if l := page.Lots[0]; nameOf(l.IDs[0]) != "Подсумок с аптечками проводника" || l.Price != 10000 || l.Left != at(47, 52, 12) {
		t.Errorf("обрезанное название: %+v", l)
	}
	if l := page.Lots[3]; nameOf(l.IDs[0]) != "Цветущий рыжий папоротник" || l.Amount != 10 || l.Price != 95000 {
		t.Errorf("лот под курсором: %+v", l)
	}
	page, _ = readLots(openPicture(t, "testdata/lots4.png"))
	if page.Rows != 10 || len(page.Lots) != 10 || nameOf(page.Lots[7].IDs[0]) != "Морозец" || page.Lots[7].Amount != 1 || page.Lots[8].Amount != 50 {
		t.Fatal(page.Rows, page.Lots)
	}
	if _, ok := readLots(openPicture(t, "testdata/line.png")); ok {
		t.Error("лоты нашлись в инвентаре")
	}
	if _, ok := readLots(image.NewRGBA(image.Rect(0, 0, 640, 360))); ok {
		t.Error("лоты нашлись на пустом экране")
	}
}

// Вещи, которых в базе нет, читаем по буквам.
func TestSpell(t *testing.T) {
	green := color.RGBA{124, 238, 124, 255}
	for _, k := range []float64{1, 1440. / 1080} {
		page, _ := readLots(fakePDA([]fakeLot{{"Кейс Снеговика", green, 90000, "5 ч 1 мин 2 с"}, {"Ящик рыб", green, 7000, "31 с"}, {"Реагенты", green, 50000, "7 ч 5 мин 0 с"}}, k, 5))
		if len(page.Lots) != 3 {
			t.Fatal(k, page.Rows, len(page.Lots))
		}
		for i, want := range []string{"?Кейс Снеговика", "?Ящик рыб", byName(t, "Реагенты")} {
			if l := page.Lots[i]; l.IDs[0] != want || (l.Pic != "") != unknown(want) || l.Left == 0 {
				t.Errorf("масштаб %.2f: ждал %s, прочитал %+v", k, want, l.IDs)
			}
		}
	}
	// На настоящем экране буквы те же.
	f := loadTahoma()[0]
	img := openPicture(t, "testdata/lots4.png")
	x0, tops, k := findRows(img)
	for i, want := range map[int]string{0: "Реагенты", 1: "Харя | +15", 2: "Подсумок с аптечками провод...", 7: "Морозец", 8: "Текстолит"} {
		px, py := x0+int(k), tops[i]+1
		p, _ := take(img, px, py, x0+int(215*k), tops[i]+int(18.5*k), ownGreen)
		if s, bad := f.spell(p, float64(x0-px)+pdaNameX*k, float64(tops[i]-py)+pdaNameY*k, pdaEm*k); s != want || bad > .05 {
			t.Errorf("прочитал %q вместо %q, %.3f", s, want, bad)
		}
	}
}

// Подарки, протоартефакты и прочее, чего нет в официальной базе. Компоненты
// отличаются одним словом, и путать их нельзя: цены у них разные.
func TestExtraItems(t *testing.T) {
	var extra []Item
	for _, it := range items {
		if it.Icon == "" {
			extra = append(extra, it)
		}
	}
	names := map[string]bool{}
	for _, it := range extra {
		names[it.Name] = true
		if strings.Contains(it.Name, "уровня Ёлочки") {
			t.Error("такого кейса больше нет:", it.Name)
		}
	}
	for _, n := range []string{"Кейс Ёлочки", "Скромный подарок", "Маленький подарок", "Обычный подарок", "Большой подарок", "Огромный подарок", "Протоартефакт", "Контейнер «Фарадей»", "Ящик «Рыб»"} {
		if !names[n] {
			t.Error("нет в списке:", n)
		}
	}
	white, f := color.RGBA{230, 230, 230, 255}, loadTahoma()[0]
	for _, k := range []float64{1, 1440. / 1080} {
		for from := 0; from < len(extra); from += 9 {
			part, lots := extra[from:min(from+9, len(extra))], []fakeLot{}
			for i, it := range part {
				s := it.Name
				for r := []rune(s); f.width(s) > pdaNameMax; { // длинное игра обрезает
					r = r[:len(r)-1]
					s = string(r) + "..."
				}
				lots = append(lots, fakeLot{s, white, int64(1000 + i), "5 ч 1 мин 2 с"})
			}
			page, _ := readLots(fakePDA(lots, k, 5))
			if len(page.Lots) != len(part) {
				t.Fatalf("масштаб %.2f: прочитал %d из %d", k, len(page.Lots), len(part))
			}
			for i, l := range page.Lots {
				if it := part[i]; !slices.Contains(l.IDs, it.ID) || (f.width(it.Name) <= pdaNameMax && len(l.IDs) != 1) || l.Pic == "" {
					t.Errorf("масштаб %.2f: ждал %s, прочитал %v", k, it.Name, l.IDs)
				}
			}
		}
	}
	// Лот, который Барыч раньше прочитал по буквам, теперь привяжется к номеру.
	a, m := lotsApp(t)
	gift, w := byName(t, "Огромный подарок"), a.wallet()
	at := time.Now()
	w.Purchases = []Purchase{
		{N: 1, ID: "?Огромный подарок", Q: -1, Amount: 1, List: 90000, ListAt: at.Add(-time.Hour).UnixMilli(), Ends: at.Add(5 * time.Hour).UnixMilli(), Pic: "AAAA", NoCost: true},
		{N: 2, ID: "?Ящик рыб", Q: -1, Amount: 1, List: 5, NoCost: true},
		{N: 3, ID: "?Кейс ёлочки", Q: -1, Amount: 1, List: 5, NoCost: true}}
	a.learn()
	if w.Purchases[0].ID != gift || w.Purchases[0].Pic != "AAAA" || w.Purchases[1].ID != byName(t, "Ящик «Рыб»") || w.Purchases[2].ID != byName(t, "Кейс Ёлочки") {
		t.Fatalf("%+v", w.Purchases)
	}
	// И то, что его уже купили, Барыч узнает из истории.
	m.lots[gift] = []Lot{{Buyout: 99000, Amount: 1, V: Variant{Q: -1}, End: stamp(at.Add(time.Hour))}}
	m.sales[gift] = []Sale{{Price: 90000, Amount: 1, V: Variant{Q: -1}, Time: stamp(at.Add(-20 * time.Minute))}}
	a.track(gift)
	scanNow(t, a, gift)
	if p := w.Purchases[0]; p.Sold != 90000 || p.Mail == 0 {
		t.Errorf("продажу не нашёл: %+v", p)
	}
}

type fakeLot struct {
	name  string
	ink   color.RGBA
	price int64
	left  string
}

// Рисует планшет с выдуманными лотами в нужном размере.
func fakePDA(lots []fakeLot, k float64, bill int64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, int(620*k), int(520*k)))
	for i := range img.Pix {
		img.Pix[i] = []uint8{18, 20, 21, 255}[i%4]
	}
	x0, y0 := math.Round(60*k), math.Round(30*k)
	t := loadTahoma()[0]
	say := func(s string, x, base, em float64, c color.RGBA) {
		p := newPatch(img.Rect.Dx(), int(em*2))
		top := int(base - em*1.4)
		t.write(p, s, x, base-float64(top), em)
		for i, v := range p.p {
			if v > 0 {
				j := img.PixOffset(i%p.w, top+i/p.w)
				for n, to := range []uint8{c.R, c.G, c.B} {
					was := float64(img.Pix[j+n])
					img.Pix[j+n] = uint8(was + (float64(to)-was)*math.Min(v, 1))
				}
			}
		}
	}
	for i, l := range lots {
		top := math.Round(y0 + float64(i)*pdaRow*k)
		for y := int(top); y < int(math.Round(y0+float64(i+1)*pdaRow*k))-max(int(k), 1); y++ {
			for x := int(x0); x < int(x0+pdaWide*k); x++ {
				img.Set(x, y, color.RGBA{20, 36, 21, 255})
			}
		}
		say(l.name, x0+pdaNameX*k, top+pdaNameY*k, pdaEm*k, l.ink)
		say("Осталось "+l.left, x0+pdaNameX*k, top+pdaTimeY*k, pdaEm*k, color.RGBA{201, 173, 46, 255})
		s := strings.TrimSuffix(strings.ReplaceAll(money(l.price), "\u00a0", " "), " ₽") + " рублей"
		say(s, x0+pdaPriceX*k-t.width(s)*pdaEm*k/2, top+pdaPriceY*k, pdaEm*k, color.RGBA{255, 255, 255, 255})
	}
	s := "Счет: " + strings.TrimSuffix(strings.ReplaceAll(money(bill), "\u00a0", " "), " ₽") + " руб."
	say(s, x0+pdaBillX*k-t.width(s)*pdaBillEm*k, y0+pdaBillY*k, pdaBillEm*k, color.RGBA{145, 145, 145, 255})
	return img
}

func TestReadLotsAnySize(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	inks := []color.RGBA{{230, 230, 230, 255}, {124, 238, 124, 255}, {95, 169, 239, 255}, {220, 120, 240, 255}, {255, 87, 103, 255}, {246, 201, 69, 255}}
	names := loadTahoma()[0].names()
	for _, k := range []float64{900. / 1080, 1, 1440. / 1080, 2} {
		seen, missed := 0, 0
		for n := 0; n < 4; n++ {
			var lots []fakeLot
			for i := 0; i < 9; i++ {
				c := names[r.Intn(len(names))]
				for c.w > 15 {
					c = names[r.Intn(len(names))]
				}
				left := []string{"46 ч 28 мин 19 с", "7 ч 5 мин 0 с", "59 мин 8 с", "31 с"}[r.Intn(4)]
				lots = append(lots, fakeLot{c.s, inks[r.Intn(len(inks))], 1 + r.Int63n([]int64{900, 90000, 9000000, 900000000}[i%4]), left})
			}
			bill := r.Int63n(90000000)
			page, ok := readLots(fakePDA(lots, k, bill))
			if !ok || page.Rows != 9 || page.Money != bill {
				t.Fatal(k, ok, page.Rows, page.Money, bill)
			}
			seen += len(lots)
			missed += len(lots) - len(page.Lots)
			j := 0
			for _, l := range page.Lots {
				for j < len(lots) && lots[j].price != l.Price {
					j++
				}
				if j == len(lots) {
					t.Fatalf("масштаб %.2f: такой цены нет %+v", k, l)
				}
				name := nameOf(l.IDs[0])
				if l.Plus > 0 {
					name += " | +" + itoa(int64(l.Plus))
				}
				if cut, long := strings.CutSuffix(lots[j].name, "..."); long && strings.HasPrefix(name, cut) {
					name = lots[j].name // игра такое обрезает
				}
				if name != lots[j].name || inks[l.Rank] != lots[j].ink || l.Left != parseLeft(lots[j].left) {
					t.Errorf("масштаб %.2f: на экране %+v, прочитал %s %+v", k, lots[j], name, l)
				}
			}
		}
		if missed > seen/20 {
			t.Errorf("масштаб %.2f: пропустил %d из %d", k, missed, seen)
		}
	}
}
