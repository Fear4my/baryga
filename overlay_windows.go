package main

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// Показывает окошко поверх других окон и держит значок у часов.
// Это обычное окно Windows «всегда сверху»: в игру программа не лезет,
// её память не читает и клавиши за тебя не нажимает.

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
)

// call зовёт функцию Windows. Строчка с go: ниже важна: без неё Go может передвинуть
// в памяти то, куда Windows как раз пишет ответ.
//
//go:uintptrescapes
func call(d *syscall.LazyDLL, name string, a ...uintptr) uintptr {
	p := d.NewProc(name)
	if p.Find() != nil {
		return 0
	}
	r, _, _ := p.Call(a...)
	return r
}

func utf16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

type (
	point struct{ x, y int32 }
	rect  struct{ l, t, r, b int32 }
	msgT  struct {
		hwnd    uintptr
		message uint32
		wParam  uintptr
		lParam  uintptr
		time    uint32
		pt      point
	}
	wndClass struct {
		size, style            uint32
		proc                   uintptr
		clsExtra, wndExtra     int32
		inst, icon, cursor, bg uintptr
		menu, name             *uint16
		iconSm                 uintptr
	}
	monitorInfo struct {
		size          uint32
		monitor, work rect
		flags         uint32
	}
	bitmapInfo struct {
		size          uint32
		width, height int32
		planes, bits  uint16
		compression   uint32
		sizeImage     uint32
		xppm, yppm    int32
		used, imp     uint32
		colors        [4]byte
	}
	notifyIcon struct {
		size             uint32
		hwnd             uintptr
		id, flags, msg   uint32
		icon             uintptr
		tip              [128]uint16
		state, stateMask uint32
		info             [256]uint16
		version          uint32
		title            [64]uint16
		infoFlags        uint32
		guid             [16]byte
		balloon          uintptr
	}
)

const (
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmEndSession    = 0x0016
	wmMouseActivate = 0x0021
	wmDisplayChange = 0x007E
	wmTimer         = 0x0113
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmRButtonUp     = 0x0205
	wmMouseWheel    = 0x020A
	wmCaptureLost   = 0x0215
	wmDpiChanged    = 0x02E0
	wmHotkey        = 0x0312
	wmTray          = 0x8001
	wmReload        = 0x8002

	hkToggle = 1
	hkUp     = 2
	hkDown   = 3
	hkPick   = 4
	hkEsc    = 5

	modAlt      = 1
	modCtrl     = 2
	modNoRepeat = 0x4000
)

type overlayWin struct {
	app  *App
	page func()
	done chan struct{}

	alive atomic.Int64 // когда окошко последний раз подавало признаки жизни

	mu   sync.Mutex
	hwnd uintptr
	err  string

	// Дальше всё живёт только в потоке окна.
	m          overlayModel
	hits       []hit
	shown      bool
	on         bool
	dpi        float64 // масштаб экрана в Windows
	scale      float64 // он же вместе с размером, который выбрал человек
	w, h       int
	mon        rect
	x, y       int32
	drag       bool
	grab       point
	press      string
	noteAt     time.Time
	version    int64
	drawn      time.Time
	fresh      int64
	fats       int64
	beeped     time.Time
	taskbarMsg uint32

	seen     int64   // последнее важное сообщение, о котором знаем
	queue    []alert // ждут, пока покажем их поверх игры
	popped   alert
	popUntil time.Time // до какого времени висит сообщение; ноль, если его нет

	money    chan moneyRead // что увидели на экране
	tell     chan string    // что сказать внизу окошка, когда ответит аукцион
	busy     bool           // подглядываем
	scanning bool           // рассматриваем снимок, сделанный по клавише
	game     uintptr        // окно, в котором нашли инвентарь
	look     time.Time
	writing  int   // сколько страниц лотов ещё сверяем
	turn     bool  // в прошлый раз смотрели на лоты, а не на деньги
	bill     int64 // прошлое чтение счёта в планшете
	last     int64 // прошлое чтение: верим, когда два раза подряд одно и то же

	pick *picker // человек обводит вещи; nil, если нет
}

type moneyRead struct {
	sum   int64
	at    image.Rectangle // место строки на мониторе
	saw   sight
	full  bool // смотрели весь экран по нажатию клавиши
	mon   rect
	game  uintptr
	pic   []byte   // строка, которую не разобрали
	page  *pdaPage // на экране была страница «Мои лоты»
	taken time.Time
}

func startOverlay(a *App, page func()) overlayer {
	o := &overlayWin{app: a, page: page, done: make(chan struct{}), money: make(chan moneyRead, 4), tell: make(chan string, 4), last: -1, bill: -1}
	ready := make(chan bool, 1)
	go o.loop(ready)
	if !<-ready {
		return nil
	}
	o.alive.Store(time.Now().UnixMilli())
	go o.watch()
	return o
}

