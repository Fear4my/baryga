package main

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Окошко поверх игры. Здесь только то, что на нём нарисовано; как оно
// появляется поверх других окон, написано в overlay_windows.go.

type theme struct{ wall, deep, pick, line, text, dim, lime, ink, inkdim, paper, cash, bad color.RGBA }

var themes = map[string]theme{
	"green":    {rgb("#1c4744"), rgb("#133432"), rgb("#2d625c"), rgb("#346860"), rgb("#edf2ea"), rgb("#a9c8be"), rgb("#d3dcd2"), rgb("#142b2a"), rgb("#4b625d"), rgb("#eef1ec"), rgb("#ffd24a"), rgb("#ff9d85")},
	"blue":     {rgb("#24476a"), rgb("#19344f"), rgb("#36628d"), rgb("#40698f"), rgb("#edf2ea"), rgb("#b3cbe2"), rgb("#d4dbe0"), rgb("#15273a"), rgb("#4c5e70"), rgb("#eef1ec"), rgb("#ffd24a"), rgb("#ff9d85")},
	"pink":     {rgb("#863f64"), rgb("#672c4b"), rgb("#a65880"), rgb("#ab6488"), rgb("#fbf3f6"), rgb("#f0c9dc"), rgb("#eedde4"), rgb("#3d1a2c"), rgb("#75505f"), rgb("#f8eff3"), rgb("#ffd24a"), rgb("#ffc2b3")},
	"black":    {rgb("#000000"), rgb("#141414"), rgb("#2b2b2b"), rgb("#333333"), rgb("#f2f2f2"), rgb("#a8a8a8"), rgb("#1c1c1c"), rgb("#f2f2f2"), rgb("#a8a8a8"), rgb("#141414"), rgb("#ffd24a"), rgb("#ff9d85")},
	"graphite": {rgb("#363b40"), rgb("#272b2f"), rgb("#4d555c"), rgb("#555d64"), rgb("#edf2ea"), rgb("#bcc5cb"), rgb("#d5d8da"), rgb("#1f2326"), rgb("#565e64"), rgb("#eef1ec"), rgb("#ffd24a"), rgb("#ff9d85")},
}

var rankColors = map[string]color.RGBA{"default": rgb("#aebbb4"), "newbie": rgb("#76c663"), "stalker": rgb("#5fa9ef"),
	"veteran": rgb("#cf78e6"), "master": rgb("#ef6262"), "legend": rgb("#f6c945")}

func rankOf(id string, q int) color.RGBA {
	if c, ok := rankColors[rankName(id, q)]; ok {
		return c
	}
	return rankColors["default"]
}

type overlayModel struct {
	st     stateView
	key    string // клавиша, которой окошко вызывают
	pick   string // сочетание, которым обводят вещи; пусто, если оно занято
	tab    int    // какая вкладка открыта
	sel    string // выбранный лот
	top    int    // с какой строки показываем
	skip   int    // сколько строк пролистали в «Фарме» и «Продать»
	copied bool
	note   string // короткое сообщение внизу
	pin    Deal   // лот, который человек выбрал сам
	pinAt  time.Time
	lost   bool    // этого лота в списке уже нет
	room   float64 // сколько места по высоте; 0, если сколько угодно
}

// choose запоминает лот, который человек выбрал сам. Такой лот не подменяем
// другим, даже если он пропал из списка: скорее всего, его только что купили в
// игре и сейчас нажмут «Купил».
func (m *overlayModel) choose(d Deal) {
	m.sel, m.copied, m.pin, m.pinAt = d.Key, false, d, time.Now()
}

const (
	tabBuy = iota
	tabSharp
	tabFarm
	tabSell
	tabWorth
)

// overlayer это окошко, каким его видит остальная программа.
type overlayer interface {
	reload()         // настройки поменялись
	problem() string // например, клавиша занята
	close()
}

// Клавиши на выбор. Для своих сочетаний список можно дополнить.
var overlayKeys = []string{"Alt+B", "Alt+Q", "Alt+Z", "F6", "F7", "F8", "F9", "F10", "Insert"}

