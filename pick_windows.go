package main

import (
	"context"
	"image"
	"image/draw"
	"math"
	"time"
	"unsafe"
)

// Даёт обвести кусок экрана мышкой, чтобы узнать цены на вещи в нём.
//
// Экран замирает и темнеет: это снимок, показанный поверх всего. Обведённое
// остаётся светлым. Снимок живёт только в памяти, на диск не попадает.

const (
	wmPaint       = 0x000F
	wmEraseBkgnd  = 0x0014
	pickWait      = time.Minute // если передумали и ушли, экран вернётся сам
	pickSmall     = 24          // меньше этого значит, что рука дрогнула
	pickFrame     = 0x004AD2FF  // цвет рамки, как у кнопок; в Windows цвета записаны наоборот
	pickHintText  = "Обведи вещи, которые хочешь продать"
	pickHintSmall = "Правая кнопка мыши или Esc: отмена"
)

// surface это картинка, которую Windows умеет быстро копировать на экран.
type surface struct{ dc, bmp, old uintptr }

func newSurface(img *image.RGBA) (s surface, ok bool) {
	screen := call(user32, "GetDC", 0)
	defer call(user32, "ReleaseDC", 0, screen)
	w, h := img.Rect.Dx(), img.Rect.Dy()
	s.dc = call(gdi32, "CreateCompatibleDC", screen)
	bi := bitmapInfo{width: int32(w), height: -int32(h), planes: 1, bits: 32}
	bi.size = 40
	var bits unsafe.Pointer
	s.bmp = call(gdi32, "CreateDIBSection", s.dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if s.bmp == 0 || bits == nil {
		call(gdi32, "DeleteDC", s.dc)
		return surface{}, false
	}
	dst := unsafe.Slice((*byte)(bits), w*h*4)
	for i := 0; i+3 < len(dst); i += 4 {
		dst[i], dst[i+1], dst[i+2], dst[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], 255
	}
	s.old = call(gdi32, "SelectObject", s.dc, s.bmp)
	return s, true
}

func (s surface) free() {
	if s.dc != 0 {
		call(gdi32, "SelectObject", s.dc, s.old)
		call(gdi32, "DeleteObject", s.bmp)
		call(gdi32, "DeleteDC", s.dc)
	}
}

// copyTo переносит кусок r на другую картинку, на то же место.
func (s surface) copyTo(dc uintptr, r image.Rectangle) {
	if !r.Empty() {
		call(gdi32, "BitBlt", dc, uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Dx()), uintptr(r.Dy()), s.dc, uintptr(r.Min.X), uintptr(r.Min.Y), 0x00CC0020)
	}
}

type picker struct {
	hwnd              uintptr
	shot              *image.RGBA
	dark, clear, view surface
	from              image.Point
	sel               image.Rectangle
	down              bool
	was               bool // окошко было открыто; если передумают, вернём его
	until             time.Time
}

// pickArea начинает выбор. Второе нажатие отменяет его.
func (o *overlayWin) pickArea() {
	if o.pick != nil {
		o.cancelPick()
		return
	}
	was := o.shown
	// Сначала убираем с экрана себя, иначе попадём на снимок.
	if o.shown || !o.popUntil.IsZero() {
		o.hide()
		o.unpop()
		call(dwmapi, "DwmFlush")
		time.Sleep(60 * time.Millisecond)
	}
	o.place()
	shot := grab(int(o.mon.l), int(o.mon.t), int(o.mon.r-o.mon.l), int(o.mon.b-o.mon.t))
	if shot == nil || !o.beginPick(shot) {
		logf("не вышло снять экран, чтобы обвести вещи")
		o.queue = append(o.queue, alert{Head: "Не вышло", Short: "Не смог снять экран, попробуй ещё раз"})
		return
	}
	o.pick.was = was
}

// cancelPick: человек передумал.
func (o *overlayWin) cancelPick() {
	was := o.pick != nil && o.pick.was
	o.endPick()
	if was {
		o.appear()
	}
}

// beginPick показывает снимок поверх всего на том мониторе, где он сделан.
func (o *overlayWin) beginPick(shot *image.RGBA) bool {
	p := &picker{shot: shot, until: time.Now().Add(pickWait)}
	dim := darken(shot, math.Max(float64(shot.Rect.Dy())/1080, 1))
	var a, b, c bool
	p.dark, a = newSurface(dim)
	p.clear, b = newSurface(shot)
	p.view, c = newSurface(dim)
	if a && b && c {
		// Поверх всех, без кнопки на панели задач и без перехвата фокуса у игры.
		p.hwnd = call(user32, "CreateWindowExW", 0x8|0x80|0x08000000, uintptr(unsafe.Pointer(utf16(pickClass))), uintptr(unsafe.Pointer(utf16("Барыч"))),
			0x80000000, uintptr(o.mon.l), uintptr(o.mon.t), uintptr(shot.Rect.Dx()), uintptr(shot.Rect.Dy()), 0, 0, call(kernel32, "GetModuleHandleW", 0), 0)
	}
	if p.hwnd == 0 {
		p.free()
		return false
	}
	o.pick = p
	call(user32, "RegisterHotKey", o.hwnd, hkEsc, modNoRepeat, 0x1B)
	call(user32, "ShowWindow", p.hwnd, 8)
	call(user32, "SetWindowPos", p.hwnd, ^uintptr(0), 0, 0, 0, 0, 0x1|0x2|0x10|0x200)
	return true
}