// watch следит, живо ли окошко. Если оно молчит, в журнал попадёт, чем оно
// было занято: без этого такую поломку на чужом компьютере не найти.
func (o *overlayWin) watch() {
	for {
		select {
		case <-o.done:
			return
		case <-time.After(5 * time.Second):
		}
		if quiet := time.Since(time.UnixMilli(o.alive.Load())); quiet > 15*time.Second {
			b := make([]byte, 1<<18)
			logf("окошко не отвечает уже %v:\n%s", quiet.Round(time.Second), b[:runtime.Stack(b, true)])
			for time.Since(time.UnixMilli(o.alive.Load())) > 15*time.Second {
				time.Sleep(time.Second)
			}
			logf("окошко снова отвечает")
		}
	}
}

func (o *overlayWin) problem() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

func (o *overlayWin) post(m uint32) {
	o.mu.Lock()
	h := o.hwnd
	o.mu.Unlock()
	if h != 0 {
		call(user32, "PostMessageW", h, uintptr(m), 0, 0)
	}
}

func (o *overlayWin) reload() { o.post(wmReload) }

func (o *overlayWin) close() {
	o.post(wmClose)
	select {
	case <-o.done:
	case <-time.After(2 * time.Second):
	}
}

func (o *overlayWin) loop(ready chan bool) {
	runtime.LockOSThread()
	defer close(o.done)
	inst := call(kernel32, "GetModuleHandleW", 0)
	name := utf16("BarygaOverlay")
	wc := wndClass{proc: syscall.NewCallback(o.proc), inst: inst, name: name,
		icon: call(user32, "LoadIconW", inst, 1), cursor: call(user32, "LoadCursorW", 0, 32512)}
	wc.size = uint32(unsafe.Sizeof(wc))
	call(user32, "RegisterClassExW", uintptr(unsafe.Pointer(&wc)))
	pc := wndClass{proc: syscall.NewCallback(o.pickProc), inst: inst, name: utf16(pickClass), cursor: call(user32, "LoadCursorW", 0, 32515)}
	pc.size = uint32(unsafe.Sizeof(pc))
	call(user32, "RegisterClassExW", uintptr(unsafe.Pointer(&pc)))
	// Поверх всех, без кнопки на панели задач и без перехвата фокуса у игры.
	const exStyle = 0x8 | 0x80 | 0x80000 | 0x08000000
	h := call(user32, "CreateWindowExW", exStyle, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(utf16("Барыч"))),
		0x80000000, 0, 0, 10, 10, 0, 0, inst, 0)
	if h == 0 {
		logf("окошко поверх игры не создалось")
		ready <- false
		return
	}
	o.mu.Lock()
	o.hwnd = h
	o.mu.Unlock()
	o.taskbarMsg = uint32(call(user32, "RegisterWindowMessageW", uintptr(unsafe.Pointer(utf16("TaskbarCreated")))))
	o.app.mu.Lock()
	o.fresh, o.fats, o.seen = o.app.fresh, o.app.fats, o.app.alertSeq
	o.app.mu.Unlock()
	o.setup()
	call(user32, "SetTimer", h, 1, 500, 0)
	ready <- true
	var m msgT
	for int32(call(user32, "GetMessageW", uintptr(unsafe.Pointer(&m)), 0, 0, 0)) > 0 {
		call(user32, "TranslateMessage", uintptr(unsafe.Pointer(&m)))
		call(user32, "DispatchMessageW", uintptr(unsafe.Pointer(&m)))
	}
}

// parseKey понимает записи вроде «Alt+B», «Ctrl+Alt+B» и «F8».
func parseKey(s string) (mod, vk uintptr) {
	if rest, ok := strings.CutPrefix(s, "Ctrl+"); ok {
		mod, s = modCtrl, rest
	}
	if rest, ok := strings.CutPrefix(s, "Alt+"); ok {
		mod, s = mod|modAlt, rest
	}
	switch {
	case len(s) == 1:
		vk = uintptr(s[0])
	case strings.HasPrefix(s, "F"):
		n := uintptr(0)
		for _, c := range s[1:] {
			n = n*10 + uintptr(c-'0')
		}
		vk = 0x6F + n
	case s == "Insert":
		vk = 0x2D
	}
	return
}

// setup применяет настройки: клавишу, значок у часов, включено ли окошко.
func (o *overlayWin) setup() {
	o.app.mu.Lock()
	on, key, told := o.app.cfg.Overlay, o.app.cfg.OverlayKey, o.app.cfg.TrayTold
	o.app.mu.Unlock()
	call(user32, "UnregisterHotKey", o.hwnd, hkToggle)
	call(user32, "UnregisterHotKey", o.hwnd, hkPick)
	err := ""
	o.m.pick = ""
	if on {
		mod, vk := parseKey(key)
		if call(user32, "RegisterHotKey", o.hwnd, hkToggle, mod|modNoRepeat, vk) == 0 {
			err = "Клавишу " + key + " уже заняла другая программа, выбери другую"
			logf("%s", err)
		}
		if mod, vk = parseKey(pickKey(key)); call(user32, "RegisterHotKey", o.hwnd, hkPick, mod|modNoRepeat, vk) != 0 {
			o.m.pick = pickKey(key)
		} else {
			logf("сочетание %s занято, обводить вещи можно кнопкой в окошке", pickKey(key))
		}
	} else {
		o.hide()
		o.endPick()
	}
	o.m.key = key
	if on != o.on {
		o.on = on
		if on {
			o.tray(0, "")
			if !told {
				o.tray(1, "Барыч теперь живёт у часов. В игре нажми "+key+", и покажу лучшие лоты.")
				o.app.mu.Lock()
				o.app.cfg.TrayTold = true
				o.app.save()
				o.app.mu.Unlock()
			}
		} else {
			o.tray(2, "")
		}
	}
	o.mu.Lock()
	o.err = err
	o.mu.Unlock()
	if o.shown {
		o.put()
		o.paint(true)
	}
}

