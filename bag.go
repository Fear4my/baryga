package main

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"slices"
	"sort"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// Узнаёт вещи в инвентаре на куске экрана, который обвёл человек.
//
// Инвентарь поделён на клетки тонкими чёрными линиями. По линиям находим
// клетки, а в клетке три подсказки: значок вещи, цветная черта снизу (это
// редкость) и число в углу. Значок сравниваем со всеми значками из базы игры.
// Не похож ни на один, значит, так и говорим: «не узнал».

// Клетка при высоте экрана 1080, вместе с линией справа и снизу.
const bagW, bagH = 74.0, 76.0

// bagThing это одна вещь на картинке.
type bagThing struct {
	At     image.Rectangle
	IDs    []string // пусто, если не узнали; несколько, если значок у них один
	Rank   int      // цвет черты, номер в rankOrder
	Amount int      // 0, если число не разобрали
	Pic    string   // картинка, если вещь не узнали
}

// ---------- сетка ----------

// bagGrid это сетка инвентаря: где первая линия, шаг и во сколько раз клетка
// крупнее, чем при высоте экрана 1080.
type bagGrid struct{ x, y, k float64 }

// darkLines говорит, насколько каждый столбец и каждая строка картинки похожи на
// чёрную линию: темнее того, что в d точках по обе стороны.
func darkLines(l lum, d int) (cols, rows []float64) {
	cols, rows = make([]float64, l.w), make([]float64, l.h)
	dark := func(c, a, b uint8) float64 {
		if c > 22 {
			return 0
		}
		return math.Min(math.Max(float64(min(a, b))-float64(c), 0), 16) / 16
	}
	for y := 0; y < l.h; y++ {
		for x := 0; x < l.w; x++ {
			c := l.p[y*l.w+x]
			if x >= d && x < l.w-d {
				cols[x] += dark(c, l.p[y*l.w+x-d], l.p[y*l.w+x+d]) / float64(l.h)
			}
			if y >= d && y < l.h-d {
				rows[y] += dark(c, l.p[(y-d)*l.w+x], l.p[(y+d)*l.w+x]) / float64(l.w)
			}
		}
	}
	return
}

// comb ищет, с какой точки линии идут ровно через step, и складывает, сколько их видно.
func comb(v []float64, step float64) (at, sum float64, n int) {
	best := -1.0
	for o := 0.0; o < step; o += .5 {
		s, c := 0.0, 0
		for p := o; p < float64(len(v)); p += step {
			i := int(p + .5)
			if i < 2 || i >= len(v)-2 {
				continue // с краю соседей не видно
			}
			s += math.Max(v[i], .8*math.Max(v[i-1], v[i+1]))
			c++
		}
		if c > 0 && s/float64(c) > best {
			best, at, sum, n = s/float64(c), o, s, c
		}
	}
	return
}

// findGrid ищет сетку. hint это ожидаемый размер, 0 значит, что он неизвестен.
func findGrid(l lum, hint float64) (bagGrid, bool) {
	from, to := .6, 3.2
	if hint > 0 {
		from, to = hint*.75, hint*1.35
	}
	cols, rows := darkLines(l, 2)
	wide, tall := darkLines(l, 5) // на большом экране линии толще
	type found struct {
		g     bagGrid
		score float64
	}
	var all []found
	top := 0.0
	dk := .4 / float64(max(l.w, l.h)) // чтобы на другом конце картинки промах был меньше полточки
	for k := from; k <= to; k += dk {
		c, r := cols, rows
		if k > 1.6 {
			c, r = wide, tall
		}
		x, sx, nx := comb(c, bagW*k)
		y, sy, ny := comb(r, bagH*k)
		if nx < 1 || ny < 1 || nx+ny < 3 {
			continue
		}
		s := (sx + sy) / float64(nx+ny)
		all = append(all, found{bagGrid{x, y, k}, s})
		top = math.Max(top, s)
	}
	if top < .3 {
		return bagGrid{}, false
	}
	// Через одну линии тоже ложатся ровно, поэтому из хороших берём самую частую сетку.
	best := found{}
	for _, f := range all {
		if f.score < top*.68 {
			continue
		}
		if best.g.k != 0 && f.g.k > best.g.k*1.1 {
			break
		}
		if f.score > best.score {
			best = f
		}
	}
	return best.g, true
}