const pickClass = "BarygaPick"

func (p *picker) free() {
	p.dark.free()
	p.clear.free()
	p.view.free()
}

func (o *overlayWin) endPick() {
	p := o.pick
	if p == nil {
		return
	}
	o.pick = nil
	call(user32, "UnregisterHotKey", o.hwnd, hkEsc)
	call(user32, "DestroyWindow", p.hwnd)
	p.free()
}

// darken затемняет снимок и пишет сверху, что делать.
func darken(shot *image.RGBA, scale float64) *image.RGBA {
	out := image.NewRGBA(shot.Rect)
	for i := 0; i+3 < len(shot.Pix); i += 4 {
		for c := 0; c < 3; c++ {
			out.Pix[i+c] = uint8(int(shot.Pix[i+c]) * 2 / 5)
		}
		out.Pix[i+3] = 255
	}
	t := themes["green"]
	c := &canvas{out, scale}
	w := math.Max(c.width(pickHintText, "bold", 20), c.width(pickHintSmall, "text", 15)) + 48
	x := (float64(shot.Rect.Dx())/scale - w) / 2
	c.box(x, 24, w, 70, 8, t.wall)
	c.text(x+(w-c.width(pickHintText, "bold", 20))/2, 54, pickHintText, "bold", 20, t.cash)
	c.text(x+(w-c.width(pickHintSmall, "text", 15))/2, 79, pickHintSmall, "text", 15, t.text)
	return out
}

// drawTo растягивает рамку и перерисовывает только то, что поменялось.
func (p *picker) drawTo(sel image.Rectangle) {
	all := p.shot.Rect
	changed := p.sel.Union(sel).Inset(-3).Intersect(all)
	p.sel = sel
	p.dark.copyTo(p.view.dc, changed)
	p.clear.copyTo(p.view.dc, sel.Intersect(all))
	if !sel.Empty() {
		brush := call(gdi32, "CreateSolidBrush", pickFrame)
		b := sel.Inset(-2)
		for _, r := range []image.Rectangle{{b.Min, image.Pt(b.Max.X, sel.Min.Y)}, {image.Pt(b.Min.X, sel.Max.Y), b.Max},
			{b.Min, image.Pt(sel.Min.X, b.Max.Y)}, {image.Pt(sel.Max.X, b.Min.Y), b.Max}} {
			w := rect{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)}
			call(user32, "FillRect", p.view.dc, uintptr(unsafe.Pointer(&w)), brush)
		}
		call(gdi32, "DeleteObject", brush)
	}
	w := rect{int32(changed.Min.X), int32(changed.Min.Y), int32(changed.Max.X), int32(changed.Max.Y)}
	call(user32, "InvalidateRect", p.hwnd, uintptr(unsafe.Pointer(&w)), 0)
}

func (o *overlayWin) pickProc(hwnd, msg, wp, lp uintptr) uintptr {
	p := o.pick
	if p == nil || (p.hwnd != 0 && p.hwnd != hwnd) {
		return call(user32, "DefWindowProcW", hwnd, msg, wp, lp)
	}
	at := image.Pt(int(int16(lp)), int(int16(lp>>16)))
	switch uint32(msg) {
	case wmPaint:
		var ps struct {
			dc      uintptr
			erase   int32
			r       rect
			restore int32
			inc     int32
			rest    [32]byte
		}
		dc := call(user32, "BeginPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
		p.view.copyTo(dc, image.Rect(int(ps.r.l), int(ps.r.t), int(ps.r.r), int(ps.r.b)))
		call(user32, "EndPaint", hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmMouseActivate:
		return 3 // клик не сворачивает игру и не забирает у неё фокус
	case wmLButtonDown:
		call(user32, "SetCapture", hwnd)
		p.from, p.down = at, true
		return 0
	case wmMouseMove:
		if p.down {
			p.drawTo(image.Rectangle{Min: p.from, Max: at}.Canon())
		}
		return 0
	case wmLButtonUp:
		if !p.down {
			return 0
		}
		p.down = false
		call(user32, "ReleaseCapture")
		sel := image.Rectangle{Min: p.from, Max: at}.Canon().Intersect(p.shot.Rect)
		if sel.Dx() < pickSmall || sel.Dy() < pickSmall {
			p.drawTo(image.Rectangle{})
			return 0
		}
		o.picked(sel)
		return 0
	case wmCaptureLost:
		p.down = false
		return 0
	case wmRButtonUp:
		o.cancelPick()
		return 0
	}
	return call(user32, "DefWindowProcW", hwnd, msg, wp, lp)
}

// picked вырезает обведённое, показывает окошко на вкладке «Оценить» и
// отправляет картинку узнавать.
func (o *overlayWin) picked(sel image.Rectangle) {
	shot := o.pick.shot
	o.endPick()
	// Берём запас в одну клетку: так лучше видно сетку, даже если обвели одну вещь.
	k := float64(shot.Rect.Dy()) / 1080
	area := sel.Inset(-int(bagH*k) - 4).Intersect(shot.Rect)
	pic := image.NewRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
	draw.Draw(pic, pic.Rect, shot, area.Min, draw.Src)
	look := o.app.lookWorth()
	o.m.tab, o.m.skip = tabWorth, 0
	o.appear()
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Minute)
		defer stop()
		o.app.readAndPrice(ctx, look, pic, sel.Sub(area.Min), k)
	}()
}