func (o *overlayWin) tray(op uintptr, info string) {
	n := notifyIcon{hwnd: o.hwnd, id: 1, flags: 1 | 2 | 4, msg: wmTray,
		icon: call(user32, "LoadIconW", call(kernel32, "GetModuleHandleW", 0), 1)}
	n.size = uint32(unsafe.Sizeof(n))
	copy(n.tip[:127], syscall.StringToUTF16("Барыч"))
	if info != "" {
		n.flags |= 0x10
		copy(n.info[:255], syscall.StringToUTF16(info))
		copy(n.title[:63], syscall.StringToUTF16("Барыч"))
		n.infoFlags = 0
	}
	call(shell32, "Shell_NotifyIconW", op, uintptr(unsafe.Pointer(&n)))
}

func (o *overlayWin) menu() {
	h := call(user32, "CreatePopupMenu")
	add := func(id uintptr, s string) {
		call(user32, "AppendMenuW", h, 0, id, uintptr(unsafe.Pointer(utf16(s))))
	}
	add(1, "Открыть страницу")
	add(2, "Окошко поверх игры ("+o.m.key+")")
	call(user32, "AppendMenuW", h, 0x800, 0, 0)
	add(3, "Выключить Барыча")
	var p point
	call(user32, "GetCursorPos", uintptr(unsafe.Pointer(&p)))
	call(user32, "SetForegroundWindow", o.hwnd) // иначе меню не закроется само
	id := call(user32, "TrackPopupMenu", h, 0x100|0x80|0x2, uintptr(p.x), uintptr(p.y), 0, o.hwnd, 0)
	call(user32, "DestroyMenu", h)
	switch id {
	case 1:
		o.page()
	case 2:
		o.toggle()
	case 3:
		o.app.stop("")
	}
}

func (o *overlayWin) toggle() {
	if o.shown {
		o.hide()
	} else {
		o.show()
	}
}

// pop показывает короткое сообщение на месте окошка. Фокус у игры не забирает.
func (o *overlayWin) pop(al alert) {
	o.place()
	o.app.mu.Lock()
	paint := o.app.cfg.Paint
	o.app.mu.Unlock()
	img, hits := drawAlert(al, paint, o.scale)
	stay := 12 * time.Second
	if al.Update != "" {
		stay = 30 * time.Second // тут есть что решать
	}
	o.hits, o.popped, o.popUntil = hits, al, time.Now().Add(stay)
	o.w, o.h = img.Rect.Dx(), img.Rect.Dy()
	o.keepOnScreen()
	o.push(img)
	call(user32, "ShowWindow", o.hwnd, 8)
	o.raise()
}

func (o *overlayWin) unpop() {
	if !o.popUntil.IsZero() {
		o.popUntil = time.Time{}
		call(user32, "ShowWindow", o.hwnd, 0)
	}
}

// news забирает новые важные сообщения и по очереди показывает их.
func (o *overlayWin) news() {
	o.app.mu.Lock()
	for _, al := range o.app.alerts {
		if al.Seq > o.seen {
			o.seen = al.Seq
			o.queue = append(o.queue, al)
		}
	}
	o.app.mu.Unlock()
	if len(o.queue) > 5 {
		o.queue = o.queue[len(o.queue)-5:]
	}
	if !o.on {
		o.queue = nil
	}
	if !o.popUntil.IsZero() {
		if time.Now().Before(o.popUntil) {
			o.raise()
			return
		}
		o.unpop()
	}
	if len(o.queue) == 0 || (o.shown && o.m.note != "") {
		return
	}
	al := o.queue[0]
	o.queue = o.queue[1:]
	if o.shown {
		if al.ID == "" {
			o.say(al.Head + ". " + al.Short)
		} else {
			o.say(al.Head + ": " + titleOf(al.ID, al.Name))
		}
		o.paint(true)
	} else {
		o.pop(al)
	}
}