// bagCells находит на сетке вещи. Большая вещь занимает несколько клеток, и линий
// между ними нет.
func bagCells(l lum, g bagGrid) []image.Rectangle {
	lines := func(at, step float64, size int) (out []int) {
		for at > 0 {
			at -= step
		}
		for ; at < float64(size)+step; at += step {
			out = append(out, int(math.Round(at)))
		}
		return
	}
	xs, ys := lines(g.x, bagW*g.k, l.w), lines(g.y, bagH*g.k, l.h)
	nx, ny := len(xs)-1, len(ys)-1
	if nx < 1 || ny < 1 {
		return nil
	}
	d := 2
	if g.k > 1.6 {
		d = 5
	}
	at := func(x, y int) int { return int(l.p[min(max(y, 0), l.h-1)*l.w+min(max(x, 0), l.w-1)]) }
	// split говорит, что между двумя клетками есть линия.
	split := func(fixed, a, b int, vertical bool) bool {
		n, dark := 0, 0
		for i := a + (b-a)/8; i < b-(b-a)/8; i++ {
			hit := false
			for o := -2; o <= 2 && !hit; o++ {
				p := fixed + o
				if vertical {
					if i < 0 || i >= l.h || p < 0 || p >= l.w {
						continue
					}
					hit = at(p, i) < 34 && at(p, i)+5 < min(at(p-d, i), at(p+d, i))
				} else {
					if i < 0 || i >= l.w || p < 0 || p >= l.h {
						continue
					}
					hit = at(i, p) < 34 && at(i, p)+5 < min(at(i, p-d), at(i, p+d))
				}
			}
			n++
			if hit {
				dark++
			}
		}
		return n == 0 || dark*100 > n*40
	}
	root := make([]int, nx*ny)
	for i := range root {
		root[i] = i
	}
	var top func(i int) int
	top = func(i int) int {
		if root[i] != i {
			root[i] = top(root[i])
		}
		return root[i]
	}
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			if i+1 < nx && xs[i+1] > 1 && xs[i+1] < l.w-2 && !split(xs[i+1], ys[j], ys[j+1], true) {
				root[top(j*nx+i+1)] = top(j*nx + i)
			}
			if j+1 < ny && ys[j+1] > 1 && ys[j+1] < l.h-2 && !split(ys[j+1], xs[i], xs[i+1], false) {
				root[top((j+1)*nx+i)] = top(j*nx + i)
			}
		}
	}
	parts, count := map[int]image.Rectangle{}, map[int]int{}
	var order []int
	for i := range root {
		t := top(i)
		x, y := i%nx, i/nx
		r := image.Rect(x, y, x+1, y+1)
		if count[t] == 0 {
			order = append(order, t)
		}
		parts[t], count[t] = parts[t].Union(r), count[t]+1
	}
	var out []image.Rectangle
	slack := int(math.Ceil(6 * g.k)) // человек мог чуть-чуть срезать край
	for _, t := range order {
		r := parts[t]
		if count[t] != r.Dx()*r.Dy() || r.Dx() > 6 || r.Dy() > 6 {
			continue
		}
		c := image.Rect(xs[r.Min.X]+1, ys[r.Min.Y]+1, xs[r.Max.X], ys[r.Max.Y])
		if c.Min.X < -slack || c.Min.Y < -slack || c.Max.X > l.w+slack || c.Max.Y > l.h+slack {
			continue // обвели только кусочек
		}
		out = append(out, c)
	}
	return out
}

