package main

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"
	"math"
	"sort"
	"strings"
	"sync"
)

// Читает деньги с картинки экрана, когда открыт инвентарь.
//
// На экране ищется строка «Рубль | 357 177 руб.». Буквы и цифры сравниваются
// с образцами из файла vision/glyphs.png. Если хоть что-то непохоже, строка
// пропускается: лучше не обновить баланс, чем показать неправильный.

//go:embed vision/glyphs.png
var glyphPNG []byte

//go:embed vision/glyphs.txt
var glyphList string // по строке на образец: знак, x, y, ширина, высота

const (
	cellW, cellH = 12, 18
)

type sample struct {
	ch   rune
	f    [cellW * cellH]float32
	asp  float64
	size int
}

var (
	samplesOnce sync.Once
	samples     []sample
)

// lum это яркость точек экрана. Цветные точки гасим: нужный текст серый.
type lum struct {
	w, h int
	p    []uint8
}

func toLum(img *image.RGBA) lum {
	l := lum{img.Rect.Dx(), img.Rect.Dy(), nil}
	l.p = make([]uint8, l.w*l.h)
	for y := 0; y < l.h; y++ {
		row := img.Pix[y*img.Stride:]
		for x := 0; x < l.w; x++ {
			r, g, b := int(row[x*4]), int(row[x*4+1]), int(row[x*4+2])
			hi, lo := max(r, g, b), min(r, g, b)
			if hi-lo <= 28 {
				l.p[y*l.w+x] = uint8(hi)
			}
		}
	}
	return l
}

type blob struct {
	x, y, w, h int
	bg, top    float64
}

// findBlobs собирает светлые пятна подходящего размера: это буквы, цифры и мусор.
func (l lum) findBlobs(minH, maxH int) []blob {
	// Фон у каждого места свой, поэтому сравниваем точку со средним вокруг.
	sum := make([]uint32, (l.w+1)*(l.h+1))
	for y := 0; y < l.h; y++ {
		var row uint32
		for x := 0; x < l.w; x++ {
			row += uint32(l.p[y*l.w+x])
			sum[(y+1)*(l.w+1)+x+1] = sum[y*(l.w+1)+x+1] + row
		}
	}
	r := maxH
	mean := func(x, y int) int {
		x0, y0, x1, y1 := max(x-r, 0), max(y-r/2, 0), min(x+r, l.w), min(y+r/2, l.h)
		s := int64(sum[y1*(l.w+1)+x1]) - int64(sum[y0*(l.w+1)+x1]) - int64(sum[y1*(l.w+1)+x0]) + int64(sum[y0*(l.w+1)+x0])
		return int(s / int64(max((x1-x0)*(y1-y0), 1)))
	}
	on := make([]bool, l.w*l.h)
	for y := 0; y < l.h; y++ {
		for x := 0; x < l.w; x++ {
			v := int(l.p[y*l.w+x])
			if v >= 60 {
				on[y*l.w+x] = v > mean(x, y)+20 // тонкие линии у цифр бледные
			}
		}
	}
	var out []blob
	var stack []int
	for i := range on {
		if !on[i] {
			continue
		}
		on[i] = false
		stack = append(stack[:0], i)
		x0, y0, x1, y1, top := l.w, l.h, 0, 0, 0
		for len(stack) > 0 {
			j := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := j%l.w, j/l.w
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
			top = max(top, int(l.p[j]))
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := x+dx, y+dy
					if nx >= 0 && ny >= 0 && nx < l.w && ny < l.h && on[ny*l.w+nx] {
						on[ny*l.w+nx] = false
						stack = append(stack, ny*l.w+nx)
					}
				}
			}
		}
		b := blob{x: x0, y: y0, w: x1 - x0 + 1, h: y1 - y0 + 1, top: float64(top)}
		if b.h >= minH && b.h <= maxH && b.w <= maxH*3/2 && b.w >= 2 {
			b.bg = l.around(b)
			if b.top-b.bg > 55 {
				out = append(out, b)
			}
		}
	}
	return out
}

// pieces разрезает слипшиеся цифры там, где между ними почти пусто.
func (l lum) pieces(b blob) []blob {
	span := b.top - b.bg
	var out []blob
	start := -1
	for x := b.x; x <= b.x+b.w; x++ {
		best := 0.0
		if x < b.x+b.w {
			for y := b.y; y < b.y+b.h; y++ {
				best = math.Max(best, float64(l.p[y*l.w+x])-b.bg)
			}
		}
		if best > span*.36 {
			if start < 0 {
				start = x
			}
			continue
		}
		if start >= 0 {
			if x-start >= 2 {
				out = append(out, l.halves(l.tight(blob{x: start, y: b.y, w: x - start, h: b.h, bg: b.bg}))...)
			}
			start = -1
		}
	}
	return out
}

