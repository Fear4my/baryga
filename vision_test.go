package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"golang.org/x/image/draw"
)

// Рисует строку «Рубль | 123 456 руб.» из образцов, как она выглядит в инвентаре.
func moneyLine(t *testing.T, r *rand.Rand, sum int64, scale float64, word bool) *image.RGBA {
	src, err := png.Decode(bytes.NewReader(glyphPNG))
	if err != nil {
		t.Fatal(err)
	}
	by := map[rune][]image.Rectangle{}
	for _, l := range strings.Split(strings.TrimSpace(glyphList), "\n") {
		var c string
		var x, y, w, h int
		fmt.Sscan(l, &c, &x, &y, &w, &h)
		by[[]rune(c)[0]] = append(by[[]rune(c)[0]], image.Rect(x, y, x+w, y+h))
	}
	img := image.NewRGBA(image.Rect(0, 0, 330, 70))
	for y := 0; y < 70; y++ {
		for x := 0; x < 330; x++ {
			v := uint8(34 + (x+y)/40 + r.Intn(3))
			img.Set(x, y, color.RGBA{v, v + 1, v + 2, 255})
		}
	}
	const base = 40
	put := func(x int, c rune, h, bottom int) int {
		s := by[c][r.Intn(len(by[c]))]
		w := (s.Dx()*h + s.Dy()/2) / s.Dy()
		draw.CatmullRom.Scale(img, image.Rect(x, bottom-h, x+w, bottom), src, s, draw.Over, nil)
		return x + w + 1 + r.Intn(2)
	}
	x := 30
	if word {
		x = put(x, 'Р', 12, base)
		x = put(x, 'у', 13, base+4)
		put(x, 'б', 12, base)
	}
	x = 88
	s := itoa(sum)
	for i, c := range s {
		x = put(x, c, 12, base)
		if left := len(s) - 1 - i; left > 0 && left%3 == 0 {
			x += 5
		}
	}
	x += 6
	x = put(x, 'р', 13, base+4)
	x = put(x, 'у', 13, base+4)
	put(x, 'б', 12, base)
	big := image.NewRGBA(image.Rect(0, 0, int(330*scale), int(70*scale)))
	draw.BiLinear.Scale(big, big.Rect, img, img.Rect, draw.Src, nil)
	return big
}

func TestReadMoney(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for _, scale := range []float64{1, 4.0 / 3, 2} {
		ok := 0
		for i := 0; i < 300; i++ {
			sum := r.Int63n([]int64{10, 1000, 100000, 10000000, 1000000000}[i%5])
			got, _, saw := readMoney(moneyLine(t, r, sum, scale, true))
			if saw == sawMoney && got != sum {
				t.Fatalf("масштаб %.2f: на экране %d, прочитал %d", scale, sum, got)
			}
			if saw == sawMoney {
				ok++
			}
		}
		if ok < 200 {
			t.Errorf("масштаб %.2f: прочитал только %d из 300", scale, ok)
		}
	}
	// Цена в чужом лоте тоже кончается на «руб.», но слова «Рубль» перед ней нет.
	if _, _, saw := readMoney(moneyLine(t, r, 357000, 1, false)); saw != sawNothing {
		t.Fatal("чужая цена принята за баланс")
	}
	if _, _, saw := readMoney(image.NewRGBA(image.Rect(0, 0, 640, 360))); saw != sawNothing {
		t.Fatal("деньги на пустом экране")
	}
}

func TestSeenMoneyAndBuy(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.market = newAPI("http://127.0.0.1:1", "RU", "1", "2", a.lim)
	deal := Deal{Key: "k", ID: "9nd0", Buy: 150000, SellTotal: 200000, Amount: 1}
	a.st = map[string]*itemState{"9nd0": {id: "9nd0", deals: []Deal{deal}}}
	if !a.seeMoney(357177) || a.wallet().Balance != 357177 || a.seeMoney(357177) {
		t.Fatal(a.wallet())
	}
	// Купил в игре, заглянул в инвентарь, и только потом нажал «Купил».
	a.seeMoney(207177)
	if _, err := a.buy("k"); err != nil || a.wallet().Balance != 207177 || a.wallet().invested() != 150000 {
		t.Fatal("деньги вычли дважды", err, a.wallet())
	}
	if a.unbuy(1) != nil || a.wallet().Balance != 207177 {
		t.Fatal("отмена вернула лишнее", a.wallet())
	}
	// Наоборот: сначала нажал, потом увидели.
	if _, err := a.buy("k"); err != nil || a.wallet().Balance != 57177 || a.seeMoney(57177) {
		t.Fatal(err, a.wallet())
	}
	a.market = newDemo(1)
	if a.seeMoney(5) || a.wallet().Balance != 2000000 {
		t.Fatal("настоящие деньги попали в демо")
	}
}
