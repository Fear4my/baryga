package main

import (
	"bytes"
	_ "embed"
	"image/png"
	"math"
	"sync"
)

// Читает само число. В шрифте игры все цифры одинаковой ширины, поэтому место
// каждой известно заранее. Программа сама рисует на этом месте все десять цифр
// по очереди и смотрит, какая совпала с экраном.

//go:embed vision/digits.png
var digitPNG []byte // цифры от 0 до 9, крупно

// Размеры в высотах цифры.
const (
	bigH    = 64    // высота цифры в файле
	bigPad  = 4     // запас сверху и снизу
	digitDX = .9117 // шаг между цифрами
	spaceDX = .293  // пробел между тысячами
	tailDX  = 1.351 // от начала последней цифры до «р» в слове «руб.»
)

var (
	digitsOnce sync.Once
	digitSums  [10][]float64 // суммы по прямоугольникам: средняя яркость любого куска за четыре сложения
	digitCells [10]int
)

const bigW, bigFull = 64, bigH + 2*bigPad

func loadDigits() {
	img, err := png.Decode(bytes.NewReader(digitPNG))
	if err != nil {
		return
	}
	for d := range digitSums {
		s := make([]float64, (bigW+1)*(bigFull+1))
		for y := 0; y < bigFull; y++ {
			row := 0.0
			for x := 0; x < bigW; x++ {
				v, _, _, _ := img.At(d*bigW+x, y).RGBA()
				row += float64(v) / 65535
				s[(y+1)*(bigW+1)+x+1] = s[y*(bigW+1)+x+1] + row
			}
		}
		digitSums[d] = s
	}
}

// inkTo это сколько краски у цифры левее x и выше y, в точках крупного рисунка.
func inkTo(s []float64, x, y float64) float64 {
	x, y = math.Min(math.Max(x, 0), bigW), math.Min(math.Max(y, 0), bigFull)
	ix, iy := min(int(x), bigW-1), min(int(y), bigFull-1)
	fx, fy := x-float64(ix), y-float64(iy)
	i := iy*(bigW+1) + ix
	return (s[i]*(1-fx)+s[i+1]*fx)*(1-fy) + (s[i+bigW+1]*(1-fx)+s[i+bigW+2]*fx)*fy
}

// drawDigit считает, насколько цифра закрасит каждую точку экрана, если её
// левый верхний угол стоит в (x0, y0), а высота равна h.
func drawDigit(d int, x0, y0, h float64, x, y, w, rows int, out []float64) {
	k := bigH / h
	s := digitSums[d]
	for j := 0; j < rows; j++ {
		t := (float64(y+j)-y0)*k + bigPad
		prevA, prevB := 0.0, 0.0
		for i := 0; i <= w; i++ {
			l := (float64(x+i)-x0)*k + 2
			a, b := inkTo(s, l, t), inkTo(s, l, t+k)
			if i > 0 {
				out[j*w+i-1] = (b - a - prevB + prevA) / (k * k)
			}
			prevA, prevB = a, b
		}
	}
}

// strip это кусок экрана с числом: 0 это фон, 1 это цвет букв.
type strip struct {
	x, y, w, h int
	p          []float64
}

func (l lum) strip(x0, y0, x1, y1 int, textX0, textX1 int) (strip, bool) {
	x0, y0, x1, y1 = max(x0, 0), max(y0, 0), min(x1, l.w), min(y1, l.h)
	s := strip{x: x0, y: y0, w: x1 - x0, h: y1 - y0}
	if s.w <= 0 || s.h <= 0 {
		return s, false
	}
	// Яркость букв берём у «руб.»: там точно текст.
	var all [256]int
	n := 0
	for y := y0; y < y1; y++ {
		for x := max(textX0, 0); x < min(textX1, l.w); x++ {
			all[l.p[y*l.w+x]]++
			n++
		}
	}
	top, left := 255, max(n/50, 3)
	for ; top > 0 && left > 0; top-- {
		left -= all[top]
	}
	s.p = make([]float64, s.w*s.h)
	for x := 0; x < s.w; x++ {
		// Фон у каждого столбца свой: берём его над цифрами и под ними.
		var v [6]float64
		for i := range v {
			y := y0 + i
			if i >= 3 {
				y = y1 - 1 - (i - 3)
			}
			v[i] = float64(l.p[min(max(y, 0), l.h-1)*l.w+x0+x])
		}
		bg := math.Min((v[0]+v[1]+v[2])/3, (v[3]+v[4]+v[5])/3)
		span := float64(top) - bg
		if span < 40 {
			return s, false
		}
		for y := 0; y < s.h; y++ {
			s.p[y*s.w+x] = math.Min(math.Max((float64(l.p[(y0+y)*l.w+x0+x])-bg)/span, 0), 1.1)
		}
	}
	return s, true
}