// pickKey это сочетание, которым обводят вещи: та же клавиша, но вместе с Ctrl.
// Ctrl+Insert в Windows занято, это «копировать», поэтому к нему добавлен Alt.
func pickKey(key string) string {
	if key == "Insert" {
		key = "Alt+" + key
	}
	return "Ctrl+" + key
}

type hit struct {
	r           image.Rectangle
	action, arg string
}

const (
	overW    = 430
	overRows = 6
	rowH     = 56.0

	overPart = .42 // какую часть экрана по высоте окошку можно занять
)

// fit говорит, сколько строк поместится, если остальное занимает fixed.
func (m *overlayModel) fit(fixed float64, most int) int {
	if m.room <= 0 {
		return most
	}
	return min(max(int((m.room-fixed)/rowH), 2), most)
}

// overSpot это место окошка, пока его никуда не перетащили: справа у верхнего края.
func overSpot(width int, scale float64) (x, y int) {
	return width - int((overW+24)*scale), int(12 * scale)
}

// buyable это лоты по карману: сначала жирные, потом лучшие из остальных, а в
// конце те, где прибыль меньше, чем просили.
func (m *overlayModel) buyable() []Deal {
	var fat, rest []Deal
	list := slices.Concat(m.st.Deals, m.st.Small)
	if m.tab == tabSharp {
		list = m.st.Sharps
	}
	for _, d := range list {
		switch {
		case d.Afford && d.Fat:
			fat = append(fat, d)
		case d.Afford:
			rest = append(rest, d)
		}
	}
	list = append(fat, rest...)
	m.lost = m.sel != "" && m.sel == m.pin.Key && (m.pin.To > 0) == (m.tab == tabSharp) && m.index(list) < 0 &&
		!slices.ContainsFunc(m.st.Wallet.Hold, func(p holding) bool { return p.DealKey == m.sel })
	if m.lost {
		list = append([]Deal{m.pin}, list...)
	}
	return list
}

// farming это то, что сейчас выгоднее всего фармить и лутать.
func (m *overlayModel) farming() (out []farmTip) {
	for _, f := range m.st.FarmAll {
		out = append(out, farmTip{farmPrice: f})
	}
	for _, f := range m.st.Stash {
		out = append(out, farmTip{farmPrice: f, Stash: true})
	}
	slices.SortStableFunc(out, func(a, b farmTip) int { return cmp.Compare(b.Percent, a.Percent) })
	return
}

// page отрезает от списка то, что помещается в окошко, начиная со skip.
func page[T any](list []T, skip *int, most int) ([]T, int) {
	*skip = min(max(*skip, 0), max(len(list)-most, 0))
	list = list[*skip:]
	if len(list) > most {
		return list[:most], len(list) - most
	}
	return list, 0
}