// bagRank смотрит на цветную черту внизу клетки. Нет черты, нет и вещи.
func bagRank(img *image.RGBA, r image.Rectangle, k float64) (int, bool) {
	best, bright := colorF{}, 0.0
	for y := r.Max.Y - 1 - int(3*k); y <= r.Max.Y; y++ {
		if y < 0 || y >= img.Rect.Dy() {
			continue
		}
		var c colorF
		n, low := 0.0, 255.0
		for x := r.Min.X + r.Dx()*55/100; x < r.Min.X+r.Dx()*88/100; x++ {
			if x < 0 || x >= img.Rect.Dx() {
				continue
			}
			p := pixel(img, x, y)
			low = math.Min(low, max(p[0], p[1], p[2]))
			for i := range c {
				c[i] += p[i]
			}
			n++
		}
		if n == 0 {
			continue
		}
		for i := range c {
			c[i] /= n
		}
		// Черта ровная по всей длине, а картинка вещи пёстрая.
		if v := max(c[0], c[1], c[2]); v > bright && low > v*.7 {
			best, bright = c, v
		}
	}
	return rankByColor(best), bright > 72
}

// ---------- число в углу ----------

// Место числа при высоте экрана 1080: до левого края последней цифры от правого
// края клетки, до верха цифр от верха клетки и высота цифр.
const bagNumX, bagNumY, bagNumH = 17.75, 5.75, 9.3

// bagAmount читает «138x» в правом верхнем углу.
func bagAmount(img *image.RGBA, r image.Rectangle, k float64) int {
	digitsOnce.Do(loadDigits)
	if digitSums[0] == nil {
		return 0
	}
	cut := image.Rect(r.Max.X-int(62*k), r.Min.Y+int(k), r.Max.X, r.Min.Y+int(math.Ceil(19*k))).Intersect(r).Intersect(img.Rect)
	if cut.Empty() {
		return 0
	}
	// Цифры белые, поэтому берём самый слабый из трёх цветов: у цветного значка
	// под ними он маленький.
	s := strip{x: cut.Min.X, y: cut.Min.Y, w: cut.Dx(), h: cut.Dy()}
	s.p = make([]float64, s.w*s.h)
	white := func(x, y int) float64 { c := pixel(img, x, y); return min(c[0], c[1], c[2]) }
	for y := 0; y < s.h; y++ {
		for x := 0; x < s.w; x++ {
			s.p[y*s.w+x] = math.Min(math.Max((white(s.x+x, s.y+y)-50)/160, 0), 1.1)
		}
	}
	// У каждой буквы игры есть чёрная тень справа снизу. По ней и видно, где
	// число, а где просто светлый значок.
	off := max(int(math.Round(k)), 1)
	text := func(p place, i int) bool {
		n, a := 0, p.digit(i)
		for y := int(p.y); y < int(p.y+p.h+1); y++ {
			for x := int(a); x < int(a+p.h*digitDX); x++ {
				if !image.Pt(x, y).In(cut) || !image.Pt(x+off, y+off).In(cut) {
					continue
				}
				c := pixel(img, x+off, y+off)
				if white(x, y) > 130 && max(c[0], c[1], c[2]) < 22 {
					n++
				}
			}
		}
		return float64(n) >= 4*k
	}
	buf := make([]float64, (int(bagNumH*k*1.5)+6)*(s.h+1))
	read := func(p place) (sum int, miss float64, ok bool) {
		pow := 1
		for i := 0; i < 6; i++ {
			if p.digit(i) < float64(cut.Min.X)-1 {
				return sum, miss, i > 0
			}
			d, d1, d2 := s.settle(p.digit(i), p.y, p.h, buf)
			if !sureOf(d1, d2) {
				// Число кончилось, только если тут точно не цифра. А похоже на цифру,
				// но не разобрать, значит, не разобрали всё число.
				return sum, miss, i > 0 && d1 > .45 && !text(p, i)
			}
			miss += d1
			sum += d * pow
			pow *= 10
		}
		return 0, miss, false
	}
	best, low := 0, math.Inf(1)
	for _, dh := range []float64{1, .97, 1.03} {
		for dx := -1.0; dx <= 1; dx += .5 {
			for dy := -1.0; dy <= 1; dy += .5 {
				p := place{float64(r.Max.X) - (bagNumX+dx)*k, float64(r.Min.Y) + (bagNumY+dy)*k, bagNumH * k * dh}
				if n, e, ok := read(p); ok && n > 0 && e < low {
					best, low = n, e
				}
			}
		}
	}
	return best
}