// place выбирает монитор, где сейчас игра, и место на нём.
func (o *overlayWin) place() {
	mon := call(user32, "MonitorFromWindow", call(user32, "GetForegroundWindow"), 1)
	mi := monitorInfo{}
	mi.size = uint32(unsafe.Sizeof(mi))
	call(user32, "GetMonitorInfoW", mon, uintptr(unsafe.Pointer(&mi)))
	o.mon = mi.monitor
	var dx, dy uint32
	o.dpi = 1
	if shcore.NewProc("GetDpiForMonitor").Find() == nil {
		call(shcore, "GetDpiForMonitor", mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
		if dx >= 96 {
			o.dpi = float64(dx) / 96
		}
	}
	o.put()
}

// put ставит окошко на его место с учётом размера.
func (o *overlayWin) put() {
	o.app.mu.Lock()
	x, y, moved := o.app.cfg.OverlayX, o.app.cfg.OverlayY, o.app.cfg.OverlayMoved
	o.scale = o.dpi * float64(o.app.cfg.OverlayZoom) / 100
	o.app.mu.Unlock()
	if !moved {
		x, y = overSpot(int(o.mon.r-o.mon.l), o.scale)
	}
	o.x, o.y = o.mon.l+int32(x), o.mon.t+int32(y)
}

func (o *overlayWin) show() {
	if !o.popUntil.IsZero() {
		// Сообщение могло закрыть собой деньги: убираем и ждём, пока экран обновится.
		o.unpop()
		call(dwmapi, "DwmFlush")
		time.Sleep(60 * time.Millisecond)
	}
	o.place()
	o.scanMoney() // пока окошко ещё не закрыло собой инвентарь
	o.appear()
}

// appear рисует окошко на экране, больше ничего.
func (o *overlayWin) appear() {
	o.shown, o.m.top, o.m.copied, o.m.note = true, 0, false, ""
	if o.m.sel != o.m.pin.Key || time.Since(o.m.pinAt) > 10*time.Minute {
		o.m.sel = "" // а свежий выбор оставляем: человек сходил купить и вернулся
	}
	o.paint(true)
	call(user32, "ShowWindow", o.hwnd, 8)
	o.raise()
	mod, _ := parseKey(o.m.key)
	if mod == 0 {
		mod = modAlt
	}
	call(user32, "RegisterHotKey", o.hwnd, hkUp, mod, 0x26)
	call(user32, "RegisterHotKey", o.hwnd, hkDown, mod, 0x28)
}

func (o *overlayWin) hide() {
	if !o.shown {
		return
	}
	o.shown = false
	call(user32, "UnregisterHotKey", o.hwnd, hkUp)
	call(user32, "UnregisterHotKey", o.hwnd, hkDown)
	call(user32, "ShowWindow", o.hwnd, 0)
}

// raise возвращает окошко наверх, не забирая фокус у игры.
func (o *overlayWin) raise() {
	call(user32, "SetWindowPos", o.hwnd, ^uintptr(0), 0, 0, 0, 0, 0x1|0x2|0x10|0x200)
}

func (o *overlayWin) say(s string) { o.m.note, o.noteAt = s, time.Now() }

// paint перерисовывает окошко, если есть что нового.
func (o *overlayWin) paint(force bool) {
	o.app.mu.Lock()
	ver := o.app.version
	o.app.mu.Unlock()
	if !force && ver == o.version && time.Since(o.drawn) < 20*time.Second {
		return
	}
	if force || ver != o.version || len(o.m.st.Config) == 0 {
		o.m.st = o.app.view()
	}
	o.version, o.drawn = ver, time.Now()
	o.m.room = float64(o.mon.b-o.mon.t) * overPart / o.scale
	img, hits := drawOverlay(&o.m, o.scale)
	o.hits = hits
	o.w, o.h = img.Rect.Dx(), img.Rect.Dy()
	o.keepOnScreen()
	o.push(img)
}

func (o *overlayWin) keepOnScreen() {
	o.x = max(min(o.x, o.mon.r-int32(o.w)), o.mon.l)
	o.y = max(min(o.y, o.mon.b-int32(o.h)), o.mon.t)
}

func (o *overlayWin) push(img *image.RGBA) {
	screen := call(user32, "GetDC", 0)
	dc := call(gdi32, "CreateCompatibleDC", screen)
	bi := bitmapInfo{width: int32(o.w), height: -int32(o.h), planes: 1, bits: 32}
	bi.size = 40
	var bits unsafe.Pointer
	bmp := call(gdi32, "CreateDIBSection", dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp != 0 && bits != nil {
		dst := unsafe.Slice((*byte)(bits), o.w*o.h*4)
		for i := 0; i+3 < len(img.Pix) && i+3 < len(dst); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]
		}
		old := call(gdi32, "SelectObject", dc, bmp)
		pos, size, src := point{o.x, o.y}, point{int32(o.w), int32(o.h)}, point{}
		blend := [4]byte{0, 0, 255, 1}
		call(user32, "UpdateLayeredWindow", o.hwnd, screen, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&size)),
			dc, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), 2)
		call(gdi32, "SelectObject", dc, old)
		call(gdi32, "DeleteObject", bmp)
	}
	call(gdi32, "DeleteDC", dc)
	call(user32, "ReleaseDC", 0, screen)
}

func (o *overlayWin) copyName(name string) bool {
	if call(user32, "OpenClipboard", o.hwnd) == 0 {
		return false
	}
	defer call(user32, "CloseClipboard")
	u := syscall.StringToUTF16(name)
	mem := call(kernel32, "GlobalAlloc", 2, uintptr(len(u)*2))
	p := call(kernel32, "GlobalLock", mem)
	if p == 0 {
		return false
	}
	call(kernel32, "RtlMoveMemory", p, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)*2))
	call(kernel32, "GlobalUnlock", mem)
	call(user32, "EmptyClipboard")
	return call(user32, "SetClipboardData", 13, mem) != 0
}