// selling это то, что лежит на продажу: сначала ещё не выставленное, потом
// лоты, которые кто-то перебил, потом остальные.
func (m *overlayModel) selling() []holding {
	hold := slices.Clone(m.st.Wallet.Hold)
	rank := func(p holding) int {
		switch {
		case p.List == 0:
			return 0
		case p.Cheaper > 0:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(hold, func(a, b holding) int { return rank(a) - rank(b) })
	return hold
}

func (m *overlayModel) index(ds []Deal) int {
	for i, d := range ds {
		if d.Key == m.sel {
			return i
		}
	}
	return -1
}

// move листает лоты клавишами. Возвращает выбранный.
func (m *overlayModel) move(step int) *Deal {
	ds := m.buyable()
	if m.tab == tabSell || m.tab == tabFarm || m.tab == tabWorth {
		m.skip += step
		return nil
	}
	if len(ds) == 0 {
		return nil
	}
	i := m.index(ds)
	if i < 0 {
		i = 0
	} else {
		i = min(max(i+step, 0), len(ds)-1)
	}
	m.choose(ds[i])
	return &ds[i]
}

func num(n int64) string { return strings.TrimSuffix(money(n), "\u00a0₽") }

func short(n int64) string {
	a := math.Abs(float64(n))
	f := func(v float64, d int) string {
		s := strconv.FormatFloat(v, 'f', d, 64)
		if strings.Contains(s, ".") {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
		return strings.Replace(s, ".", ",", 1)
	}
	switch {
	case a >= 1e9:
		return f(float64(n)/1e9, 2) + "\u00a0млрд"
	case a >= 1e7:
		return f(float64(n)/1e6, 1) + "\u00a0млн"
	case a >= 1e6:
		return f(float64(n)/1e6, 2) + "\u00a0млн"
	}
	return num(n)
}

func subLine(id string, q, p, amount int) string {
	it := itemByID[id]
	v := Variant{Q: -1, P: int16(p)}
	if it != nil && graded(id) {
		v.Q = int16(q)
	}
	s := v.label()
	if amount > 1 {
		if s != "" {
			s += ", "
		}
		s += num(int64(amount)) + " шт."
	}
	return s
}

func nameOf(id string) string {
	if it := itemByID[id]; it != nil {
		return it.Name
	}
	return strings.TrimPrefix(id, newID)
}

func upFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// drawOverlay рисует окошко целиком и говорит, где какие кнопки.
func drawOverlay(m *overlayModel, scale float64) (*image.RGBA, []hit) {
	t, ok := themes[fmt.Sprint(m.st.Config["paint"])]
	if !ok {
		t = themes["green"]
	}
	const head, foot, detail = 54.0, 36.0, 158.0
	const pickH = 46.0 // кнопка «Обвести вещи»
	tabs := 44.0
	tip := farmLine(m.st.FarmUp)
	if tip != "" {
		tabs += 32
	}
	ds := m.buyable()
	idx := m.index(ds)
	if idx < 0 && len(ds) > 0 {
		idx, m.sel = 0, ds[0].Key
	}
	// Выбранная строка всегда на виду.
	rows := m.fit(head+tabs+foot+detail, overRows)
	m.top = min(max(m.top, idx-rows+1, 0), max(idx, 0), max(len(ds)-rows, 0))
	shown := ds[min(m.top, len(ds)):]
	if len(shown) > rows {
		shown = shown[:rows]
	}
	hold, farm := m.selling(), m.farming()
	most := m.fit(head+tabs+foot+32, overRows+2)
	more := 0 // сколько строк осталось ниже
	if m.tab == tabSell {
		hold, more = page(hold, &m.skip, most)
	} else if m.tab == tabFarm {
		farm, more = page(farm, &m.skip, most)
	}
	var worth []worthItem
	if m.tab == tabWorth && m.st.Worth != nil {
		worth, more = page(m.st.Worth.Items, &m.skip, m.fit(head+tabs+foot+32+pickH, overRows+2))
	}

	h := head + tabs + foot
	switch {
	case m.tab == tabWorth:
		h += pickH + math.Max(rowH*float64(len(worth)), 96) + 6
		if more > 0 {
			h += 26
		}
	case m.tab == tabSell:
		h += math.Max(rowH*float64(len(hold)), 96) + 6
		if more > 0 {
			h += 26
		}
	case m.tab == tabFarm:
		h += math.Max(rowH*float64(len(farm)), 96) + 6
		if more > 0 {
			h += 26
		}
	case len(ds) == 0:
		h += 120
	default:
		h += rowH*float64(len(shown)) + detail
	}
	c := newCanvas(overW, int(h), scale)
	var hits []hit
	zone := func(x, y, w, h float64, action, arg string) {
		hits = append(hits, hit{image.Rect(int(x*scale), int(y*scale), int((x+w)*scale), int((y+h)*scale)), action, arg})
	}

	edge := t.deep
	if t.wall == rgb("#000000") {
		edge = t.line // чёрное на чёрном не видно, поэтому край светлее
	}
	c.box(0, 0, overW, h, 9, edge)
	c.box(1, 1, overW-2, h-2, 8, t.wall)

	// Шапка: побелка с филёнкой, как на странице.
	c.box(1, 1, overW-2, head-1, 8, t.lime)
	c.box(1, head-12, overW-2, 12, 0, t.lime)
	c.box(1, head-8, overW-2, 2, 0, t.wall)
	c.text(16, 34, "Барыч", "tight", 27, t.ink)
	if m.st.Demo {
		c.text(94, 33, "демо, цены выдуманы", "text", 14, t.inkdim)
	}
	x := float64(overW - 110)
	if m.st.Wallet.Known {
		w := c.right(x, 33, num(m.st.Wallet.Balance), "tight", 25, t.ink)
		if !m.st.Demo {
			c.right(x-w-9, 32, "в кармане", "text", 14, t.inkdim)
		}
	}
	c.text(overW-95, 32, "−", "text", 24, t.inkdim)
	c.text(overW-66, 32, "+", "text", 24, t.inkdim)
	c.text(overW-31, 33, "×", "text", 26, t.inkdim)
	zone(0, 0, overW-104, head, "drag", "")
	zone(overW-104, 0, 30, head-6, "smaller", "")
	zone(overW-74, 0, 30, head-6, "bigger", "")
	zone(overW-44, 0, 44, head-6, "hide", "")

	// Вкладки
	x = 14
	y := head + 8.0
	if tip != "" {
		c.box(1, head-1, overW-2, 31, 0, t.pick)
		c.box(1, head-1, 4, 31, 0, t.cash)
		c.text(16, head+19, c.fit(tip, "bold", 14, overW-60), "bold", 14, t.text)
		c.text(overW-29, head+21, "×", "text", 21, t.dim)
		zone(overW-44, head-1, 44, 31, "farm-hide", "")
		y += 32
	}
	pad := 24.0
	tab := func(s string, on bool, action string) {
		w := c.width(s, "bold", 15.5) + pad
		col := t.dim
		if on {
			c.box(x, y, w, 30, 4, t.pick)
			col = t.text
		}
		c.text(x+pad/2, y+20, s, "bold", 15.5, col)
		zone(x, y, w, 30, action, "")
		x += w + 4
	}
	s := "Продать"
	if n := len(m.st.Wallet.Hold); n > 0 {
		s += " " + itoa(int64(n))
	}
	if room := overW - 28 - 16 - c.width("Купить"+"Заточить"+"Фарм"+"Оценить"+s, "bold", 15.5); room < 5*pad {
		pad = room / 5
	}
	tab("Купить", m.tab == tabBuy, "tab-buy")
	tab("Заточить", m.tab == tabSharp, "tab-sharp")
	tab("Фарм", m.tab == tabFarm, "tab-farm")
	tab(s, m.tab == tabSell, "tab-sell")
	tab("Оценить", m.tab == tabWorth, "tab-worth")
	if s = fmt.Sprintf("%d из %d", m.st.Scanned, m.st.Total); x+c.width(s, "text", 13) < overW-16 {
		c.right(overW-16, y+20, s, "text", 13, t.dim)
	}

	y = head + tabs
	line := func(y float64) { c.box(14, y, overW-28, 1, 0, t.line) }
	slot := func(y float64, id string, q int) {
		c.box(14, y+7, 42, 42, 4, t.deep)
		c.box(14, y+46, 42, 3, 1.5, rankOf(id, q))
		c.icon(16, y+8, 37, id)
	}
	mod := "Alt+"
	if i := strings.LastIndex(m.key, "+"); i > 0 {
		mod = m.key[:i+1]
	}
	below := func(y float64) {
		if more > 0 {
			c.text(16, y+20, "Ниже ещё "+itoa(int64(more))+", листай "+mod+"↓", "text", 14, t.dim)
		}
	}
	switch {
	case m.tab == tabWorth:
		bw := c.width("Обвести вещи", "bold", 15.5) + 32
		c.box(14, y+4, bw, 32, 4, t.cash)
		c.text(30, y+25, "Обвести вещи", "bold", 15.5, rgb("#14201f"))
		zone(14, y, bw, 40, "pick-area", "")
		if m.pick != "" {
			c.text(14+bw+12, y+25, "или "+m.pick, "text", 14, t.dim)
		}
		y += pickH
		if len(worth) == 0 {
			a, b := "Скажу цену и стоит ли продавать.", "Открой инвентарь и обведи вещи мышкой."
			if m.st.Worth != nil && m.st.Worth.Look {
				a, b = "Смотрю, что ты обвёл…", ""
			} else if m.st.Worth != nil && m.st.Worth.Err != "" {
				a, b = "Не получилось", m.st.Worth.Err
			}
			c.text(16, y+32, a, "bold", 17, t.text)
			for i, s := range c.wrap(b, "text", 14.5, overW-32) {
				c.text(16, y+56+19*float64(i), s, "text", 14.5, t.dim)
			}
			break
		}
		for i, w := range worth {
			if i > 0 {
				line(y)
			}
			name, sub, col := "Незнакомая вещь", "узнаю цену…", t.dim
			c.box(14, y+7, 42, 42, 4, t.deep)
			if w.ID != "" {
				slot(y, w.ID, w.Q)
				name = nameOf(w.ID)
				if len(w.Also) > 0 {
					name += " или " + nameOf(w.Also[0]) // значок у них один и тот же
				}
				zone(1, y, overW-2, rowH, "copy", nameOf(w.ID))
			} else {
				c.text(28, y+36, "?", "tight", 28, t.dim)
				c.box(14, y+46, 42, 3, 1.5, rankColors[w.Rank])
			}
			if w.Done {
				sub = w.Brief
			}
			switch w.Verdict {
			case "sell", "fall":
				col = t.cash
			case "ok", "wait", "rise":
				col = t.text
			}
			a, b := 0.0, 0.0
			if w.Total > 0 {
				a = c.right(overW-16, y+27, num(w.Total), "tight", 23, t.cash)
				s := "придёт " + short(w.Net)
				if w.Amount == 0 {
					s = "за штуку"
				}
				b = c.right(overW-16, y+44, s, "text", 13.5, t.dim)
			}
			many := "" // число показываем целиком, даже если название не влезло
			if w.Amount > 1 {
				many = ", " + num(int64(w.Amount)) + " шт."
			}
			name = c.fit(name, "bold", 16, overW-16-68-a-12-c.width(many, "bold", 16))
			c.text(68, y+26, name+many, "bold", 16, t.text)
			c.text(68, y+44, c.fit(sub, "text", 14, overW-16-68-b-12), "text", 14, col)
			y += rowH
		}
		below(y)
	case m.tab == tabFarm && len(farm) == 0:
		c.text(16, y+38, "Считаю, что выгодно фармить.", "bold", 17, t.text)
		c.text(16, y+62, "Это займёт несколько минут.", "text", 14.5, t.dim)
	case m.tab == tabFarm:
		for i, f := range farm {
			if i > 0 {
				line(y)
			}
			slot(y, f.ID, -1)
			a := c.right(overW-16, y+27, num(f.Now), "tight", 23, t.cash)
			g, col := fmt.Sprintf("+%.0f%%", f.Percent), t.text
			if f.Percent < 1 {
				g, col = "как обычно", t.dim
			}
			b := c.right(overW-16, y+44, g, "text", 13.5, col)
			room := overW - 16 - 68 - math.Max(a, b) - 12
			c.text(68, y+26, c.fit(nameOf(f.ID), "bold", 16, room), "bold", 16, t.text)
			sub := "обычно " + short(f.Usual)
			if f.Stash {
				sub = "из тайников, " + sub
			}
			c.text(68, y+44, c.fit(sub, "text", 14, room), "text", 14, t.dim)
			zone(1, y, overW-2, rowH, "copy", nameOf(f.ID))
			y += rowH
		}
		below(y)
	case m.tab == tabSell && len(hold) == 0:
		c.text(16, y+38, "Сейчас продавать нечего.", "bold", 17, t.text)
		c.text(16, y+62, "Нажми «Купил» у лота, и он появится здесь.", "text", 14.5, t.dim)
		c.text(16, y+81, "Или открой «Мои лоты» и нажми "+m.key+" ещё раз.", "text", 14.5, t.dim)
	case m.tab == tabSell:
		for i, p := range hold {
			if i > 0 {
				line(y)
			}
			slot(y, p.ID, p.Q)
			total := p.NowUnit * int64(p.Amount)
			if p.List > 0 {
				total = p.List
			}
			gain := p.NowNet - p.Buy
			a := c.right(overW-16, y+27, num(total), "tight", 23, t.cash)
			col := t.dim
			g := "чистыми +" + short(gain)
			if gain < 0 {
				g, col = "в минус "+strings.TrimPrefix(short(gain), "−"), t.bad
			}
			if p.NoCost {
				g, col = "придёт "+short(p.NowNet), t.dim
			}
			b := c.right(overW-16, y+44, g, "text", 13.5, col)
			room := overW - 16 - 68 - math.Max(a, b) - 12
			c.text(68, y+26, c.fit(titleOf(p.ID, p.Name), "bold", 16, room), "bold", 16, t.text)
			sub := subLine(p.ID, p.Q, max(p.P, p.To), p.Amount)
			if sub != "" {
				sub += ", "
			}
			switch {
			case p.List > 0 && unknown(p.ID):
				sub, col = "нет в базе, цену не знаю", t.dim
			case p.List > 0 && p.Cheaper > 0:
				sub = "дешевле тебя " + itoa(int64(p.Cheaper)) + ", от " + short(p.Best*int64(p.Amount))
				col = t.bad
			case p.List > 0 && p.Ends > 0:
				sub, col = sub+"стоит ещё "+leftText(p.Ends-m.st.Now), t.dim
			case p.List > 0:
				sub, col = sub+"стоит на аукционе", t.dim
			default:
				col = t.dim
				if p.Told > 0 {
					sub = "цена взлетела, " + sub
				}
				if !p.NoCost {
					sub += "взял за " + short(p.Buy)
				}
			}
			c.text(68, y+44, c.fit(strings.TrimSuffix(sub, ", "), "text", 14, room), "text", 14, col)
			zone(1, y, overW-2, rowH, "copy", titleOf(p.ID, p.Name))
			y += rowH
		}
		below(y)
	case len(ds) == 0:
		a, b1, b2 := "Ищу, что тебе по карману", "Как только найду, лот появится здесь.", ""
		if !m.st.Wallet.Known {
			a, b1 = "Сколько у тебя денег?", "Открой инвентарь и нажми "+m.key+" ещё раз,"
			b2 = "я увижу баланс. Или впиши его на странице."
		} else if m.tab == tabSharp {
			a, b1, b2 = "Пока не вижу, что точить", "На первый обход уходит минут десять,", "потом появятся артефакты под заточку."
		} else if m.st.Problem != "" {
			a, b1, b2 = "Аукцион не отвечает", "Загляни на страницу Барыча,", "там написано, что случилось."
		} else {
			var near *Deal
			for i, d := range m.st.Deals {
				if near == nil || d.Buy < near.Buy {
					near = &m.st.Deals[i]
				}
			}
			if near != nil {
				b1 = c.fit("Ближе всего: "+nameOf(near.ID), "text", 14.5, overW-32)
				b2 = "за " + num(near.Buy) + ", не хватает " + num(near.Buy-m.st.Spend)
			}
		}
		c.text(16, y+40, a, "bold", 18, t.text)
		c.text(16, y+66, b1, "text", 14.5, t.dim)
		c.text(16, y+86, b2, "text", 14.5, t.dim)
	default:
		for i, d := range shown {
			on := d.Key == m.sel
			if on {
				c.box(6, y+1, overW-12, rowH+detail-6, 6, t.pick)
			} else if i > 0 && shown[i-1].Key != m.sel {
				line(y)
			}
			slot(y, d.ID, d.Q)
			a := c.right(overW-16, y+27, "+"+short(d.Profit), "tight", 24, t.cash)
			dim := t.dim
			if on {
				dim = t.text
			}
			b := c.right(overW-16, y+44, "за "+short(d.Buy), "text", 14, dim)
			room := overW - 16 - 68 - math.Max(a, b) - 12
			c.text(68, y+26, c.fit(d.title(), "bold", 16, room), "bold", 16, t.text)
			sub := subLine(d.ID, d.Q, d.P, d.Amount)
			if d.To > 0 {
				sub += ", точить до +" + itoa(int64(d.To))
			}
			if sub == "" {
				sub = "лот ещё " + leftText(d.Ends-m.st.Now)
			}
			if d.Fat {
				// Жирный лот видно сразу: полоска слева и слово.
				c.box(7, y+7, 3, 42, 1.5, t.cash)
				w := c.text(68, y+44, "жирный", "bold", 14, t.cash) + 6
				c.text(68+w, y+44, c.fit(sub, "text", 14, room-w), "text", 14, dim)
			} else {
				c.text(68, y+44, c.fit(sub, "text", 14, room), "text", 14, dim)
			}
			zone(6, y, overW-12, rowH, "pick", d.Key)
			y += rowH
			if on {
				m.detail(c, t, d, y, zone)
				y += detail
			}
		}
	}

	// Подвал
	y = h - foot
	c.box(1, y, overW-2, foot-1, 8, t.deep)
	c.box(1, y, overW-2, 12, 0, t.deep)
	if m.note != "" {
		c.text(16, y+23, c.fit(m.note, "bold", 14, overW-32), "bold", 14, t.text)
	} else {
		c.text(16, y+23, m.key+" спрятать, "+mod+"↑↓ листать", "text", 13.5, t.dim)
		w := c.width("Открыть страницу", "bold", 13.5)
		c.text(overW-16-w, y+23, "Открыть страницу", "bold", 13.5, t.text)
		c.box(overW-16-w, y+26, w, 1, 0, t.dim)
		zone(overW-24-w, y, w+24, foot, "page", "")
	}
	return c.img, hits
}

// farmLine это подсказка, что сейчас фармить, в одну строку.
func farmLine(up []farmTip) string {
	if len(up) == 0 {
		return ""
	}
	f := up[0]
	if f.Stash {
		return fmt.Sprintf("Бегай тайники: всё дороже на %.0f%%", f.Percent)
	}
	return fmt.Sprintf("Фарми: %s, %s (+%.0f%%)", nameOf(f.ID), short(f.Now), f.Percent)
}

func leftText(ms int64) string {
	m := max(ms/60000, 0)
	if m < 60 {
		return itoa(m) + " мин"
	}
	return itoa(m/60) + " ч"
}

// detail это чек под выбранным лотом: что выбрать в поиске и сколько выйдет.
func (m *overlayModel) detail(c *canvas, t theme, d Deal, y float64, zone func(x, y, w, h float64, action, arg string)) {
	const x, w = 14.0, overW - 28.0
	c.box(x, y+1, w, 144, 4, t.paper)
	tip := "Нажми на лот, название скопируется."
	if m.copied {
		tip = "Вставь в поиск и глянь, нет ли дешевле."
	}
	it := itemByID[d.ID]
	var chips []struct {
		s   string
		col color.RGBA
	}
	add := func(s string, col color.RGBA) {
		chips = append(chips, struct {
			s   string
			col color.RGBA
		}{s, col})
	}
	if it != nil && graded(d.ID) && d.Q >= 0 && d.Q < len(qualityNames) {
		add(upFirst(qualityNames[d.Q]), rankOf(d.ID, d.Q))
	}
	if d.P > 0 {
		add("+"+itoa(int64(d.P)), rgb("#c3cdc6"))
	}
	if m.lost {
		chips, tip = nil, "Лот пропал. Если купил ты, жми «Купил»."
	}
	cw := 0.0
	for _, ch := range chips {
		cw += c.width(ch.s, "bold", 15) + 18 + 6
	}
	if len(chips) > 0 && m.copied {
		tip = "Скопировано. Выбери:"
	} else if len(chips) > 0 {
		tip = "В поиске выбери:"
	}
	c.text(x+12, y+25, c.fit(tip, "text", 14.5, w-24-cw), "text", 14.5, t.ink)
	cx := x + w - 12 - cw + 6
	for _, ch := range chips {
		bw := c.width(ch.s, "bold", 15) + 18
		c.box(cx, y+9, bw, 24, 3, ch.col)
		c.text(cx+9, y+26, ch.s, "bold", 15, rgb("#14201f"))
		cx += bw + 6
	}
	row := func(y float64, a, b string) {
		aw := c.text(x+12, y, a, "text", 15, t.ink)
		bw := c.right(x+w-12, y, b, "bold", 15.5, t.ink)
		for px := x + 12 + aw + 6; px < x+w-12-bw-6; px += 4 {
			c.box(px, y-3, 1.6, 1.6, 0.8, t.inkdim)
		}
	}
	buy, sell := "Цена выкупа", "Выставь за"
	unit := ""
	if d.Amount > 1 {
		unit = ", по " + num(d.SellUnit)
	}
	row(y+53, buy, num(d.Buy))
	if d.To > 0 {
		sell = "Заточи до +" + itoa(int64(d.To)) + " и выставь за"
	}
	row(y+75, sell+unit, num(d.SellTotal))
	c.box(x+12, y+84, w-24, 1.5, 0, t.ink)
	c.text(x+12, y+107, "Чистыми", "bold", 15.5, t.ink)
	c.right(x+w-12, y+110, "+"+num(d.Profit), "tight", 28, t.ink)
	if d.Rough && d.To == 0 {
		c.text(x+82, y+107, "оценка грубая", "text", 13.5, t.inkdim)
	}
	btn := func(bx, bw float64, s, action string, full bool) {
		col, tc := t.ink, t.paper
		if !full {
			col, tc = t.lime, t.ink
		}
		c.box(bx, y+118, bw, 22, 3, col)
		c.text(bx+(bw-c.width(s, "bold", 14))/2, y+134, s, "bold", 14, tc)
		zone(bx, y+114, bw, 30, action, d.Key)
	}
	btn(x+12, 108, "Купил", "buy", true)
	btn(x+128, 104, "Скрыть лот", "drop", false)
	btn(x+240, w-252, "Скрыть предмет", "ban", false)
}

// drawAlert рисует короткое сообщение поверх игры: цена взлетела или упала.
func drawAlert(al alert, paint string, scale float64) (*image.RGBA, []hit) {
	t, ok := themes[paint]
	if !ok {
		t = themes["green"]
	}
	const h = 92.0
	c := newCanvas(overW, int(h), scale)
	c.box(0, 0, overW, h, 9, t.pick)
	c.box(1.5, 1.5, overW-3, h-3, 8, t.wall)
	c.box(14, 21, 50, 50, 4, t.deep)
	c.box(14, 68, 50, 3, 1.5, rankOf(al.ID, al.Q))
	px := func(v float64) int { return int(v * scale) }
	hits := []hit{{image.Rect(0, 0, px(overW), px(h)), "pop-open", ""}, {image.Rect(px(overW-44), 0, px(overW), px(44)), "pop-hide", ""}}
	if al.Update != "" {
		const bw = 136.0
		c.text(29, 58, "Б", "tight", 34, t.cash)
		c.text(78, 36, c.fit(al.Head, "tight", 24, overW-78-48), "tight", 24, t.cash)
		c.text(78, 66, c.fit(al.Short, "text", 14.5, overW-78-bw-26), "text", 14.5, t.text)
		c.box(overW-bw-14, 48, bw, 30, 4, t.cash)
		c.text(overW-bw-14+(bw-c.width("Обновить сейчас", "bold", 15))/2, 68, "Обновить сейчас", "bold", 15, rgb("#14201f"))
		hits = append(hits, hit{image.Rect(px(overW-bw-14), px(46), px(overW-14), px(82)), "pop-update", ""})
	} else if al.ID == "" { // сообщение не о предмете
		c.text(29, 58, "Б", "tight", 34, t.cash)
		c.text(78, 40, al.Head, "tight", 24, t.cash)
		c.text(78, 65, c.fit(al.Short, "bold", 16, overW-78-16), "bold", 16, t.text)
	} else {
		c.icon(17, 23, 44, al.ID)
		room := float64(overW - 78 - 16)
		c.text(78, 31, al.Head, "tight", 24, t.cash)
		c.text(78, 53, c.fit(fullName(titleOf(al.ID, al.Name), Variant{Q: int16(al.Q), P: int16(al.P)}, al.Amount), "bold", 16, room), "bold", 16, t.text)
		c.text(78, 75, c.fit(al.Short, "text", 14.5, room), "text", 14.5, t.text)
	}
	c.text(overW-31, 32, "×", "text", 26, t.dim)
	return c.img, hits
}