// halves режет то, что шире одной цифры: нули стоят почти вплотную,
// и пустоты между ними нет. Режем по самой бледной колонке.
func (l lum) halves(b blob) []blob {
	n := int(math.Round(float64(b.w) / (float64(b.h) * .86)))
	if n < 2 || float64(b.w) < float64(b.h)*1.2 {
		return []blob{b}
	}
	var out []blob
	from := b.x
	for i := 1; i <= n; i++ {
		cut := b.x + b.w
		if i < n {
			mid, low := b.x+b.w*i/n, math.Inf(1)
			for x := mid - 2; x <= mid+2; x++ {
				// Самая яркая точка колонки: внутри нуля яркие верх и низ, а в стыке пусто.
				s := math.Abs(float64(x-mid)) * 2
				for y := b.y; y < b.y+b.h && x < l.w; y++ {
					s = math.Max(s, float64(l.p[y*l.w+x])+math.Abs(float64(x-mid))*2)
				}
				if s < low {
					cut, low = x, s
				}
			}
		}
		if cut-from >= 2 {
			out = append(out, l.tight(blob{x: from, y: b.y, w: cut - from, h: b.h, bg: b.bg}))
		}
		from = cut + 1
		if i < n {
			from = cut
		}
	}
	return out
}

// tight ужимает рамку до самого знака.
func (l lum) tight(b blob) blob {
	for y := b.y; y < b.y+b.h; y++ {
		for x := b.x; x < b.x+b.w; x++ {
			b.top = math.Max(b.top, float64(l.p[y*l.w+x]))
		}
	}
	edge := b.bg + math.Max((b.top-b.bg)*.3, 20)
	y0, y1 := b.y+b.h, b.y
	for y := b.y; y < b.y+b.h; y++ {
		for x := b.x; x < b.x+b.w; x++ {
			if float64(l.p[y*l.w+x]) > edge {
				y0, y1 = min(y0, y), max(y1, y)
			}
		}
	}
	if y1 >= y0 {
		b.y, b.h = y0, y1-y0+1
	}
	return b
}

// around оценивает фон по рамке вокруг пятна.
func (l lum) around(b blob) float64 {
	var v []int
	add := func(x, y int) {
		if x >= 0 && y >= 0 && x < l.w && y < l.h {
			v = append(v, int(l.p[y*l.w+x]))
		}
	}
	for x := b.x - 1; x <= b.x+b.w; x++ {
		add(x, b.y-2)
		add(x, b.y+b.h+1)
	}
	if len(v) == 0 {
		return 0
	}
	sort.Ints(v)
	return float64(v[len(v)/2])
}

// look приводит пятно к единому размеру, чтобы сравнивать с образцами.
func (l lum) look(b blob) sample {
	s := sample{asp: float64(b.w) / float64(b.h), size: b.h}
	span := math.Max(b.top-b.bg, 1)
	at := func(x, y int) float64 {
		if x < 0 || y < 0 || x >= l.w || y >= l.h {
			return 0
		}
		return math.Min(math.Max((float64(l.p[y*l.w+x])-b.bg)/span, 0), 1)
	}
	for cy := 0; cy < cellH; cy++ {
		for cx := 0; cx < cellW; cx++ {
			// среднее по прямоугольнику, который приходится на эту клетку
			x0, x1 := float64(b.x)+float64(cx*b.w)/cellW, float64(b.x)+float64((cx+1)*b.w)/cellW
			y0, y1 := float64(b.y)+float64(cy*b.h)/cellH, float64(b.y)+float64((cy+1)*b.h)/cellH
			var v, a float64
			for y := int(y0); float64(y) < y1; y++ {
				hy := math.Min(y1, float64(y+1)) - math.Max(y0, float64(y))
				for x := int(x0); float64(x) < x1; x++ {
					hx := math.Min(x1, float64(x+1)) - math.Max(x0, float64(x))
					if hx > 0 && hy > 0 {
						v += at(x, y) * hx * hy
						a += hx * hy
					}
				}
			}
			s.f[cy*cellW+cx] = float32(v / math.Max(a, 1e-9))
		}
	}
	return s.soft()
}

// soft слегка размывает: сдвиг на полточки не должен мешать узнаванию.
func (s sample) soft() sample {
	o := s
	for y := 0; y < cellH; y++ {
		for x := 0; x < cellW; x++ {
			var v, a float32
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if nx, ny := x+dx, y+dy; nx >= 0 && ny >= 0 && nx < cellW && ny < cellH {
						w := float32((2 - dx*dx) * (2 - dy*dy))
						v += s.f[ny*cellW+nx] * w
						a += w
					}
				}
			}
			o.f[y*cellW+x] = v / a
		}
	}
	return o
}