func (o *overlayWin) find(lp uintptr) *hit {
	p := image.Pt(int(int16(lp)), int(int16(lp>>16)))
	for i := len(o.hits) - 1; i >= 0; i-- { // кнопки лежат поверх строк
		if p.In(o.hits[i].r) {
			return &o.hits[i]
		}
	}
	return nil
}

func (o *overlayWin) act(h hit) {
	switch h.action {
	case "pop-hide":
		o.unpop()
		return
	case "pop-update":
		o.unpop()
		o.app.update()
		o.queue = append(o.queue, alert{Head: "Обновляюсь", Short: "Скачаю новую версию и перезапущусь сам"})
		return
	case "pop-open":
		if o.popped.Update != "" {
			o.unpop()
			o.page() // что нового, целиком написано на странице
			return
		}
		o.m.tab = tabBuy
		if o.popped.N > 0 {
			o.m.tab = tabSell
		}
		o.show()
		if o.popped.Key != "" {
			o.act(hit{action: "pick", arg: o.popped.Key})
		}
		return
	case "hide":
		o.hide()
		return
	case "tab-buy":
		o.m.tab, o.m.skip = tabBuy, 0
	case "tab-sharp":
		o.m.tab, o.m.skip = tabSharp, 0
	case "tab-farm":
		o.m.tab, o.m.skip = tabFarm, 0
	case "farm-hide":
		o.app.hideFarm(true)
	case "tab-sell":
		o.m.tab, o.m.skip = tabSell, 0
	case "tab-worth":
		o.m.tab, o.m.skip = tabWorth, 0
	case "pick-area":
		o.pickArea()
		return
	case "page":
		o.page()
	case "smaller", "bigger":
		step := 10
		if h.action == "smaller" {
			step = -10
		}
		o.app.mu.Lock()
		c := o.app.cfg
		c.OverlayZoom += step
		c.clamp()
		zoom := c.OverlayZoom
		o.app.bump()
		o.app.mu.Unlock()
		// Кнопка остаётся под курсором, чтобы можно было нажать несколько раз подряд.
		x, y, was := o.x, o.y, o.scale
		o.put()
		mid := h.r.Min.Add(h.r.Max).Div(2)
		o.x = x + int32(float64(mid.X)*(1-o.scale/was))
		o.y = y + int32(float64(mid.Y)*(1-o.scale/was))
		o.app.mu.Lock()
		if c.OverlayMoved {
			c.OverlayX, c.OverlayY = int(o.x-o.mon.l), int(o.y-o.mon.t)
		}
		o.app.save()
		o.app.mu.Unlock()
		o.say("Размер окошка " + itoa(int64(zoom)) + "%")
	case "pick":
		for _, d := range o.m.buyable() {
			if d.Key == h.arg {
				o.m.choose(d)
				o.m.copied = o.copyName(d.title())
				break
			}
		}
	case "copy":
		if o.copyName(h.arg) {
			o.say("Скопировано: " + h.arg)
		}
	case "buy":
		if _, err := o.app.buy(h.arg); err != nil {
			o.say(err.Error())
		} else {
			o.say("Записал в покупки. Продашь, отметь на странице")
			o.m.sel, o.m.copied = "", false
		}
	case "ban":
		for _, d := range o.m.buyable() {
			if d.Key == h.arg && o.app.ban(d.ID, true) == nil {
				o.say("Больше не показываю: " + nameOf(d.ID))
				break
			}
		}
		o.m.sel, o.m.copied = "", false
	case "drop":
		o.app.mu.Lock()
		o.app.hidden[h.arg] = true
		o.app.bump()
		o.app.mu.Unlock()
		o.m.sel, o.m.copied = "", false
	}
	o.paint(true)
}

func (o *overlayWin) step(n int) {
	if !o.shown {
		return
	}
	if d := o.m.move(n); d != nil {
		o.m.copied = o.copyName(d.title())
	}
	o.paint(true)
}

// grab снимает кусок экрана. Это такой же снимок, как по Print Screen;
// он живёт только в памяти, пока на нём ищут цифры.
func grab(x, y, w, h int) *image.RGBA {
	if w <= 0 || h <= 0 {
		return nil
	}
	screen := call(user32, "GetDC", 0)
	defer call(user32, "ReleaseDC", 0, screen)
	dc := call(gdi32, "CreateCompatibleDC", screen)
	defer call(gdi32, "DeleteDC", dc)
	bi := bitmapInfo{width: int32(w), height: -int32(h), planes: 1, bits: 32}
	bi.size = 40
	var bits unsafe.Pointer
	bmp := call(gdi32, "CreateDIBSection", dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return nil
	}
	defer call(gdi32, "DeleteObject", bmp)
	old := call(gdi32, "SelectObject", dc, bmp)
	ok := call(gdi32, "BitBlt", dc, 0, 0, uintptr(w), uintptr(h), screen, uintptr(x), uintptr(y), 0x00CC0020)
	call(gdi32, "GdiFlush")
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	src := unsafe.Slice((*byte)(bits), w*h*4)
	for i := 0; i+3 < len(src); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	call(gdi32, "SelectObject", dc, old)
	if ok == 0 {
		return nil
	}
	return img
}