// miss говорит, насколько цифра d не совпала с тем, что на экране: 0 это
// точь-в-точь, 1 это совсем не то.
func (s strip) miss(d int, x0, y0, h float64, buf []float64) float64 {
	x, w := int(math.Floor(x0)), int(math.Ceil(h*digitDX))+1
	drawDigit(d, x0, y0, h, x, s.y, w, s.h, buf)
	e, all := 0.0, 1e-6
	for i := 0; i < w; i++ {
		mine := s.mine(x+i, x0, h)
		for j := 0; j < s.h; j++ {
			v, was := buf[j*w+i], 0.0
			if mine {
				was = s.at(x+i, s.y+j)
			}
			e += (v - was) * (v - was)
			all += v*v + was*was
		}
	}
	return e / all
}

// tryDigit сравнивает место одной цифры со всеми десятью. Возвращает лучшую,
// насколько она не совпала и насколько не совпала следующая за ней.
func (s strip) tryDigit(x0, y0, h float64, buf []float64) (best int, d1, d2 float64) {
	d1, d2 = 9, 9
	for d := 0; d < 10; d++ {
		switch e := s.miss(d, x0, y0, h, buf); {
		case e < d1:
			d2, d1, best = d1, e, d
		case e < d2:
			d2 = e
		}
	}
	return
}

// settle делает то же, что tryDigit, но даёт каждой цифре чуть подвинуться:
// игра ставит их на экран не совсем ровно. Поблажка всем десяти одинаковая.
func (s strip) settle(x0, y0, h float64, buf []float64) (best int, d1, d2 float64) {
	d1, d2 = 9, 9
	for d := 0; d < 10; d++ {
		e := 9.0
		for dx := -.6; dx < .61; dx += .15 {
			e = math.Min(e, s.miss(d, x0+dx, y0, h, buf))
		}
		switch {
		case e < d1:
			d2, d1, best = d1, e, d
		case e < d2:
			d2 = e
		}
	}
	return
}

func (s strip) at(x, y int) float64 {
	x, y = x-s.x, y-s.y
	if x < 0 || y < 0 || x >= s.w || y >= s.h {
		return 0
	}
	return s.p[y*s.w+x]
}

// mine говорит, что столбец принадлежит этой цифре, а не соседней.
func (s strip) mine(x int, x0, h float64) bool {
	c := float64(x) + .5
	return c >= x0 && c < x0+h*digitDX
}

// place это где стоит число: левый край последней цифры, верх и высота.
type place struct{ x, y, h float64 }

func (p place) digit(i int) float64 {
	return p.x - (float64(i)*digitDX+float64(i/3)*spaceDX)*p.h
}

const maxDigits = 13

// edge говорит, что цифры кончились: дальше пусто или черта во всю высоту.
func (s strip) edge(p place, i int) bool {
	x0 := p.digit(i)
	if x0 < float64(s.x) {
		return true
	}
	sum := 0.0
	for x := int(math.Floor(x0)); x < int(math.Ceil(x0+p.h*digitDX)); x++ {
		if !s.mine(x, x0, p.h) {
			continue
		}
		bar := true
		for y := s.y; y < s.y+s.h; y++ {
			v := s.at(x, y)
			sum += v
			// Черта начинается выше цифр, у единицы над головой пусто.
			bar = bar && (v > .3 || float64(y) > p.y+p.h-2)
		}
		if bar {
			return true
		}
	}
	return sum < p.h*p.h*.05
}

const (
	sureDigit = .10  // насколько цифра может не совпасть с рисунком
	sureGap   = .025 // насколько следующая должна быть хуже
	sureTimes = 1.7  // и во сколько раз
)

func sureOf(d1, d2 float64) bool {
	return d1 <= sureDigit && d2-d1 >= sureGap && d2 >= d1*sureTimes
}