// ---------- значок ----------

// tile это картинка значка в трёх цветах, где оставлены только мелкие детали:
// из каждой точки вычтен средний цвет вокруг неё.
type tile struct {
	w, h int
	raw  []float32
	fine []float32
}

func newTile(img *image.RGBA, around int) tile {
	b := img.Rect
	t := tile{w: b.Dx(), h: b.Dy()}
	t.raw = make([]float32, t.w*t.h*3)
	for y := 0; y < t.h; y++ {
		for x := 0; x < t.w; x++ {
			o := img.PixOffset(b.Min.X+x, b.Min.Y+y)
			for c := 0; c < 3; c++ {
				t.raw[(y*t.w+x)*3+c] = float32(img.Pix[o+c])
			}
		}
	}
	// Среднее по квадрату считаем через суммы прямоугольников.
	sum := make([]float64, (t.w+1)*(t.h+1)*3)
	for y := 0; y < t.h; y++ {
		var row [3]float64
		for x := 0; x < t.w; x++ {
			for c := 0; c < 3; c++ {
				row[c] += float64(t.raw[(y*t.w+x)*3+c])
				sum[((y+1)*(t.w+1)+x+1)*3+c] = sum[(y*(t.w+1)+x+1)*3+c] + row[c]
			}
		}
	}
	t.fine = make([]float32, len(t.raw))
	for y := 0; y < t.h; y++ {
		y0, y1 := max(y-around, 0), min(y+around+1, t.h)
		for x := 0; x < t.w; x++ {
			x0, x1 := max(x-around, 0), min(x+around+1, t.w)
			n := float64((y1 - y0) * (x1 - x0))
			for c := 0; c < 3; c++ {
				s := sum[(y1*(t.w+1)+x1)*3+c] - sum[(y0*(t.w+1)+x1)*3+c] - sum[(y1*(t.w+1)+x0)*3+c] + sum[(y0*(t.w+1)+x0)*3+c]
				t.fine[(y*t.w+x)*3+c] = t.raw[(y*t.w+x)*3+c] - float32(s/n)
			}
		}
	}
	return t
}

// like говорит, насколько детали двух картинок совпали: 1 точь-в-точь, 0 ничего
// общего. t сдвинут на dx, dy; use это точки, которые не закрыты надписями.
func (t tile) like(o tile, dx, dy int, use []bool) float64 {
	var ab, aa, bb float64
	for y := max(0, dy); y < min(t.h, t.h+dy); y++ {
		for x := max(0, dx); x < min(t.w, t.w+dx); x++ {
			if !use[y*t.w+x] {
				continue
			}
			i, j := ((y-dy)*t.w+x-dx)*3, (y*t.w+x)*3
			for c := 0; c < 3; c++ {
				a, b := float64(t.fine[i+c]), float64(o.fine[j+c])
				ab, aa, bb = ab+a*b, aa+a*a, bb+b*b
			}
		}
	}
	return ab / math.Sqrt(aa*bb+1)
}

// tint говорит, насколько в среднем разошлись цвета там, где вещь непрозрачна.
func (t tile) tint(o tile, solid []bool, dx, dy int, use []bool) float64 {
	e, n := 0.0, 0.0
	for y := max(0, dy); y < min(t.h, t.h+dy); y++ {
		for x := max(0, dx); x < min(t.w, t.w+dx); x++ {
			if !use[y*t.w+x] || !solid[(y-dy)*t.w+x-dx] {
				continue
			}
			i, j := ((y-dy)*t.w+x-dx)*3, (y*t.w+x)*3
			for c := 0; c < 3; c++ {
				d := float64(t.raw[i+c] - o.raw[j+c])
				e += d * d
			}
			n += 3
		}
	}
	return math.Sqrt(e / math.Max(n, 1))
}

