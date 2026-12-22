package main

import (
	"image"
	"image/color"
	"math"
	"math/rand"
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
	if _, ok := readLots(openPicture(t, "testdata/line.png")); ok {
		t.Error("лоты нашлись в инвентаре")
	}
	if _, ok := readLots(image.NewRGBA(image.Rect(0, 0, 640, 360))); ok {
		t.Error("лоты нашлись на пустом экране")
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