// number читает число, которое кончается перед «руб.»: tail это левый край
// «р», base низ цифр, h примерная высота.
func (l lum) number(tail, base, h float64) (sum int64, left float64, ok bool) {
	pad := int(h/3) + 1
	s, ok := l.strip(int(tail-h*14), int(base-h)-pad, int(tail), int(base)+pad+1, int(tail), int(tail+h*2.4))
	if !ok {
		return 0, 0, false
	}
	// Очень крупный текст уменьшаем: точности хватает, а считать быстрее.
	k := 1
	for h/float64(k) >= 24 {
		k++
	}
	f := float64(k)
	x0, y0 := float64(s.x), float64(s.y)
	sum, left, ok = s.shrink(k).number(place{(tail - tailDX*h - x0) / f, (base - h - y0) / f, h / f})
	return sum, left*f + x0, ok
}

// shrink уменьшает кусок в k раз, начало координат ставит в его угол.
func (s strip) shrink(k int) strip {
	o := strip{w: s.w / k, h: s.h / k}
	o.p = make([]float64, o.w*o.h)
	for y := 0; y < o.h*k; y++ {
		for x := 0; x < o.w*k; x++ {
			o.p[y/k*o.w+x/k] += s.p[y*s.w+x] / float64(k*k)
		}
	}
	return o
}

func (s strip) number(p place) (sum int64, left float64, ok bool) {
	digitsOnce.Do(loadDigits)
	if digitSums[0] == nil {
		return 0, 0, false
	}
	buf := make([]float64, (int(p.h*1.3)+4)*(s.h+1))
	count := func(q place) int {
		n := 0
		for n < maxDigits && !s.edge(q, n) {
			n++
		}
		return n
	}
	// Обычно число стоит там, где ждали. Если нет, ищем шире.
	if sum, left, ok = s.from(p, .75, 0, count, buf); !ok {
		sum, left, ok = s.from(p, 1.5, .06, count, buf)
	}
	return
}

// from ищет точное место числа недалеко от p и читает его.
func (s strip) from(p place, far, tall float64, count func(place) int, buf []float64) (sum int64, left float64, ok bool) {
	// Сначала грубо ищем место по двум последним цифрам, потом уточняем по всем.
	n := min(count(p), 2)
	if n == 0 {
		return 0, 0, false
	}
	best, low := p, math.Inf(1)
	unit := p.h / 12
	read := make([]int, maxDigits)
	for dh := -tall; dh <= tall+.001; dh += .03 {
		for dx := -far; dx <= far+.01; dx += .375 {
			for dy := -far; dy <= far+.01; dy += .375 {
				q := place{p.x + dx*unit, p.y + dy*unit, p.h * (1 + dh)}
				e := 0.0
				for i := 0; i < n; i++ {
					_, d, _ := s.tryDigit(q.digit(i), q.y, q.h, buf)
					e += d
				}
				if e < low {
					best, low = q, e
				}
			}
		}
	}
	// Дальше двигаем уже прочитанные цифры целиком, пока не лягут как можно точнее.
	for round := 0; round < 2; round++ {
		n = max(count(best), 1)
		for i := range read[:n] {
			read[i], _, _ = s.tryDigit(best.digit(i), best.y, best.h, buf)
		}
		score := func(q place) (e float64) {
			for i, d := range read[:n] {
				e += s.miss(d, q.digit(i), q.y, q.h, buf)
			}
			return
		}
		low = score(best)
		for step := .25 * unit; step > .03*unit; {
			from := best
			for _, q := range []place{{best.x - step, best.y, best.h}, {best.x + step, best.y, best.h}, {best.x, best.y - step, best.h},
				{best.x, best.y + step, best.h}, {best.x, best.y, best.h - step/2}, {best.x, best.y, best.h + step/2}, {best.x, best.y - step/2, best.h + step/2}, {best.x, best.y + step/2, best.h - step/2}} {
				if e := score(q); e < low {
					best, low = q, e
				}
			}
			if best == from {
				step /= 2
			}
		}
	}
	pow := int64(1)
	ok = n < maxDigits
	for i := 0; i < n; i++ {
		d, d1, d2 := s.settle(best.digit(i), best.y, best.h, buf)
		if !sureOf(d1, d2) {
			// Мелкую цифру бывает легче узнать, когда она стоит ровно на своём месте.
			e, e1, e2 := s.tryDigit(best.digit(i), best.y, best.h, buf)
			ok = ok && e == d && sureOf(e1, e2)
		}
		if debugDigits != nil {
			debugDigits(d, d1, d2)
		}
		sum += int64(d) * pow
		pow *= 10
	}
	if n > 1 && sum < pow/10 {
		ok = false // число с нуля не начинается
	}
	return sum, best.digit(n - 1), ok
}

var debugDigits func(d int, d1, d2 float64)