func distance(a, b *sample) float64 {
	var d, na, nb float64
	for i := range a.f {
		x, y := float64(a.f[i]), float64(b.f[i])
		d += (x - y) * (x - y)
		na += x * x
		nb += y * y
	}
	return math.Sqrt(d/math.Max((na+nb)/2, 1e-6)) + 0.7*math.Abs(math.Log(a.asp/b.asp))
}

func loadSamples() {
	img, err := png.Decode(bytes.NewReader(glyphPNG))
	if err != nil {
		return
	}
	rgba := image.NewRGBA(img.Bounds())
	for y := 0; y < rgba.Rect.Dy(); y++ {
		for x := 0; x < rgba.Rect.Dx(); x++ {
			rgba.Set(x, y, img.At(x, y))
		}
	}
	l := toLum(rgba)
	for _, line := range strings.Split(strings.TrimSpace(glyphList), "\n") {
		f := strings.Fields(line)
		if len(f) != 5 {
			continue
		}
		n := func(i int) int {
			v := 0
			for _, c := range f[i] {
				v = v*10 + int(c-'0')
			}
			return v
		}
		b := blob{x: n(1), y: n(2), w: n(3), h: n(4)}
		for y := b.y; y < b.y+b.h; y++ {
			for x := b.x; x < b.x+b.w; x++ {
				b.top = math.Max(b.top, float64(l.p[y*l.w+x]))
			}
		}
		b.bg = l.around(b)
		s := l.look(b)
		s.ch = []rune(f[0])[0]
		samples = append(samples, s)
	}
}

// guess узнаёт знак. Второе число это расстояние до образца, третье до
// ближайшего другого знака: чем больше разница, тем увереннее ответ.
func guess(s sample, among string) (rune, float64, float64) {
	samplesOnce.Do(loadSamples)
	best, next, ch := 9.0, 9.0, rune(0)
	for i := range samples {
		if !strings.ContainsRune(among, samples[i].ch) {
			continue
		}
		d := distance(&s, &samples[i])
		switch {
		case samples[i].ch == ch:
			best = math.Min(best, d)
		case d < best:
			next, best, ch = best, d, samples[i].ch
		case d < next:
			next = d
		}
	}
	return ch, best, next
}

// Цифры в игре почти как на электронных часах: у шестёрки нет палочки справа
// сверху, у девятки слева снизу. Так их и перепроверяем, ведь на маленькой
// картинке 6, 8 и 9 похожи.
// Порядок: слева сверху, справа сверху, слева снизу, справа снизу.
// 1 палочка есть, 0 её нет, -1 не смотрим: у этой цифры место спорное.
var sticks = map[rune][4]int{
	'0': {1, 1, -1, 1}, '2': {0, 1, -1, 0}, '3': {0, 1, 0, 1}, '5': {1, -1, 0, 1},
	'6': {1, 0, 1, 1}, '8': {1, 1, 1, 1}, '9': {1, 1, 0, 1},
}
var stickEdge = [4]float64{.47, .43, .62, .40}

func (l lum) stick(b blob, left bool, from, to float64) float64 {
	x0, x1 := b.x, b.x+max(int(math.Round(float64(b.w)*.34)), 2)
	if !left {
		x0, x1 = b.x+b.w-(x1-x0), b.x+b.w
	}
	best := 0.0
	for x := x0; x < x1; x++ {
		s, n := 0.0, 0.0
		for y := b.y; y < b.y+b.h; y++ {
			if k := (float64(y-b.y) + .5) / float64(b.h); k >= from && k <= to {
				s += float64(l.p[y*l.w+x]) - b.bg
				n++
			}
		}
		if n > 0 {
			best = math.Max(best, s/n)
		}
	}
	return best / math.Max(b.top-b.bg, 1)
}

// agree проверяет, что палочки у цифры на своих местах.
func (l lum) agree(b blob, ch rune) bool {
	want, ok := sticks[ch]
	if !ok {
		return true
	}
	got := [4]float64{l.stick(b, true, .31, .41), l.stick(b, false, .31, .41), l.stick(b, true, .60, .70), l.stick(b, false, .60, .70)}
	for i, w := range want {
		if w == 1 && got[i] < stickEdge[i] || w == 0 && got[i] > stickEdge[i] {
			return false
		}
	}
	return true
}

const (
	sureLetter = 0.62
	sureDigit  = 0.55
)

type sight int

