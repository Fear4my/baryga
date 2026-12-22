package main

import (
	"embed"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
	"golang.org/x/image/webp"
)

// Маленький художник для окошка поверх игры: прямоугольники, текст, картинки.
// Браузер для окошка не нужен, поэтому оно почти не ест память.

//go:embed overlayfonts/*.ttf
var fontFS embed.FS

type canvas struct {
	img   *image.RGBA
	scale float64
}

func newCanvas(w, h int, scale float64) *canvas {
	return &canvas{image.NewRGBA(image.Rect(0, 0, int(math.Ceil(float64(w)*scale)), int(math.Ceil(float64(h)*scale)))), scale}
}

func rgb(s string) color.RGBA {
	v := func(i int) uint8 {
		n := 0
		for _, c := range s[i : i+2] {
			n *= 16
			switch {
			case c >= 'a':
				n += int(c-'a') + 10
			default:
				n += int(c - '0')
			}
		}
		return uint8(n)
	}
	return color.RGBA{v(1), v(3), v(5), 255}
}

// box рисует прямоугольник со скруглёнными углами.
func (c *canvas) box(x, y, w, h, r float64, col color.Color) {
	s := float32(c.scale)
	X, Y, W, H, R := float32(x)*s, float32(y)*s, float32(w)*s, float32(h)*s, float32(r)*s
	b := image.Rect(int(X)-1, int(Y)-1, int(X+W)+2, int(Y+H)+2).Intersect(c.img.Bounds())
	if b.Empty() {
		return
	}
	ox, oy := float32(b.Min.X), float32(b.Min.Y)
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	X, Y = X-ox, Y-oy
	const k = 0.5523
	z.MoveTo(X+R, Y)
	z.LineTo(X+W-R, Y)
	z.CubeTo(X+W-R+R*k, Y, X+W, Y+R-R*k, X+W, Y+R)
	z.LineTo(X+W, Y+H-R)
	z.CubeTo(X+W, Y+H-R+R*k, X+W-R+R*k, Y+H, X+W-R, Y+H)
	z.LineTo(X+R, Y+H)
	z.CubeTo(X+R-R*k, Y+H, X, Y+H-R+R*k, X, Y+H-R)
	z.LineTo(X, Y+R)
	z.CubeTo(X, Y+R-R*k, X+R-R*k, Y, X+R, Y)
	z.ClosePath()
	z.Draw(c.img, b, image.NewUniform(col), image.Point{})
}

var (
	faceMu sync.Mutex
	fonts  = map[string]*opentype.Font{}
	faces  = map[faceKey]font.Face{}
)

type faceKey struct {
	name string
	size float64
}

func (c *canvas) face(name string, size float64) font.Face {
	faceMu.Lock()
	defer faceMu.Unlock()
	k := faceKey{name, size * c.scale}
	if f := faces[k]; f != nil {
		return f
	}
	f := fonts[name]
	if f == nil {
		b, err := fontFS.ReadFile("overlayfonts/" + name + ".ttf")
		if err != nil {
			panic(err)
		}
		if f, err = opentype.Parse(b); err != nil {
			panic(err)
		}
		fonts[name] = f
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: k.size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	faces[k] = face
	return face
}

func (c *canvas) width(s, name string, size float64) float64 {
	return float64(font.MeasureString(c.face(name, size), s)) / 64 / c.scale
}

// text пишет строку; y это линия, на которой стоят буквы. Возвращает ширину.
func (c *canvas) text(x, y float64, s, name string, size float64, col color.Color) float64 {
	d := font.Drawer{Dst: c.img, Src: image.NewUniform(col), Face: c.face(name, size),
		Dot: fixed.Point26_6{X: fixed.Int26_6(x * c.scale * 64), Y: fixed.Int26_6(math.Round(y*c.scale) * 64)}}
	start := d.Dot.X
	d.DrawString(s)
	return float64(d.Dot.X-start) / 64 / c.scale
}

// right пишет строку так, чтобы она кончалась на x.
func (c *canvas) right(x, y float64, s, name string, size float64, col color.Color) float64 {
	w := c.width(s, name, size)
	c.text(x-w, y, s, name, size, col)
	return w
}

// fit укорачивает строку до нужной ширины.
func (c *canvas) fit(s, name string, size, max float64) string {
	if c.width(s, name, size) <= max {
		return s
	}
	r := []rune(s)
	for len(r) > 1 {
		r = r[:len(r)-1]
		t := strings.TrimRight(string(r), " ,") + "…"
		if c.width(t, name, size) <= max {
			return t
		}
	}
	return s
}

// wrap делит строку на несколько так, чтобы каждая помещалась.
func (c *canvas) wrap(s, name string, size, max float64) (out []string) {
	line := ""
	for _, w := range strings.Fields(s) {
		if line != "" && c.width(line+" "+w, name, size) > max {
			out, line = append(out, line), ""
		}
		line = strings.TrimSpace(line + " " + w)
	}
	return append(out, line)
}

var iconCache = map[string]*image.RGBA{}

func (c *canvas) icon(x, y, size float64, id string) {
	px := int(math.Round(size * c.scale))
	k := id + "/" + itoa(int64(px))
	faceMu.Lock()
	img, ok := iconCache[k]
	faceMu.Unlock()
	if !ok {
		if f, err := uiFS.Open("ui/icons/" + id + ".webp"); err == nil {
			if src, err := webp.Decode(f); err == nil {
				b := src.Bounds()
				k := float64(px) / math.Max(float64(b.Dx()), float64(b.Dy()))
				w, h := int(float64(b.Dx())*k), int(float64(b.Dy())*k)
				img = image.NewRGBA(image.Rect(0, 0, px, px))
				draw.CatmullRom.Scale(img, image.Rect((px-w)/2, (px-h)/2, (px-w)/2+w, (px-h)/2+h), src, b, draw.Over, nil)
			}
			f.Close()
		}
		newPicMu.Lock()
		if src := newPics[id]; src != nil {
			img = image.NewRGBA(image.Rect(0, 0, px, px))
			draw.CatmullRom.Scale(img, img.Rect, src, src.Bounds(), draw.Over, nil)
		}
		newPicMu.Unlock()
		faceMu.Lock()
		if len(iconCache) > 80 {
			iconCache = map[string]*image.RGBA{}
		}
		iconCache[k] = img
		faceMu.Unlock()
	}
	if img != nil {
		p := image.Pt(int(math.Round(x*c.scale)), int(math.Round(y*c.scale)))
		draw.Draw(c.img, img.Bounds().Add(p), img, image.Point{}, draw.Over)
	}
}
