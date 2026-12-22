package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"os"
	"strings"
	"testing"

	"golang.org/x/image/draw"
)

// Рисует строку «Рубль | 123 456 руб.» так же, как её рисует игра: цифры с
// долями точки, буквы из образцов. h это высота цифр, zoom растягивает готовое.
func moneyLine(r *rand.Rand, sum int64, h, zoom float64, word bool) *image.RGBA {
	src, err := png.Decode(bytes.NewReader(glyphPNG))
	if err != nil {
		panic(err)
	}
	by := map[rune][]image.Rectangle{}
	for _, l := range strings.Split(strings.TrimSpace(glyphList), "\n") {
		var c string
		var x, y, w, h int
		fmt.Sscan(l, &c, &x, &y, &w, &h)
		by[[]rune(c)[0]] = append(by[[]rune(c)[0]], image.Rect(x, y, x+w, y+h))
	}
	digitsOnce.Do(loadDigits)
	W, H := int(h*26), int(h*4)
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	bg := func(x, y int) float64 { return 34 + float64(x+y)/h/3 }
	set := func(x, y int, v float64) {
		c := uint8(v)
		img.Set(x, y, color.RGBA{c, c, c + 1, 255})
	}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			set(x, y, bg(x, y)+float64(r.Intn(3)))
		}
	}
	base := math.Round(h * 2.4)
	k := h / 12.14
	put := func(x float64, c rune, down float64) float64 {
		s := by[c][r.Intn(len(by[c]))]
		x0, x1 := int(math.Round(x)), int(math.Round(x+float64(s.Dx())*k))
		y1 := int(base + math.Round(down*k))
		draw.CatmullRom.Scale(img, image.Rect(x0, y1-int(math.Round(float64(s.Dy())*k)), x1, y1), src, s, draw.Over, nil)
		return float64(x1) + k
	}
	x := h * 2
	if word {
		x = put(x, 'Р', 0)
		x = put(x, 'у', 4)
		put(x, 'б', 0)
	}
	x = h*2 + h*4.3
	if word {
		for y := 0; y < int(base+k); y++ {
			set(int(x-h*.55), y, 175)
		}
	}
	x += r.Float64() - .5
	y0 := base - h + (r.Float64()-.5)*.2
	s := itoa(sum)
	w, rows := int(h)+2, int(h*1.3)
	buf := make([]float64, w*rows)
	for i, c := range s {
		// Игра ставит каждую цифру не совсем ровно.
		at := x + (r.Float64()-.5)*.8
		px, py := int(math.Floor(at)), int(y0)-1
		drawDigit(int(c-'0'), at, y0, h, px, py, w, rows, buf)
		for j, v := range buf {
			if v > 0 {
				a, b := px+j%w, py+j/w
				was, _, _, _ := img.At(a, b).RGBA()
				set(a, b, float64(was>>8)+(175-bg(a, b))*v)
			}
		}
		x += digitDX * h
		if left := len(s) - 1 - i; left > 0 && left%3 == 0 {
			x += spaceDX * h
		}
	}
	x += (tailDX - digitDX) * h
	x = put(x, 'р', 4)
	x = put(x, 'у', 4)
	put(x, 'б', 0)
	if zoom == 1 {
		return img
	}
	big := image.NewRGBA(image.Rect(0, 0, int(float64(W)*zoom), int(float64(H)*zoom)))
	draw.BiLinear.Scale(big, big.Rect, img, img.Rect, draw.Src, nil)
	return big
}

func TestReadMoney(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	try := func(name string, h, zoom float64, n int) {
		ok := 0
		for i := 0; i < n; i++ {
			sum := r.Int63n([]int64{10, 1000, 100000, 10000000, 1000000000}[i%5])
			got, _, saw := readMoney(moneyLine(r, sum, h, zoom, true))
			if saw == sawMoney && got != sum {
				t.Fatalf("%s: на экране %d, прочитал %d", name, sum, got)
			}
			if saw == sawMoney {
				ok++
			}
		}
		if ok < n*99/100 {
			t.Errorf("%s: прочитал только %d из %d", name, ok, n)
		}
	}
	try("Full HD", 12.14, 1, 500)
	try("1600 на 900", 10.1, 1, 100)
	try("2560 на 1440", 16.2, 1, 100)
	try("4K", 24.3, 1, 100)
	try("растянутая картинка", 12.14, 1.5, 100)

	// Цена в чужом лоте тоже кончается на «руб.», но слова «Рубль» перед ней нет.
	if _, _, saw := readMoney(moneyLine(r, 357000, 12.14, 1, false)); saw != sawNothing {
		t.Fatal("чужая цена принята за баланс")
	}
	if _, _, saw := readMoney(image.NewRGBA(image.Rect(0, 0, 640, 360))); saw != sawNothing {
		t.Fatal("деньги на пустом экране")
	}
}

func openPicture(t *testing.T, path string) *image.RGBA {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy()))
	draw.Draw(img, img.Rect, src, src.Bounds().Min, draw.Src)
	return img
}

// Куски настоящего экрана: строка с деньгами и числа со всеми десятью цифрами.
func TestRealScreen(t *testing.T) {
	for file, want := range map[string]int64{"line": 357177, "line2": 1282656} {
		if sum, _, saw := readMoney(openPicture(t, "testdata/"+file+".png")); saw != sawMoney || sum != want {
			t.Fatal("настоящая строка", want, sum, saw)
		}
	}
	l := toLum(openPicture(t, "testdata/numbers.png"))
	list, err := os.ReadFile("testdata/numbers.txt")
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewSource(1))
	seen := map[rune]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(list)), "\n") {
		var s string
		var x, y, h float64
		fmt.Sscan(line, &s, &x, &y, &h)
		last := x + float64(len(s)-1)*digitDX*h
		right, pad := int(last+digitDX*h), int(h/3)+1
		part, ok := l.strip(int(x-.8), int(y)-pad, right+3, int(math.Ceil(y+h))+pad, int(x), right)
		if !ok {
			t.Fatal(s)
		}
		// Наш рисунок цифры должен совпадать с игрой с большим запасом. У «4»
		// перекладина стояла ниже, чем в игре, и баланс с четвёркой не читался.
		debugDigits = func(d int, d1, _ float64) {
			if d1 > .03 {
				t.Errorf("%s: рисунок цифры %d не похож на игру: %.3f", s, d, d1)
			}
		}
		part.number(place{last, y, h})
		debugDigits = nil
		for i := 0; i < 5; i++ {
			// Место задаём неточно, как бывает на самом деле.
			off := func() float64 { return (r.Float64()*2 - 1) * h / 12 }
			if sum, _, sure := part.number(place{last + off(), y + off(), h * (1 + (r.Float64()*2-1)*.04)}); !sure || itoa(sum) != s {
				t.Errorf("на экране %s, прочитал %d, уверен: %v", s, sum, sure)
			}
		}
		for _, c := range s {
			seen[c] = true
		}
	}
	if len(seen) != 10 {
		t.Error("проверены не все цифры", seen)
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