func (o *overlayWin) wantMoney() bool {
	o.app.mu.Lock()
	defer o.app.mu.Unlock()
	return o.on && o.app.cfg.ReadMoney && !o.app.market.Demo()
}

func className(h uintptr) string {
	var b [256]uint16
	call(user32, "GetClassNameW", h, uintptr(unsafe.Pointer(&b[0])), 256)
	return syscall.UTF16ToString(b[:])
}

// scanMoney смотрит на весь монитор. Делается только по нажатию клавиши.
func (o *overlayWin) scanMoney() {
	if o.scanning || !o.wantMoney() {
		return
	}
	mon := o.mon
	img := grab(int(mon.l), int(mon.t), int(mon.r-mon.l), int(mon.b-mon.t))
	if img == nil {
		return
	}
	o.scanning = true
	game := call(user32, "GetForegroundWindow")
	now := time.Now()
	go func() {
		r := moneyRead{full: true, mon: mon, game: game}
		var bad image.Rectangle // что вижу, но не разобрал
		page, ok := readLots(img)
		if !ok || (len(page.Lots) == 0 && page.Money < 0) {
			r.sum, r.at, r.saw = readMoney(img)
		}
		if r.saw == sawBlurry {
			bad = r.at.Inset(-r.at.Dy())
		} else if r.saw == sawNothing && ok {
			r.page, r.taken, r.sum = &page, now, page.Money
			r.at = page.Table
			if len(page.Lots) < page.Rows {
				bad = page.Area
			}
		}
		if !bad.Empty() {
			var b bytes.Buffer
			if png.Encode(&b, img.SubImage(bad.Intersect(img.Rect))) == nil {
				r.pic = b.Bytes()
			}
		}
		o.money <- r
	}()
}

// windowAt это окно верхнего уровня, которое видно в этой точке экрана.
func windowAt(x, y int) uintptr {
	h := call(user32, "WindowFromPoint", uintptr(uint32(int32(x)))|uintptr(uint32(int32(y)))<<32)
	if h == 0 {
		return 0
	}
	return call(user32, "GetAncestor", h, 2)
}

// findGame ищет окно игры и монитор, где оно открыто. front значит, что
// человек сейчас в ней; иначе её ещё может быть видно рядом с другим окном.
func (o *overlayWin) findGame() (mon rect, front, ok bool) {
	h := call(user32, "GetForegroundWindow")
	front = h != 0 && h == o.game
	if h != 0 && !front {
		o.app.mu.Lock()
		class := o.app.cfg.GameClass
		o.app.mu.Unlock()
		if class != "" && className(h) == class {
			o.game, front = h, true
		}
	}
	if o.game == 0 || call(user32, "IsWindowVisible", o.game) == 0 {
		return
	}
	mi := monitorInfo{}
	mi.size = uint32(unsafe.Sizeof(mi))
	call(user32, "GetMonitorInfoW", call(user32, "MonitorFromWindow", o.game, 1), uintptr(unsafe.Pointer(&mi)))
	return mi.monitor, front, true
}

// peek поглядывает на те места, где в прошлый раз были деньги и список лотов,
// и только пока открыта игра. Кусочки маленькие, игре не мешают.
func (o *overlayWin) peek() {
	if o.busy || time.Since(o.look) < time.Second || !o.wantMoney() {
		return
	}
	o.look = time.Now()
	mon, front, ok := o.findGame()
	if !ok {
		return
	}
	o.app.mu.Lock()
	cash, list := o.app.cfg.MoneyAt, o.app.cfg.LotsAt
	o.app.mu.Unlock()
	known := func(at [6]int) bool {
		return at[2] > 0 && at[4] == int(mon.r-mon.l) && at[5] == int(mon.b-mon.t)
	}
	lots := !o.turn && known(list) && o.writing < 2
	o.turn = lots
	at := list
	if !lots {
		if at = cash; !known(at) {
			return // ещё не знаем, куда смотреть
		}
	}
	area := image.Rect(at[0], at[1], at[0]+at[2], at[1]+at[3])
	if !lots {
		h := at[3]
		area = image.Rect(at[0]-2*h, at[1]-2*h, at[0]+at[2]+9*h, at[1]+3*h)
	}
	area = area.Intersect(image.Rect(0, 0, at[4], at[5]))
	if mid := area.Min.Add(area.Size().Div(2)); !front && windowAt(int(mon.l)+mid.X, int(mon.t)+mid.Y) != o.game {
		return // игру закрыло другое окно
	}
	img := grab(int(mon.l)+area.Min.X, int(mon.t)+area.Min.Y, area.Dx(), area.Dy())
	if img == nil {
		return
	}
	o.busy = true
	r := moneyRead{mon: mon, game: o.game, taken: time.Now()}
	go func() {
		if !lots {
			r.sum, r.at, r.saw = readMoney(img)
			r.at = r.at.Add(area.Min)
		} else if page, ok := readLots(img); ok {
			page.Lots = o.app.unseen(page.Lots, r.taken)
			r.page, r.sum = &page, page.Money
		}
		o.money <- r
	}()
}

