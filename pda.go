package main

import (
	"bytes"
	_ "embed"
	"hash/fnv"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Читает «Мои лоты» с планшета в игре.
//
// Планшет написан шрифтом Tahoma. Программа сама пишет этим шрифтом название
// каждого предмета на то же место и смотрит, какое совпало с экраном. С ценой
// и временем так же.

//go:embed vision/tahoma.ttf
var wineTahoma []byte // свободная Tahoma из Wine, буквы почти те же

//go:embed vision/pda_digits.png
var pdaDigitPNG []byte // а цифры в игре другие, вот они

// Размеры планшета при высоте экрана 1080. Место считаем от левого края
// зелёной полосы лота и от её верха.
const (
	pdaRow      = 37.0  // от одного лота до другого
	pdaWide     = 458.0 // ширина зелёной полосы
	pdaIcon     = 36.0  // картинка слева от неё
	pdaEm       = 13.2  // размер букв
	pdaNameX    = 3.0   // название и время
	pdaNameY    = 13.2  // низ букв названия
	pdaTimeY    = 31.2  // низ букв времени
	pdaPriceX   = 384.1 // середина цены выкупа
	pdaPriceY   = 21.2  // низ букв цены
	pdaBillEm   = 18.47 // размер букв счёта
	pdaBillX    = 454.9 // правый край счёта
	pdaBillY    = 428.4 // низ букв счёта, от верха первого лота
	pdaAmountEm = 16.0  // количество на картинке
	pdaAmountX  = -2.5  // его правый край
	pdaAmountY  = 30.0
)

// ---------- буквы ----------

// Название шире этого игра обрезает. В долях размера букв.
const pdaNameMax, pdaNameSlack = 15.4, .45

const glyphEm = 96 // в таком размере храним каждую букву

type glyph struct {
	adv    float64 // шаг до следующей буквы в долях размера
	w, h   int     // рисунок с полями
	ox, oy float64 // где у рисунка начало строки
	sums   []float64
}

type textFont struct {
	mu   sync.Mutex
	f    *sfnt.Font
	have map[rune]*glyph
}

var (
	tahomaOnce sync.Once
	tahomas    []*textFont
)

// loadTahoma открывает свою Tahoma и ту, что стоит в Windows, если она есть.
func loadTahoma() []*textFont {
	tahomaOnce.Do(func() {
		files := [][]byte{wineTahoma}
		if b, err := os.ReadFile(filepath.Join(os.Getenv("WINDIR"), "Fonts", "tahoma.ttf")); err == nil {
			files = append(files, b)
		}
		for i, b := range files {
			f, err := sfnt.Parse(b)
			if err != nil {
				logf("шрифт планшета не открылся: %v", err)
				continue
			}
			t := &textFont{f: f, have: map[rune]*glyph{}}
			if i == 0 {
				t.gameDigits()
			}
			tahomas = append(tahomas, t)
		}
	})
	return tahomas
}

// gameDigits заменяет цифры теми, что нарисованы в игре.
func (t *textFont) gameDigits() {
	img, err := png.Decode(bytes.NewReader(pdaDigitPNG))
	if err != nil {
		return
	}
	adv, w := t.glyph('0').adv, img.Bounds().Dx()/10
	for d := 0; d < 10; d++ {
		g := &glyph{adv: adv, w: w, h: img.Bounds().Dy(), ox: 2, oy: 8 + glyphEm*.78}
		g.fill(func(x, y int) float64 {
			v, _, _, _ := img.At(d*w+x, y).RGBA()
			return float64(v) / 65535
		})
		t.have['0'+rune(d)] = g
	}
}

// fill готовит рисунок к быстрому подсчёту: складывает краску по прямоугольникам.
func (g *glyph) fill(at func(x, y int) float64) {
	g.sums = make([]float64, (g.w+1)*(g.h+1))
	for y := 0; y < g.h; y++ {
		row := 0.0
		for x := 0; x < g.w; x++ {
			row += at(x, y)
			g.sums[(y+1)*(g.w+1)+x+1] = g.sums[y*(g.w+1)+x+1] + row
		}
	}
}

func (t *textFont) glyph(r rune) *glyph {
	t.mu.Lock()
	defer t.mu.Unlock()
	if g := t.have[r]; g != nil {
		return g
	}
	g := &glyph{}
	t.have[r] = g
	var buf sfnt.Buffer
	i, err := t.f.GlyphIndex(&buf, r)
	if err != nil {
		return g
	}
	em := fixed.I(glyphEm)
	if a, err := t.f.GlyphAdvance(&buf, i, em, font.HintingNone); err == nil {
		g.adv = float64(a) / 64 / glyphEm
	}
	seg, err := t.f.LoadGlyph(&buf, i, em, nil)
	if err != nil || len(seg) == 0 {
		return g
	}
	b := seg.Bounds()
	x0, y0 := b.Min.X.Floor()-1, b.Min.Y.Floor()-1
	g.w, g.h = b.Max.X.Ceil()+1-x0, b.Max.Y.Ceil()+1-y0
	g.ox, g.oy = float64(-x0), float64(-y0)
	z := vector.NewRasterizer(g.w, g.h)
	at := func(p fixed.Point26_6) (float32, float32) {
		return float32(p.X)/64 - float32(x0), float32(p.Y)/64 - float32(y0)
	}
	for _, s := range seg {
		ax, ay := at(s.Args[0])
		bx, by := at(s.Args[1])
		cx, cy := at(s.Args[2])
		switch s.Op {
		case sfnt.SegmentOpMoveTo:
			z.ClosePath()
			z.MoveTo(ax, ay)
		case sfnt.SegmentOpLineTo:
			z.LineTo(ax, ay)
		case sfnt.SegmentOpQuadTo:
			z.QuadTo(ax, ay, bx, by)
		case sfnt.SegmentOpCubeTo:
			z.CubeTo(ax, ay, bx, by, cx, cy)
		}
	}
	z.ClosePath()
	mask := image.NewAlpha(image.Rect(0, 0, g.w, g.h))
	z.Draw(mask, mask.Rect, image.Opaque, image.Point{})
	g.fill(func(x, y int) float64 { return float64(mask.Pix[y*mask.Stride+x]) / 255 })
	return g
}

func (g *glyph) ink(x, y float64) float64 {
	x, y = math.Min(math.Max(x, 0), float64(g.w)), math.Min(math.Max(y, 0), float64(g.h))
	ix, iy := min(int(x), g.w-1), min(int(y), g.h-1)
	fx, fy := x-float64(ix), y-float64(iy)
	i := iy*(g.w+1) + ix
	return (g.sums[i]*(1-fx)+g.sums[i+1]*fx)*(1-fy) + (g.sums[i+g.w+1]*(1-fx)+g.sums[i+g.w+2]*fx)*fy
}

func (t *textFont) width(s string) (w float64) {
	for _, r := range s {
		w += t.glyph(r).adv
	}
	return
}

// write пишет строку на полотно: x это её начало, base низ букв, em размер.
func (t *textFont) write(p patch, s string, x, base, em float64) {
	k := glyphEm / em
	for _, r := range s {
		g := t.glyph(r)
		if g.sums != nil {
			x0, x1 := max(int(math.Floor(x-g.ox/k)), 0), min(int(math.Ceil(x+(float64(g.w)-g.ox)/k)), p.w)
			y0, y1 := max(int(math.Floor(base-g.oy/k)), 0), min(int(math.Ceil(base+(float64(g.h)-g.oy)/k)), p.h)
			for y := y0; y < y1; y++ {
				t := (float64(y)-base)*k + g.oy
				for i := x0; i < x1; i++ {
					l := (float64(i)-x)*k + g.ox
					p.p[y*p.w+i] += (g.ink(l+k, t+k) - g.ink(l, t+k) - g.ink(l+k, t) + g.ink(l, t)) / (k * k)
				}
			}
		}
		x += g.adv * em
	}
}

// ---------- кусок экрана ----------

// patch это кусок экрана, где 0 это фон, а 1 цвет текста.
type patch struct {
	w, h int
	p    []float64
}

func newPatch(w, h int) patch { return patch{w, h, make([]float64, w*h)} }

type colorF [3]float64

func pixel(img *image.RGBA, x, y int) colorF {
	i := img.PixOffset(x, y)
	return colorF{float64(img.Pix[i]), float64(img.Pix[i+1]), float64(img.Pix[i+2])}
}

// take вырезает кусок и сам находит, какого цвета на нём текст.
func take(img *image.RGBA, x0, y0, x1, y1 int, bg colorF) (patch, colorF) {
	r := image.Rect(x0, y0, x1, y1).Intersect(img.Rect)
	p := newPatch(max(r.Dx(), 0), max(r.Dy(), 0))
	type far struct {
		d float64
		c colorF
	}
	var top []far
	for y := 0; y < p.h; y++ {
		for x := 0; x < p.w; x++ {
			c := pixel(img, r.Min.X+x, r.Min.Y+y)
			d := math.Hypot(math.Hypot(c[0]-bg[0], c[1]-bg[1]), c[2]-bg[2])
			if len(top) < 6 || d > top[len(top)-1].d {
				top = append(top, far{d, c})
				sort.Slice(top, func(i, j int) bool { return top[i].d > top[j].d })
				top = top[:min(len(top), 6)]
			}
		}
	}
	var ink colorF
	if len(top) == 0 {
		return p, ink
	}
	for _, t := range top {
		for i := range ink {
			ink[i] += t.c[i] / float64(len(top))
		}
	}
	v, l := colorF{ink[0] - bg[0], ink[1] - bg[1], ink[2] - bg[2]}, 0.0
	for _, x := range v {
		l += x * x
	}
	if l < 40*40 {
		return p, ink
	}
	for y := 0; y < p.h; y++ {
		for x := 0; x < p.w; x++ {
			c := pixel(img, r.Min.X+x, r.Min.Y+y)
			d := ((c[0]-bg[0])*v[0] + (c[1]-bg[1])*v[1] + (c[2]-bg[2])*v[2]) / l
			if d < .04 {
				d = 0
			}
			p.p[y*p.w+x] = math.Min(d, 1.1)
		}
	}
	return p, ink
}

// ends это левый и правый край текста.
func (p patch) ends() (a, b float64) {
	a, b = float64(p.w), 0
	for x := 0; x < p.w; x++ {
		for y := 0; y < p.h; y++ {
			if p.p[y*p.w+x] > .25 {
				a, b = math.Min(a, float64(x)), float64(x+1)
			}
		}
	}
	return
}

// miss говорит, насколько строка не совпала с экраном: 0 точь-в-точь, 1 совсем не то.
// Сравниваются столбцы от a до b.
func (t *textFont) miss(p patch, s string, x, base, em float64, a, b int) float64 {
	e, all := t.differ(p, s, x, base, em, a, b)
	return e / all
}

// differ считает разницу в точках и сколько всего краски сравнивали.
func (t *textFont) differ(p patch, s string, x, base, em float64, a, b int) (float64, float64) {
	a, b = max(a, 0), min(b, p.w)
	if b <= a {
		return 1, 1
	}
	q := newPatch(b-a, p.h)
	t.write(q, s, x-float64(a), base, em)
	e, all := 0.0, 1e-6
	for y := 0; y < p.h; y++ {
		for i := a; i < b; i++ {
			v, was := q.p[y*q.w+i-a], p.p[y*p.w+i]
			e += (v - was) * (v - was)
			all += v*v + was*was
		}
	}
	return e, all
}

// digit узнаёт цифру, которая начинается в x, и говорит, уверена ли.
func (t *textFont) digit(p patch, x, base, em float64) (rune, bool) {
	best, low, next := '0', 9.0, 9.0
	w := t.glyph('0').adv * em
	for r := '0'; r <= '9'; r++ {
		switch e := t.miss(p, string(r), x, base, em, int(math.Round(x)), int(math.Round(x+w))); {
		case e < low:
			next, low, best = low, e, r
		case e < next:
			next = e
		}
	}
	return best, low < .2 && next-low > .04 && next > low*1.4
}

// fill читает строку по образцу, где вместо каждой цифры стоит решётка.
func (t *textFont) fill(p patch, form string, x, base, em float64) (string, float64) {
	out := []rune(form)
	at, sure := x, true
	for i, r := range out {
		if r == '#' {
			ok := false
			out[i], ok = t.digit(p, at, base, em)
			sure = sure && ok
		}
		at += t.glyph(out[i]).adv * em
	}
	s := string(out)
	e := t.miss(p, s, x, base, em, 0, p.w)
	if !sure {
		e += .3 // хоть одна сомнительная цифра портит всё число
	}
	return s, e
}

// ---------- планшет ----------

// pdaLot это один прочитанный лот.
type pdaLot struct {
	IDs    []string // чаще всего один; одинаковые названия различаем потом
	Rank   int      // цвет названия, номер в rankOrder
	Plus   int
	Amount int    // 0, если не разобрали
	Pic    string // картинка вещи, если её нет в базе
	Price  int64
	Left   time.Duration // 0, если не разобрали
}

type pdaPage struct {
	Lots  []pdaLot
	Rows  int   // сколько лотов на экране, включая непрочитанные
	Money int64 // счёт внизу, -1 если не прочитан
	Area  image.Rectangle
	Table image.Rectangle // весь список вместе со счётом внизу
}

const (
	sureText      = .16 // насколько строка может не совпасть
	sureLetterInk = 2   // на сколько точек следующее по похожести название должно быть хуже
)

var (
	ownGreen = colorF{20, 36, 21} // так в игре подсвечены твои лоты
	ownHover = colorF{30, 45, 30} // а так лот, на который наведён курсор
)

func isGreen(img *image.RGBA, x, y int) bool {
	return near(pixel(img, x, y), ownGreen) || near(pixel(img, x, y), ownHover)
}

func near(c, to colorF) bool {
	return math.Abs(c[0]-to[0]) <= 4 && math.Abs(c[1]-to[1]) <= 4 && math.Abs(c[2]-to[2]) <= 4
}

// rowColor это фон лота: у того, что под курсором, он светлее.
func rowColor(img *image.RGBA, x0, top, k float64) colorF {
	if near(pixel(img, int(x0+(pdaWide-5)*k), int(top+pdaRow/2*k)), ownHover) {
		return ownHover
	}
	return ownGreen
}

// findRows ищет зелёные полосы лотов: левый край, верх каждой и масштаб.
func findRows(img *image.RGBA) (x0 int, tops []int, scale float64) {
	W, H := img.Rect.Dx(), img.Rect.Dy()
	// Самая длинная зелёная полоска в каждой строке экрана.
	type run struct{ y, a, b int }
	var runs []run
	for y := 0; y < H; y++ {
		var best run
		for x := 0; x < W; x++ {
			if !isGreen(img, x, y) {
				continue
			}
			a := x
			for x < W && isGreen(img, x, y) {
				x++
			}
			if x-a > best.b-best.a {
				best = run{y, a, x}
			}
		}
		if best.b-best.a > W/12 {
			runs = append(runs, best)
		}
	}
	if len(runs) == 0 {
		return
	}
	// Какая полоска показывает полную ширину лота, видно по высоте: подходит та,
	// при которой находится больше всего лотов.
	count := map[[2]int]int{}
	for _, r := range runs {
		count[[2]int{r.a, r.b}]++
	}
	best := [2]int{}
	for k, n := range count {
		if n < 3 {
			continue
		}
		sc := float64(k[1]-k[0]) / pdaWide
		if sc < .5 || sc > 4 {
			continue
		}
		t := rowTops(img, k[1], sc)
		if len(t) > len(tops) || (len(t) == len(tops) && len(t) > 0 && k[1]-k[0] > best[1]-best[0]) {
			tops, best, x0, scale = t, k, k[0], sc
		}
	}
	return
}

// rowTops ищет верх каждого лота. У правого края текста нет, поэтому там видно,
// где кончается один лот и начинается другой.
func rowTops(img *image.RGBA, right int, scale float64) (tops []int) {
	H := img.Rect.Dy()
	x, tall := right-max(int(4*scale), 2), 0
	for y := 0; y <= H; y++ {
		if y < H && isGreen(img, x, y) {
			tall++
			continue
		}
		// Нажатый лот вдвое выше: под ним открыта кнопка «Отменить лот».
		if t := float64(tall); (t > (pdaRow-3)*scale && t < pdaRow*scale+1) || (t > (2*pdaRow-3)*scale && t < 2*pdaRow*scale+1) {
			tops = append(tops, y-tall)
		}
		tall = 0
	}
	return
}

// readLots читает с картинки экрана все твои лоты, которые видно.
func readLots(img *image.RGBA) (pdaPage, bool) {
	page := pdaPage{Money: -1}
	x0, tops, k := findRows(img)
	if len(tops) == 0 {
		return page, false
	}
	page.Rows = len(tops)
	page.Table = image.Rect(x0-int(pdaIcon*k)-2, tops[0]-2, x0+int((pdaWide+6)*k), tops[0]+int((pdaBillY+6)*k)).Intersect(img.Rect)
	page.Area = image.Rect(x0-int(pdaIcon*k), tops[0], x0+int(pdaWide*k), tops[len(tops)-1]+int(pdaRow*k)).Intersect(img.Rect)
	// Берём ту Tahoma, которой слово «Осталось» в первых лотах выходит точнее.
	var t *textFont
	low := math.Inf(1)
	for _, f := range loadTahoma() {
		for _, top := range tops[:min(len(tops), 3)] {
			px, py := x0+int(k), top+int(19*k)
			p, _ := take(img, px, py, x0+int(60*k), top+int(36*k), rowColor(img, float64(x0), float64(top), k))
			if e := f.miss(p, "Осталось", float64(x0-px)+pdaNameX*k, float64(top-py)+pdaTimeY*k, pdaEm*k, 0, int(54*k)); e < low {
				low, t = e, f
			}
		}
	}
	if t == nil {
		return page, true
	}
	names := t.names()
	for _, top := range tops {
		if l, ok := t.readRow(img, names, float64(x0), float64(top), k); ok {
			page.Lots = append(page.Lots, l)
		}
	}
	page.Money = t.readBill(img, float64(x0), float64(tops[0]), k)
	return page, true
}

func (t *textFont) readRow(img *image.RGBA, names []pdaName, x0, top, k float64) (pdaLot, bool) {
	var l pdaLot
	bg := rowColor(img, x0, top, k)
	cut := func(a, b, c, d float64) (patch, colorF, float64, float64) {
		px, py := int(x0+a*k), int(top+b*k)
		p, ink := take(img, px, py, int(x0+c*k), int(top+d*k), bg)
		return p, ink, x0 - float64(px), top - float64(py)
	}
	// Название
	p, ink, ox, oy := cut(1, 1, 215, 18.5)
	n, dx, dy, ok := t.knownName(p, names, ox+pdaNameX*k, oy+pdaNameY*k, pdaEm*k)
	l.Rank = rankByColor(ink)
	if ok {
		l.IDs, l.Plus = n.ids, n.plus
		if it := itemByID[l.IDs[0]]; it != nil && it.Icon == "" {
			l.Pic = rowPicture(img, x0, top, k)
		}
	} else if s := t.knownSpelling(p, ox+pdaNameX*k, oy+pdaNameY*k); s != "" {
		// Такой вещи в базе ещё нет, поэтому запоминаем, как она выглядит.
		l.IDs = []string{newID + s}
		if moduleOf(s) {
			l.IDs = []string{moduleID}
		}
		l.Pic = rowPicture(img, x0, top, k)
	} else {
		return l, false
	}
	// Цена
	p, _, ox, oy = cut(325, 4, 445, 33)
	best := math.Inf(1)
	for _, tail := range []string{" рублей", " рубля", " рубль"} {
		s, e := t.sum(p, "", tail, func(w float64) float64 { return ox + pdaPriceX*k - w/2 }, oy+pdaPriceY*k+dy, pdaEm*k)
		if e < best {
			best, l.Price = e, s
		}
	}
	if best > sureText || l.Price <= 0 {
		return l, false
	}
	// Время
	p, _, ox, oy = cut(1, 19, 215, 36)
	_, end := p.ends()
	best = math.Inf(1)
	for _, h := range []string{"", "# ч ", "## ч "} {
		for _, m := range []string{"", "# мин ", "## мин "} {
			if h != "" && m == "" {
				continue
			}
			for _, c := range []string{"# с", "## с"} {
				if w := t.width("Осталось "+strings.ReplaceAll(h+m+c, "#", "0")) * pdaEm * k; math.Abs(ox+pdaNameX*k+dx+w-end) > 3*k {
					continue
				}
				s, e := t.fill(p, "Осталось "+h+m+c, ox+pdaNameX*k+dx, oy+pdaTimeY*k+dy, pdaEm*k)
				if e < best {
					best, l.Left = e, parseLeft(s)
				}
			}
		}
	}
	if best > sureText {
		l.Left = 0 // мешает курсор или ещё что-то; лот найдём по цене
	}
	l.Amount = 1
	if !uneven(l.IDs[0]) { // артефакты, оружие и броня пачками не бывают
		l.Amount = t.readAmount(img, x0, top, k)
	}
	return l, true
}

func rowPicture(img *image.RGBA, x0, top, k float64) string {
	return cutPicture(img, image.Rect(int(x0-pdaIcon*k)+1, int(top)+1, int(x0)-1, int(top+(pdaRow-2)*k)))
}

func parseLeft(s string) (d time.Duration) {
	n := time.Duration(0)
	for _, w := range strings.Fields(s) {
		switch w {
		case "ч":
			d += n * time.Hour
		case "мин":
			d += n * time.Minute
		case "с":
			d += n * time.Second
		default:
			n = 0
			for _, r := range w {
				if r >= '0' && r <= '9' {
					n = n*10 + time.Duration(r-'0')
				}
			}
		}
	}
	return
}

// sum читает сумму: пробует разное число цифр и берёт то, что совпало лучше.
func (t *textFont) sum(p patch, head, tail string, start func(w float64) float64, base, em float64) (int64, float64) {
	var out int64
	low := math.Inf(1)
	from, _ := p.ends()
	for n := 1; n <= 11; n++ {
		form := ""
		for i := n; i > 0; i-- {
			form += "#"
			if i > 1 && i%3 == 1 {
				form += " "
			}
		}
		form = head + form + tail
		x := start(t.width(strings.ReplaceAll(form, "#", "0")) * em)
		if x < -em {
			break
		}
		// Начало числа сразу говорит, сколько в нём цифр. На картинке предмета так нельзя: там фон.
		if tail != "" && math.Abs(x+em*.05-from) > em*.2 {
			continue
		}
		// Место известно с точностью до доли точки, поэтому пробуем и чуть рядом.
		for _, d := range [][2]float64{{0, 0}, {-.3, 0}, {.3, 0}, {0, -.3}, {0, .3}, {-.5, -.5}, {.5, .5}, {-.5, .5}, {.5, -.5}} {
			s, e := t.fill(p, form, x+d[0], base+d[1], em)
			if e >= low {
				continue
			}
			low, out = e, 0
			for _, r := range strings.TrimPrefix(s, head) {
				if r >= '0' && r <= '9' {
					out = out*10 + int64(r-'0')
				}
			}
		}
	}
	return out, low
}

// readBill читает счёт в нижнем углу планшета.
func (t *textFont) readBill(img *image.RGBA, x0, top, k float64) int64 {
	px, py := int(x0+(pdaBillX-260)*k), int(top+(pdaBillY-18)*k)
	r := image.Rect(px, py, int(x0+(pdaBillX+3)*k), int(top+(pdaBillY+4.5)*k))
	if !r.In(img.Rect) {
		return -1
	}
	p, _ := take(img, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y, pixel(img, r.Min.X+1, r.Min.Y+1))
	s, e := t.sum(p, "Счет: ", " руб.", func(w float64) float64 { return x0 + pdaBillX*k - float64(px) - w }, top+pdaBillY*k-float64(py), pdaBillEm*k)
	if e > sureText {
		return -1
	}
	return s
}

// readAmount читает белые цифры на картинке предмета. Если их нет, это одна штука.
func (t *textFont) readAmount(img *image.RGBA, x0, top, k float64) int {
	px, py := int(x0-pdaIcon*k), int(top+14*k)
	r := image.Rect(px, py, int(x0), int(top+35*k)).Intersect(img.Rect)
	p := newPatch(r.Dx(), r.Dy())
	white := 0
	for y := 0; y < p.h; y++ {
		for x := 0; x < p.w; x++ {
			c := pixel(img, r.Min.X+x, r.Min.Y+y)
			v := (math.Min(math.Min(c[0], c[1]), c[2]) - 90) / 165
			p.p[y*p.w+x] = math.Min(math.Max(v, 0), 1)
			if v > .9 {
				white++
			}
		}
	}
	if float64(white) < 6*k*k {
		return 1
	}
	end, base := x0+pdaAmountX*k-float64(px), top+pdaAmountY*k-float64(py)
	n, e := t.sum(p, "", "", func(w float64) float64 { return end - w }, base, pdaAmountEm*k)
	if e > .3 || n < 1 {
		return 0
	}
	return int(n)
}

// ---------- названия ----------

type pdaName struct {
	s    string
	ids  []string
	plus int
	w    float64 // ширина в долях размера букв
}

var (
	namesMu   sync.Mutex
	namesFont *textFont
	namesAll  []pdaName
)

// names это все названия, какие бывают, вместе с заточкой, от узких к широким.
func (t *textFont) names() []pdaName {
	namesMu.Lock()
	defer namesMu.Unlock()
	if namesFont == t {
		return namesAll
	}
	at := map[string]int{}
	var out []pdaName
	add := func(s, id string, plus int) {
		if i, ok := at[s]; ok {
			out[i].ids = append(out[i].ids, id)
			return
		}
		at[s] = len(out)
		out = append(out, pdaName{s, []string{id}, plus, t.width(s)})
	}
	// Длинное название игра обрезает и ставит три точки. Где именно, известно с
	// точностью до буквы, поэтому пробуем оба места.
	whole := add
	add = func(s, id string, plus int) {
		if w := t.width(s); w <= pdaNameMax {
			whole(s, id, plus)
			if w <= pdaNameMax-pdaNameSlack {
				return
			}
		}
		r, was := []rune(s), ""
		for _, most := range []float64{pdaNameMax - pdaNameSlack, pdaNameMax} {
			if t.width(s) <= most {
				continue
			}
			n := len(r)
			for n > 0 && t.width(string(r[:n]))+t.width("...") > most {
				n--
			}
			if cut := string(r[:n]) + "..."; cut != was {
				was = cut
				if i, ok := at[cut]; !ok || !slices.Contains(out[i].ids, id) {
					whole(cut, id, 0)
				}
			}
		}
	}
	for _, it := range items {
		add(it.Name, it.ID, 0)
		if it.Cat == "art" || it.Cat == "weapon" || it.Cat == "armor" {
			for n := 1; n <= 15; n++ {
				add(it.Name+" | +"+itoa(int64(n)), it.ID, n) // так пишет игра
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].w < out[j].w })
	namesFont, namesAll = t, out
	return out
}

// Пока список листают, на экране те же строки. Уже узнанные названия
// помним по картинке и второй раз не ищем.
type nameSeen struct {
	n      pdaName
	dx, dy float64
	ok     bool
	spelt  string // прочитано по буквам: в базе такого нет
}

var seenNames = map[uint64]nameSeen{}

func patchKey(p patch, x, base float64) uint64 {
	h := fnv.New64a()
	b := make([]byte, len(p.p), len(p.p)+4)
	for i, v := range p.p {
		b[i] = byte(v * 31)
	}
	h.Write(append(b, byte(p.w), byte(p.h), byte(x*50), byte(base*50)))
	return h.Sum64()
}

func remember(key uint64, s nameSeen) {
	namesMu.Lock()
	if len(seenNames) > 500 {
		clear(seenNames)
	}
	seenNames[key] = s
	namesMu.Unlock()
}

func recall(key uint64) (nameSeen, bool) {
	namesMu.Lock()
	defer namesMu.Unlock()
	s, ok := seenNames[key]
	return s, ok
}

func (t *textFont) knownName(p patch, names []pdaName, x, base, em float64) (pdaName, float64, float64, bool) {
	key := patchKey(p, x, base)
	s, was := recall(key)
	if !was {
		s.n, s.dx, s.dy, s.ok = t.findName(p, names, x, base, em)
		if !s.ok {
			// Может, часть названия закрыл курсор: прочтём по буквам и поищем похожее.
			if text, bad := t.spell(p, x, base, em); bad <= .3 {
				if s.n, s.ok = closest(text, names); !s.ok && bad <= .12 {
					s.spelt = text
				}
			}
		}
		remember(key, s)
	}
	return s.n, s.dx, s.dy, s.ok
}

// knownSpelling это название, прочитанное по буквам, или пустая строка.
func (t *textFont) knownSpelling(p patch, x, base float64) string {
	s, _ := recall(patchKey(p, x, base))
	return s.spelt
}

// findName ищет, какое название написано, и насколько строка сдвинута от ожидаемого места.
func (t *textFont) findName(p patch, names []pdaName, x, base, em float64) (n pdaName, dx, dy float64, ok bool) {
	_, end := p.ends()
	// Сначала отбираем по ширине: она у каждой надписи своя.
	want := (end - x) / em
	slack := 2.5 / em
	i := sort.Search(len(names), func(i int) bool { return names[i].w >= want-slack })
	d1, d2, share := math.Inf(1), math.Inf(1), 1.0
	for ; i < len(names) && names[i].w <= want+slack+.1; i++ {
		e, all := t.differ(p, names[i].s, x, base, em, 0, p.w)
		switch {
		case e < d1:
			d2, d1, n, share = d1, e, names[i], e/all
		case e < d2:
			d2 = e
		}
	}
	if share > .6 {
		return n, 0, 0, false
	}
	// Похожие названия отличаются одной буквой, поэтому разницу считаем в точках,
	// а не в долях: на длинной строке одна буква это мало.
	if d2-d1 < sureLetterInk*em*em/(pdaEm*pdaEm) {
		return n, 0, 0, false
	}
	for step := .4; step > .05; step /= 2 {
		for _, m := range [][2]float64{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
			if e := t.miss(p, n.s, x+dx+m[0]*step, base+dy+m[1]*step, em, 0, p.w); e < share {
				share, dx, dy = e, dx+m[0]*step, dy+m[1]*step
			}
		}
	}
	return n, dx, dy, share <= sureText
}

// rankByColor узнаёт редкость по цвету названия.
func rankByColor(c colorF) int {
	hi, lo := math.Max(math.Max(c[0], c[1]), c[2]), math.Min(math.Min(c[0], c[1]), c[2])
	if hi-lo < hi*.18 {
		return 0 // белое
	}
	var hue float64
	switch hi {
	case c[0]:
		hue = math.Mod((c[1]-c[2])/(hi-lo)*60+360, 360)
	case c[1]:
		hue = (c[2]-c[0])/(hi-lo)*60 + 120
	default:
		hue = (c[0]-c[1])/(hi-lo)*60 + 240
	}
	switch {
	case hue < 25 || hue >= 340:
		return 4 // красное
	case hue < 75:
		return 5 // жёлтое
	case hue < 165:
		return 1 // зелёное
	case hue < 255:
		return 2 // синее
	}
	return 3 // розовое
}