var bagBack = color.RGBA{34, 34, 34, 255} // фон клетки с вещью

// bagTile рисует значок так, как он выглядел бы в клетке w на h.
func bagTile(src image.Image, w, h int, pad float64, around int) (tile, []bool) {
	b := src.Bounds()
	k := math.Min((float64(w)-pad)/float64(b.Dx()), (float64(h)-pad)/float64(b.Dy()))
	iw, ih := float64(b.Dx())*k, float64(b.Dy())*k
	x, y := (float64(w)-iw)/2, (float64(h)-ih)/2
	at := image.Rect(int(math.Round(x)), int(math.Round(y)), int(math.Round(x+iw)), int(math.Round(y+ih)))
	ic := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(ic, at, src, b, draw.Src, nil)
	solid := make([]bool, w*h)
	for i := range solid {
		solid[i] = ic.Pix[i*4+3] > 150
	}
	out := image.NewRGBA(ic.Rect)
	draw.Draw(out, out.Rect, image.NewUniform(bagBack), image.Point{}, draw.Src)
	draw.Draw(out, out.Rect, ic, image.Point{}, draw.Over)
	return newTile(out, around), solid
}

// bagOpen говорит, какие точки клетки не закрыты надписями: щитком, числом,
// весом, а у больших вещей ещё и названием. Размер уже приведён к 1080.
func bagOpen(w, h, cellsH int, amount int) []bool {
	out := make([]bool, w*h)
	k := float64(h) / (bagH*float64(cellsH) - 1)
	digits := len(itoa(int64(max(amount, 1))))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/k, float64(y)/k
			W, H := float64(w)/k, float64(h)/k
			hide := fx < 4 || fy < 4 || fx > W-5 || fy > H-6 || (fy > H-20 && fx < 52)
			if cellsH > 1 {
				hide = hide || fy < 42 || (fy < 66 && fx < 26)
			} else {
				hide = hide || (fy < 26 && fx < 27) || (fy < 19 && fx > W-20-8.6*float64(digits))
			}
			out[y*w+x] = !hide
		}
	}
	return out
}

const (
	bagLike = .5  // насколько детали значка должны совпасть
	bagTint = 45  // и насколько цвета могут разойтись
	bagTwin = .02 // ближе этого значки не различить
)

// bagShape это всё, что надо знать о клетке, чтобы сравнивать её со значками.
type bagShape struct {
	cells       image.Point
	small, full tile // вдвое меньше, для быстрой прикидки, и в полный размер
	useS, useF  []bool
	rank        int
	amount      int
}

type bagGuess struct {
	id    string
	score float64
}

// name узнаёт вещи по значкам. На каждую картинку из базы приходится смотреть
// заново: держать их все открытыми значило бы занять сотню мегабайт памяти.
func nameThings(shapes []bagShape) [][]string {
	rough := make([][]bagGuess, len(shapes))
	each(len(items), func(n int) {
		it := &items[n]
		src := openIcon(it.ID)
		if src == nil {
			return
		}
		b := src.Bounds()
		tiles := map[image.Point]tile{}
		for i, s := range shapes {
			want := float64(s.cells.X) * bagW / (float64(s.cells.Y) * bagH)
			if math.Abs(math.Log(float64(b.Dx())/float64(b.Dy())/want)) > .18 || (s.amount > 1 && uneven(it.ID)) {
				continue // другой формы, или такие вещи пачками не бывают
			}
			t, ok := tiles[s.cells]
			if !ok {
				t, _ = bagTile(src, s.small.w, s.small.h, 2, 2)
				tiles[s.cells] = t
			}
			e := 0.0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					e = math.Max(e, t.like(s.small, dx, dy, s.useS))
				}
			}
			roughMu.Lock()
			rough[i] = append(rough[i], bagGuess{it.ID, e - s.wrongRank(it)})
			roughMu.Unlock()
		}
	})
	out := make([][]string, len(shapes))
	each(len(shapes), func(i int) {
		s, list := shapes[i], rough[i]
		sort.Slice(list, func(a, b int) bool { return list[a].score > list[b].score })
		var close []bagGuess
		for _, g := range list[:min(len(list), 14)] {
			src := openIcon(g.id)
			best, bx, by := 0.0, 0, 0
			var bt tile
			var solid []bool
			for _, pad := range []float64{0, 2, 4, 6} {
				t, sol := bagTile(src, s.full.w, s.full.h, pad, 3)
				for dy := -2; dy <= 2; dy++ {
					for dx := -2; dx <= 2; dx++ {
						if e := t.like(s.full, dx, dy, s.useF); e > best {
							best, bx, by, bt, solid = e, dx, dy, t, sol
						}
					}
				}
			}
			if best < bagLike {
				continue
			}
			tint := bt.tint(s.full, solid, bx, by, s.useF)
			if debugBag != nil {
				debugBag(i, g.id, best, tint)
			}
			if tint <= bagTint {
				close = append(close, bagGuess{g.id, best - tint/200 - s.wrongRank(itemByID[g.id])})
			}
		}
		sort.SliceStable(close, func(a, b int) bool { return close[a].score > close[b].score })
		for _, g := range close {
			if g.score > close[0].score-bagTwin && len(out[i]) < 4 {
				out[i] = append(out[i], g.id)
			}
		}
	})
	return out
}