// takeMoney разбирает, что удалось увидеть.
func (o *overlayWin) takeMoney() {
	var r moneyRead
	select {
	case r = <-o.money:
	default:
		return
	}
	// Подглядывание и снимок по клавише идут отдельно: одно другому не мешает.
	if r.full {
		o.scanning = false
	} else {
		o.busy = false
	}
	if r.page != nil {
		if r.full {
			o.takeLots(r)
		} else {
			o.moreLots(r)
		}
		return
	}
	switch r.saw {
	case sawNothing:
		if !o.turn {
			o.last = -1
		}
		return
	case sawBlurry:
		if r.full {
			logf("деньги на экране вижу, цифры не разобрал")
			o.app.mu.Lock()
			o.app.blurry, o.app.blurryAt, o.app.blurryLots = r.pic, time.Now().UnixMilli(), 0
			o.app.bump()
			o.app.mu.Unlock()
			o.say("Цифры не разобрал, загляни на страницу")
			o.paint(true)
		}
		return
	}
	o.game = r.game
	o.app.mu.Lock()
	o.app.cfg.MoneyAt = [6]int{r.at.Min.X, r.at.Min.Y, r.at.Dx(), r.at.Dy(), int(r.mon.r - r.mon.l), int(r.mon.b - r.mon.t)}
	o.app.mu.Unlock()
	if r.full {
		o.know(r)
	}
	sure := r.full || r.sum == o.last
	o.last = r.sum
	if sure && o.app.seeMoney(r.sum) && o.shown {
		o.say("Вижу твои деньги: " + num(r.sum))
		o.paint(true)
	}
}

// know запоминает окно игры, чтобы узнать его в следующий раз: это то окно,
// где нашлась строка с деньгами или список лотов.
func (o *overlayWin) know(r moneyRead) {
	at := r.at.Min.Add(r.at.Size().Div(2))
	game := windowAt(int(r.mon.l)+at.X, int(r.mon.t)+at.Y)
	if game == 0 || game == o.hwnd {
		game = r.game
	}
	o.game = game
	o.app.mu.Lock()
	o.app.cfg.GameClass = className(game)
	o.app.save()
	o.app.mu.Unlock()
}

// takeLots разбирает страницу «Мои лоты».
func (o *overlayWin) takeLots(r moneyRead) {
	p := r.page
	logf("мои лоты: вижу %d, разобрал %d", p.Rows, len(p.Lots))
	o.app.mu.Lock()
	o.app.cfg.LotsAt = [6]int{r.at.Min.X, r.at.Min.Y, r.at.Dx(), r.at.Dy(), int(r.mon.r - r.mon.l), int(r.mon.b - r.mon.t)}
	o.app.mu.Unlock()
	o.know(r)
	if r.sum >= 0 {
		o.app.seeMoney(r.sum)
	}
	o.app.mu.Lock()
	o.app.blurry, o.app.blurryAt, o.app.blurryLots = nil, 0, 0
	if r.pic != nil {
		o.app.blurry, o.app.blurryAt, o.app.blurryLots = r.pic, time.Now().UnixMilli(), p.Rows-len(p.Lots)
	}
	o.app.bump()
	o.app.mu.Unlock()
	if len(p.Lots) == 0 {
		o.say("Лоты вижу, но не разобрал, загляни на страницу")
		o.paint(true)
		return
	}
	o.m.tab = tabSell
	o.say("Вижу твои лоты: " + itoa(int64(len(p.Lots))) + ", сверяю с аукционом")
	o.paint(true)
	o.write(r)
}

// moreLots дописывает лоты, которые показались, пока список листают.
func (o *overlayWin) moreLots(r moneyRead) {
	if r.sum >= 0 && r.sum == o.bill {
		o.app.seeMoney(r.sum)
	}
	o.bill = r.sum
	if len(r.page.Lots) > 0 {
		o.write(r)
	}
}

// write сверяет прочитанное с аукционом и записывает. Аукцион отвечает не
// сразу, поэтому окошко его не ждёт.
func (o *overlayWin) write(r moneyRead) {
	p := r.page
	o.writing++
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), time.Minute)
		defer stop()
		all, fresh, err := o.app.seeLots(ctx, *p, r.taken)
		o.app.mu.Lock()
		total := len(o.app.listed(""))
		o.app.mu.Unlock()
		s := ""
		if fresh > 0 {
			s = "Записал " + itoa(int64(fresh)) + ", всего " + itoa(int64(total))
		} else if r.full {
			s = "Все эти лоты уже записаны"
		}
		if n := p.Rows - all; r.full && n > 0 {
			s += ", не разобрал " + itoa(int64(n))
		} else if r.full {
			s += ". Листай, допишу"
		}
		if err != nil {
			logf("мои лоты: %v", err)
			if r.full && all == 0 {
				s = "Не вышло записать лоты: " + err.Error()
			}
		}
		o.tell <- s
	}()
}

var winmm = syscall.NewLazyDLL("winmm.dll")