const (
	sawNothing sight = iota // строки с деньгами на экране нет
	sawBlurry               // строка есть, но в цифрах не уверен
	sawMoney
)

// readMoney ищет на картинке строку с деньгами. Возвращает сумму и место строки.
func readMoney(img *image.RGBA) (int64, image.Rectangle, sight) {
	l := toLum(img)
	var blobs []blob
	for _, b := range l.findBlobs(6, 60) {
		blobs = append(blobs, l.pieces(b)...)
	}
	sort.Slice(blobs, func(i, j int) bool { return blobs[i].x < blobs[j].x })
	is := func(b blob, ch string) bool {
		_, d, _ := guess(l.look(b), ch)
		return d < sureLetter
	}
	near := func(a, b int, tol float64) bool { return math.Abs(float64(a-b)) <= tol }
	// right находит соседа справа на той же строке.
	right := func(b blob, gap float64, base int, tol float64) (blob, bool) {
		for _, c := range blobs {
			if d := float64(c.x - b.x - b.w); d >= -1 && d <= gap && near(c.y+c.h, base, tol) && c.h > 4 {
				return c, true
			}
		}
		return blob{}, false
	}
	left := func(b blob, gap float64, base int, tol float64) (blob, bool) {
		var out blob
		ok := false
		for _, c := range blobs {
			if d := float64(b.x - c.x - c.w); d >= -1 && d <= gap && near(c.y+c.h, base, tol) && (!ok || c.x > out.x) {
				out, ok = c, true
			}
		}
		return out, ok
	}
	for _, b := range blobs {
		// «б» в «руб.» высотой с цифру, перед ней «у» и «р», которые свисают вниз.
		H := float64(b.h)
		if b.h < 8 || float64(b.w) < H*.4 || float64(b.w) > H*.95 || !is(b, "б") {
			continue
		}
		base := b.y + b.h
		low := base + int(math.Round(H*.27))
		tol := math.Max(H*.12, 1.5)
		u, ok := left(b, H*.45, low, tol*1.3)
		if !ok || !is(u, "у") {
			continue
		}
		p, ok := left(u, H*.45, low, tol*1.3)
		if !ok || !is(p, "р") {
			continue
		}
		// Цифры влево от «руб.»
		var digits []blob
		var gaps []float64
		cur := p
		gap := H * 1.1
		for len(digits) < 14 {
			d, ok := left(cur, gap, base, tol)
			if !ok || !near(d.h, b.h, H*.18+1) || float64(d.w) > H*3.6 {
				break
			}
			ps := l.pieces(d)
			for i := len(ps) - 1; i >= 0; i-- {
				digits = append(digits, ps[i])
				gaps = append(gaps, float64(cur.x-ps[i].x-ps[i].w))
				cur = ps[i]
			}
			if len(ps) == 0 {
				break
			}
			gap = H * .85
		}
		if len(digits) == 0 || len(digits) > 14 {
			continue
		}
		var sum, pow int64 = 0, 1
		good := true
		for _, d := range digits {
			ch, d1, d2 := guess(l.look(d), "0123456789")
			if d1 > sureDigit || d2-d1 < 0.04 || !l.agree(d, ch) {
				good = false
			}
			sum += int64(ch-'0') * pow
			pow *= 10
		}
		// Пробелы стоят через каждые три цифры. Если нет, какую-то цифру потеряли.
		if good && len(digits) > 3 {
			var in, between []float64
			for i := 1; i < len(digits); i++ {
				if i%3 == 0 {
					between = append(between, gaps[i])
				} else {
					in = append(in, gaps[i])
				}
			}
			sort.Float64s(in)
			sort.Float64s(between)
			if len(in) > 0 && in[len(in)-1] >= between[0] {
				good = false
			}
		}
		// Слева должно стоять слово «Рубль», иначе это чья-то цена, а не твой счёт.
		first := digits[len(digits)-1]
		word := false
		for _, r := range blobs {
			if d := float64(first.x - r.x); d < H*2.6 || d > H*6 || !near(r.y+r.h, base, tol) || !near(r.h, b.h, H*.18+1) || !is(r, "Р") {
				continue
			}
			u2, ok1 := right(r, H*.45, low, tol*1.3)
			if !ok1 || !is(u2, "у") {
				continue
			}
			if b2, ok2 := right(u2, H*.45, base, tol); ok2 && is(b2, "б") {
				word = true
				first = r
				break
			}
		}
		if word {
			at := image.Rect(first.x, b.y, b.x+b.w, low)
			if !good {
				return 0, at, sawBlurry
			}
			return sum, at, sawMoney
		}
	}
	return 0, image.Rectangle{}, sawNothing
}