var (
	roughMu  sync.Mutex
	debugBag func(i int, id string, like, tint float64)
)

// wrongRank это штраф за чужой цвет черты. У артефактов цвет зависит от качества,
// поэтому их он не касается.
func (s bagShape) wrongRank(it *Item) float64 {
	if it.Cat == "art" || slices.Index(rankOrder, it.Rank) == s.rank {
		return 0
	}
	return .2
}

func openIcon(id string) image.Image {
	f, err := uiFS.Open("ui/icons/" + id + ".webp")
	if err != nil {
		return nil
	}
	defer f.Close()
	img, err := webp.Decode(f)
	if err != nil {
		return nil
	}
	return img
}

// each делает n дел сразу на нескольких ядрах. Одно ядро оставляем игре.
func each(n int, do func(i int)) {
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < max(runtime.NumCPU()-1, 1); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				do(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	wg.Wait()
}

// readBag узнаёт все вещи на картинке. only это часть, которую обвёл человек:
// вокруг неё мы берём запас, чтобы лучше видеть линии. hint как у findGrid.
// Второй ответ говорит, нашлась ли вообще сетка инвентаря.
func readBag(img *image.RGBA, only image.Rectangle, hint float64) ([]bagThing, bool) {
	l := toLum(img)
	g, ok := findGrid(l, hint)
	if !ok {
		return nil, false
	}
	var out []bagThing
	var shapes []bagShape
	for _, r := range bagCells(l, g) {
		if mid := r.Min.Add(r.Size().Div(2)); !mid.In(only) {
			continue
		}
		rank, ok := bagRank(img, r, g.k)
		if !ok {
			continue // пустая клетка
		}
		t := bagThing{At: r, Rank: rank, Amount: bagAmount(img, r, g.k)}
		cells := image.Pt(int(math.Round(float64(r.Dx())/g.k/bagW)), int(math.Round(float64(r.Dy())/g.k/bagH)))
		s := bagShape{cells: cells, rank: rank, amount: t.Amount}
		w, h := cells.X*int(bagW)-1, cells.Y*int(bagH)-1
		s.full, s.small = newTile(resize(img, r, w, h), 3), newTile(resize(img, r, w/2, h/2), 2)
		s.useF, s.useS = bagOpen(w, h, cells.Y, t.Amount), bagOpen(w/2, h/2, cells.Y, t.Amount)
		out, shapes = append(out, t), append(shapes, s)
	}
	for i, ids := range nameThings(shapes) {
		if out[i].IDs = ids; len(ids) == 0 {
			out[i].Pic = cutPicture(img, out[i].At)
		}
	}
	return out, true
}

func resize(img *image.RGBA, r image.Rectangle, w, h int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(out, out.Rect, img, r, draw.Src, nil)
	return out
}