// playWAV играет звук из памяти, не дожидаясь конца. b должен жить, пока он звучит.
func playWAV(b []byte) {
	call(winmm, "PlaySoundW", uintptr(unsafe.Pointer(&b[0])), 0, 0x1|0x2|0x4)
}

func (o *overlayWin) tick() {
	o.alive.Store(time.Now().UnixMilli())
	if o.pick != nil {
		if time.Now().After(o.pick.until) {
			o.cancelPick()
		}
		return // пока обводят, экран не трогаем
	}
	o.takeMoney()
	o.peek()
	select {
	case s := <-o.tell:
		o.writing--
		if s != "" && o.shown {
			o.say(s)
			o.paint(true)
		} else if s != "" {
			o.queue = append(o.queue, alert{Head: "Твои лоты", Short: s})
		}
	default:
	}
	o.app.mu.Lock()
	fresh, tabs, sound := o.app.fresh, len(o.app.subs), o.app.cfg.Sound
	fats, name := o.app.fats, o.app.cfg.FatSound
	o.app.mu.Unlock()
	// О жирном лоте звучим сами, даже если вкладка открыта: из игры её может быть не слышно.
	if fats != o.fats {
		if sound && o.on {
			playWAV(fatSound(name))
			o.beeped = time.Now()
		}
		o.fats = fats
	}
	// Вкладка пищит сама. Если её нет, пищим мы.
	if fresh != o.fresh && o.on {
		if tabs == 0 && sound && time.Since(o.beeped) > 15*time.Second {
			o.beeped = time.Now()
			call(user32, "MessageBeep", 0x40)
		}
		o.fresh = fresh
	}
	o.news()
	if !o.shown {
		return
	}
	force := false
	if o.m.note != "" && time.Since(o.noteAt) > 4*time.Second {
		o.m.note, force = "", true
	}
	if !o.drag {
		// Чаще раза в полторы секунды перерисовывать незачем.
		if force || time.Since(o.drawn) > 1500*time.Millisecond {
			o.paint(force)
		}
		o.raise()
	}
}

func (o *overlayWin) proc(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case wmHotkey:
		switch wp {
		case hkToggle:
			o.toggle()
		case hkUp:
			o.step(-1)
		case hkDown:
			o.step(1)
		case hkPick:
			o.pickArea()
		case hkEsc:
			o.cancelPick()
		}
		return 0
	case wmTimer:
		o.tick()
		return 0
	case wmMouseActivate:
		return 3 // клик по окошку не сворачивает игру и не забирает у неё фокус
	case wmLButtonDown:
		call(user32, "SetCapture", hwnd)
		if h := o.find(lp); h != nil {
			o.press = h.action + h.arg
			if h.action == "drag" {
				o.drag = true
				o.grab = point{int32(int16(lp)), int32(int16(lp >> 16))}
			}
		}
		return 0
	case wmMouseMove:
		if o.drag {
			var p point
			call(user32, "GetCursorPos", uintptr(unsafe.Pointer(&p)))
			o.x, o.y = p.x-o.grab.x, p.y-o.grab.y
			o.keepOnScreen()
			call(user32, "SetWindowPos", hwnd, 0, uintptr(o.x), uintptr(o.y), 0, 0, 0x1|0x4|0x10)
		}
		return 0
	case wmLButtonUp:
		press := o.press
		drag := o.drag
		o.press, o.drag = "", false
		call(user32, "ReleaseCapture")
		if drag {
			o.app.mu.Lock()
			c := o.app.cfg
			c.OverlayX, c.OverlayY, c.OverlayMoved = int(o.x-o.mon.l), int(o.y-o.mon.t), true
			o.app.save()
			o.app.mu.Unlock()
		} else if h := o.find(lp); h != nil && h.action+h.arg == press {
			o.act(*h)
		}
		return 0
	case wmCaptureLost:
		o.drag = false
		return 0
	case wmMouseWheel:
		if int16(wp>>16) > 0 {
			o.step(-1)
		} else {
			o.step(1)
		}
		return 0
	case wmTray:
		switch uint32(lp) & 0xffff {
		case wmLButtonUp:
			o.page()
		case wmRButtonUp:
			o.menu()
		}
		return 0
	case wmReload:
		o.setup()
		return 0
	case wmDpiChanged, wmDisplayChange:
		if o.shown {
			o.hide()
			o.show()
		}
		return 0
	case wmEndSession:
		if wp != 0 {
			o.app.saveAll() // компьютер выключают, другого случая не будет
		}
		return 0
	case wmClose:
		o.hide()
		o.endPick()
		if o.on {
			o.tray(2, "")
		}
		call(user32, "UnregisterHotKey", hwnd, hkToggle)
		call(user32, "UnregisterHotKey", hwnd, hkPick)
		call(user32, "DestroyWindow", hwnd)
		return 0
	case wmDestroy:
		call(user32, "PostQuitMessage", 0)
		return 0
	case o.taskbarMsg:
		if o.on && o.taskbarMsg != 0 {
			o.tray(0, "") // проводник перезапустился, значок надо вернуть
		}
		return 0
	}
	return call(user32, "DefWindowProcW", hwnd, msg, wp, lp)
}
