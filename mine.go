package main

import (
	"context"
	"errors"
	"math"
	"slices"
	"sort"
	"time"
)

// «Мои лоты». Что прочитано с планшета, сверяем с аукционом и кладём в
// «Покупки», а потом следим: стоит, продалось или вернулось.

const (
	lotNear  = 3 * time.Second  // насколько время на экране может не сойтись с аукционом
	lotAbout = 3 * time.Minute  // то же, пока лот на аукционе ещё не нашли
	saleLag  = 15 * time.Minute // насколько список лотов может отставать от продаж
	goneWait = 6 * time.Minute  // сколько ждём запись о продаже, когда лот пропал
)

// myLot это твой лот: каким он виден на экране и, если нашёлся, на аукционе.
type myLot struct {
	id     string
	v      Variant
	amount int
	price  int64
	ends   int64 // 0 значит «время не разобрал»
	exact  bool  // лот нашёлся на аукционе, всё известно точно
	pic    string
}

// pair раздаёт пары так, чтобы ближние достались друг другу. Стоимость
// меньше нуля значит «не пара». Возвращает для каждого левого номер правого или -1.
func pair(n, m int, cost func(i, j int) float64) []int {
	type link struct {
		i, j int
		c    float64
	}
	var all []link
	for i := 0; i < n; i++ {
		for j := 0; j < m; j++ {
			if c := cost(i, j); c >= 0 {
				all = append(all, link{i, j, c})
			}
		}
	}
	sort.SliceStable(all, func(a, b int) bool { return all[a].c < all[b].c })
	out, busy := make([]int, n), make([]bool, m)
	for i := range out {
		out[i] = -1
	}
	for _, l := range all {
		if out[l.i] < 0 && !busy[l.j] {
			out[l.i], busy[l.j] = l.j, true
		}
	}
	return out
}

func apart(a, b int64) time.Duration {
	if a < b {
		a, b = b, a
	}
	return time.Duration(a-b) * time.Millisecond
}

// covers говорит, хватит ли этих лотов, чтобы судить о цене price: они идут
// от дешёвых к дорогим, и дальше неё ещё должно что-то быть.
func covers(lots []Lot, total int, price int64) bool {
	if len(lots) >= total {
		return true
	}
	last := int64(0)
	for _, l := range lots {
		if l.Buyout == 0 {
			continue
		}
		if l.Buyout < last {
			return false
		}
		last = l.Buyout
	}
	return last > price
}

// found это лоты с аукциона, подходящие под то, что на экране.
type offer struct {
	id string
	l  Lot
}

// clockShift узнаёт, насколько часы компьютера расходятся с аукционом: при
// верной поправке сходится сразу много лотов.
func clockShift(rows []pdaLot, offers []offer, at time.Time) time.Duration {
	type gap struct {
		row int
		d   time.Duration
	}
	var gaps []gap
	for i, r := range rows {
		if r.Left == 0 {
			continue
		}
		for _, o := range offers {
			if o.l.Buyout == r.Price && slices.Contains(r.IDs, o.id) {
				gaps = append(gaps, gap{i, o.l.End.Left(at) - r.Left})
			}
		}
	}
	best, most := time.Duration(0), 0
	for _, g := range gaps {
		ok := map[int]bool{}
		for _, x := range gaps {
			if (x.d - g.d).Abs() <= lotNear/2 {
				ok[x.row] = true
			}
		}
		n := len(ok)
		if (n == 1 && g.d.Abs() > time.Minute) || (n == 2 && g.d.Abs() > lotAbout) {
			continue // похоже на чужой лот с такой же ценой
		}
		if n > most || (n == most && g.d.Abs() < best.Abs()) {
			best, most = g.d, n
		}
	}
	return best
}

// matchLots узнаёт в прочитанных строках лоты с аукциона.
func matchLots(rows []pdaLot, offers []offer, at time.Time) ([]myLot, time.Duration) {
	shift := clockShift(rows, offers, at)
	fits := func(i, j int) bool {
		return offers[j].l.Buyout == rows[i].Price && slices.Contains(rows[i].IDs, offers[j].id)
	}
	to := pair(len(rows), len(offers), func(i, j int) float64 {
		if !fits(i, j) || rows[i].Left == 0 {
			return -1
		}
		d := (offers[j].l.End.Left(at) - rows[i].Left - shift).Abs()
		if d > lotNear {
			return -1
		}
		c := d.Seconds()
		if n := rows[i].Amount; n > 0 && int(offers[j].l.Amount) != n {
			c += 10
		}
		if int(offers[j].l.V.P) != rows[i].Plus {
			c += 10
		}
		return c
	})
	// Время закрыл курсор: твой лот ближе всех к другим твоим таким же.
	busy := map[int]bool{}
	for _, j := range to {
		busy[j] = true
	}
	late := pair(len(rows), len(offers), func(i, j int) float64 {
		if to[i] >= 0 || rows[i].Left != 0 || busy[j] || !fits(i, j) || (rows[i].Amount > 0 && int(offers[j].l.Amount) != rows[i].Amount) {
			return -1
		}
		near := math.Inf(1)
		for _, k := range to {
			if k >= 0 && offers[k].id == offers[j].id {
				near = math.Min(near, apart(int64(offers[k].l.End), int64(offers[j].l.End)).Seconds())
			}
		}
		if near > 600 {
			return -1
		}
		return near
	})
	var out []myLot
	for i, r := range rows {
		j := to[i]
		if j < 0 {
			j = late[i]
		}
		if j >= 0 {
			l := offers[j].l
			out = append(out, myLot{offers[j].id, l.V, int(l.Amount), l.Buyout, int64(l.End), true, ""})
			continue
		}
		if r.Amount == 0 {
			continue // ни на экране не разобрал, ни на аукционе не нашёл
		}
		m := myLot{id: r.IDs[0], v: Variant{Q: -1, P: int16(r.Plus)}, amount: r.Amount, price: r.Price, pic: r.Pic}
		for _, id := range r.IDs {
			// Одно название бывает у разных предметов, тогда помогает цвет.
			if rankName(id, -1) == rankOrder[r.Rank] && catOf(id) != "art" {
				m.id = id
				break
			}
		}
		if catOf(m.id) == "art" {
			m.v.Q = int16(r.Rank)
		}
		if r.Left > 0 {
			m.ends = at.Add(r.Left + shift).UnixMilli()
		}
		out = append(out, m)
	}
	return out, shift
}

// unseen это прочитанные строки, которых в «Покупках» ещё нет. Список листают,
// и одни и те же лоты попадаются снова: узнаём их по цене и времени.
func (a *App) unseen(rows []pdaLot, at time.Time) (out []pdaLot) {
	a.mu.Lock()
	mine, shift := a.listed(""), a.lotShift
	// Открытый в игре список сам не обновляется: проданное в нём ещё видно.
	for _, p := range a.wallet().Purchases {
		if p.SoldAt > 0 && p.List > 0 && p.Ends > at.UnixMilli() {
			mine = append(mine, p)
		}
	}
	a.mu.Unlock()
	to := pair(len(rows), len(mine), func(i, j int) float64 {
		r, p := &rows[i], &mine[j]
		if r.Price != p.List || !slices.Contains(r.IDs, p.ID) || (r.Amount > 0 && r.Amount != p.Amount) {
			return -1
		}
		if r.Left == 0 || p.Ends == 0 {
			return 1e6
		}
		d := apart(p.Ends, at.Add(r.Left+shift).UnixMilli())
		if d > lotNear {
			return -1
		}
		return d.Seconds()
	})
	for i, r := range rows {
		if to[i] < 0 && r.Left > 0 { // без времени лот не узнать, подождём, пока курсор уйдёт
			out = append(out, r)
		}
	}
	return
}

// seeLots принимает лоты, прочитанные с планшета. Говорит, сколько из них новых.
func (a *App) seeLots(ctx context.Context, page pdaPage, at time.Time) (all, fresh int, err error) {
	a.lotsMu.Lock() // страницы листают быстро, а записываем их по одной
	defer a.lotsMu.Unlock()
	a.mu.Lock()
	m, gen, part := a.market, a.gen, a.partial()
	top := map[string]int64{}
	for _, l := range page.Lots {
		for _, id := range l.IDs {
			top[id] = max(top[id], l.Price)
		}
	}
	for _, p := range a.wallet().Purchases {
		if top[p.ID] > 0 && p.SoldAt == 0 {
			top[p.ID] = max(top[p.ID], p.List)
		}
	}
	listed := a.listed("")
	a.mu.Unlock()
	if m.Demo() {
		return 0, 0, errors.New("в демо лотов нет")
	}
	type stand struct {
		lots  []Lot
		total int
	}
	ctx = urgent(ctx)
	var offers []offer
	now := map[string]stand{}
	sales := map[string][]Sale{}
	for id, price := range top {
		if unknown(id) || (part && uneven(id)) {
			continue
		}
		lots, total, e := fetchLots(ctx, m, id, 1, price)
		if errors.Is(e, errNoItem) {
			continue
		}
		if e != nil {
			err = e
			continue
		}
		now[id] = stand{lots, total}
		for _, l := range lots {
			offers = append(offers, offer{id, l})
		}
		// Старый лот пропал: продался или его переставили? Скажет история.
		mine := slices.DeleteFunc(slices.Clone(listed), func(p Purchase) bool { return p.ID != id || !p.Exact })
		if _, seen := splitMine(mine, lots); len(seen) < len(mine) {
			if s, _, e := m.History(ctx, id, 0); e == nil {
				sales[id] = s
			}
		}
	}
	mine, shift := matchLots(page.Lots, offers, at)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gen != gen {
		return 0, 0, errors.New("ключ поменялся")
	}
	a.lotShift = shift
	w := a.wallet()
	for id, s := range now {
		_, seen := splitMine(a.listed(id), s.lots)
		for i := range w.Purchases {
			p := &w.Purchases[i]
			if _, ok := seen[p.N]; ok || p.ID != id || p.SoldAt != 0 || !p.Exact || !covers(s.lots, s.total, p.List) {
				continue
			}
			if x, ok := a.saleOf(p, sales[id]); ok {
				a.soldOut(p, int64(x.Time))
			} else if p.Gone == 0 {
				p.Gone = time.Now().UnixMilli()
			}
		}
	}
	// Проданное в игре ещё может висеть, пока список не откроют заново.
	mine = slices.DeleteFunc(mine, func(l myLot) bool {
		return !l.exact && slices.ContainsFunc(w.Purchases, func(p Purchase) bool {
			return p.SoldAt > 0 && p.ID == l.id && p.List == l.price && l.ends > 0 && apart(p.Ends, l.ends) <= lotNear
		})
	})
	// Что уже записано, только освежаем.
	have := pair(len(mine), len(w.Purchases), func(i, j int) float64 {
		l, p := &mine[i], &w.Purchases[j]
		if p.SoldAt != 0 || p.ID != l.id {
			return -1
		}
		if p.Exact != l.exact || p.Ends == 0 || l.ends == 0 {
			q := *p
			q.Exact = false
			return q.same(l.price, l.amount, int(l.v.Q), int(l.v.P), l.ends)
		}
		c := p.same(l.price, l.amount, int(l.v.Q), int(l.v.P), l.ends)
		if c > lotNear.Seconds() {
			return -1 // оба времени с экрана, значит, это другой такой же лот
		}
		return c
	})
	put := func(p *Purchase, l myLot) {
		p.List, p.Gone = l.price, 0
		if l.pic != "" {
			p.Pic = l.pic
			keepPicture(p.ID, p.Pic)
		}
		if l.ends > 0 && (l.exact || !p.Exact) {
			p.Ends, p.Exact = l.ends, l.exact
		}
		if l.exact {
			p.Bonus, p.Live = l.v.Bonus.String(), time.Now().UnixMilli()
		}
	}
	for i, l := range mine {
		if have[i] >= 0 {
			put(&w.Purchases[have[i]], l)
		}
	}
	for i, l := range mine {
		if have[i] < 0 {
			p := w.stock(l)
			p.unlist()
			p.ListAt = time.Now().UnixMilli()
			put(p, l)
			fresh++
		}
	}
	for _, l := range mine {
		a.track(l.id)
		s := a.st[l.id]
		if s == nil {
			continue
		}
		if x, ok := now[l.id]; ok {
			s.lots, s.total = x.lots, x.total
		}
		a.dropMine(s)
		if !s.scanned.IsZero() {
			s.scanned = s.scanned.Add(-10 * time.Minute) // проверить поскорее
		}
	}
	w.mark()
	a.save()
	a.bump()
	return len(mine), fresh, err
}

// listed это копии выставленных покупок. Пустой id значит «все».
func (a *App) listed(id string) (out []Purchase) {
	for _, p := range a.wallet().Purchases {
		if p.SoldAt == 0 && p.List > 0 && (id == "" || p.ID == id) {
			out = append(out, p)
		}
	}
	return
}

// same говорит, насколько лот похож на твой выставленный; меньше нуля значит «это не он».
func (p *Purchase) same(price int64, amount, q, plus int, ends int64) float64 {
	if price != p.List || amount != p.Amount || q != p.Q || plus != p.P {
		return -1
	}
	if p.Ends == 0 || ends == 0 {
		return 1e6 // времени не знаем, возьмём, что останется
	}
	d := apart(p.Ends, ends)
	if d > lotAbout || (p.Exact && d > time.Second) {
		return -1
	}
	return d.Seconds()
}

// splitMine отделяет твои лоты от чужих: сам себе ты не конкурент, и
// предлагать тебе твой же лот незачем.
func splitMine(mine []Purchase, lots []Lot) (rest []Lot, seen map[int64]Lot) {
	seen = map[int64]Lot{}
	if len(mine) == 0 {
		return lots, seen
	}
	to := pair(len(mine), len(lots), func(i, j int) float64 {
		l := &lots[j]
		return mine[i].same(l.Buyout, int(l.Amount), int(l.V.Q), int(l.V.P), int64(l.End))
	})
	busy := map[int]bool{}
	for i, j := range to {
		if j >= 0 {
			seen[mine[i].N], busy[j] = lots[j], true
		}
	}
	for j, l := range lots {
		if !busy[j] {
			rest = append(rest, l)
		}
	}
	return
}

// dropMine убирает твои лоты из тех, что предлагаются к покупке.
func (a *App) dropMine(s *itemState) {
	mine := a.listed(s.id)
	s.lots, _ = splitMine(mine, s.lots)
	own := func(d Deal) bool {
		return slices.ContainsFunc(mine, func(p Purchase) bool {
			return p.same(d.Buy, d.Amount, d.Q, d.P, d.Ends) >= 0
		})
	}
	s.deals, s.sharps, s.picks = slices.DeleteFunc(s.deals, own), slices.DeleteFunc(s.sharps, own), slices.DeleteFunc(s.picks, own)
}

// stock находит, из какой покупки этот лот. Купил пачку, а выставил по
// частям: тогда цена покупки делится поровну на каждую штуку.
func (w *Wallet) stock(l myLot) *Purchase {
	free := func(p *Purchase) bool {
		return p.SoldAt == 0 && p.List == 0 && p.ID == l.id && p.Q == int(l.v.Q)
	}
	// Лот пропал с аукциона, а продажи нет: значит, его сняли и выставили заново.
	back := func(p *Purchase) bool {
		return p.SoldAt == 0 && p.Gone > 0 && p.ID == l.id && p.Q == int(l.v.Q) && p.P == int(l.v.P)
	}
	same := func(p *Purchase) bool { return p.P == int(l.v.P) }
	for _, ok := range []func(p *Purchase) bool{same,
		func(p *Purchase) bool { return p.To == int(l.v.P) }, // точил, как и собирался
		func(p *Purchase) bool { return p.To > 0 && p.P < int(l.v.P) },
	} {
		for i := range w.Purchases {
			if p := &w.Purchases[i]; free(p) && ok(p) && p.Amount == l.amount {
				p.P, p.To = int(l.v.P), 0
				return p
			}
		}
	}
	for i := range w.Purchases {
		if p := &w.Purchases[i]; back(p) && p.Amount == l.amount {
			return p
		}
	}
	w.Next++
	out := Purchase{N: w.Next, ID: l.id, Q: int(l.v.Q), P: int(l.v.P), Bonus: l.v.Bonus.String(), Amount: l.amount, Bought: time.Now().UnixMilli(), NoCost: true}
	have := 0
	for i := range w.Purchases {
		if p := &w.Purchases[i]; free(p) && same(p) {
			have += p.Amount
		}
	}
	if have >= l.amount {
		need := l.amount
		out.NoCost, out.FromCash = false, true
		for i := range w.Purchases {
			p := &w.Purchases[i]
			if need == 0 || !free(p) || !same(p) {
				continue
			}
			k := min(need, p.Amount)
			part := func(v *int64) int64 {
				x := *v * int64(k) / int64(p.Amount)
				*v -= x
				return x
			}
			out.Buy, out.Target, out.Extra = out.Buy+part(&p.Buy), out.Target+part(&p.Target), out.Extra+part(&p.Extra)
			part(&p.Goal)
			out.Bought = min(out.Bought, p.Bought)
			out.NoCost, out.FromCash = out.NoCost || p.NoCost, out.FromCash && p.FromCash
			p.Amount, p.Told = p.Amount-k, 0
			need -= k
		}
		w.Purchases = slices.DeleteFunc(w.Purchases, func(p Purchase) bool { return p.Amount == 0 })
	}
	w.Purchases = append(w.Purchases, out)
	return &w.Purchases[len(w.Purchases)-1]
}

func (p *Purchase) unlist() {
	p.List, p.ListAt, p.Ends, p.Live, p.Gone, p.Exact, p.Unsure = 0, 0, 0, 0, 0, false, 0
}

// saleOf ищет в истории продажу именно этого лота.
func (a *App) saleOf(p *Purchase, sales []Sale) (out Sale, ok bool) {
	from := time.UnixMilli(max(p.ListAt, p.Live)).Add(-saleLag)
	for _, x := range sales {
		if x.Price != p.List || int(x.Amount) != p.Amount || int(x.V.Q) != p.Q || int(x.V.P) != p.P || x.Time.Before(from) {
			continue
		}
		if (p.Exact && x.V.Bonus.String() != p.Bonus) || (p.Ends > 0 && int64(x.Time) > p.Ends+int64(lotAbout/time.Millisecond)) {
			continue
		}
		taken := slices.ContainsFunc(a.wallet().Purchases, func(o Purchase) bool {
			return o.ID == p.ID && o.SoldAt == int64(x.Time) && o.Sold == x.Price
		})
		if !taken && (!ok || x.Time > out.Time) {
			out, ok = x, true
		}
	}
	return
}

// soldOut отмечает, что твой лот купили. Деньги приходят на почту, а в карман
// попадут, когда их оттуда заберут.
func (a *App) soldOut(p *Purchase, at int64) {
	w := a.wallet()
	p.Sold, p.SoldAt, p.Fee, p.Auto = p.List, at, a.cfg.Fee, true
	p.Net = netOf(p.Sold, a.cfg.Fee)
	p.Mail, p.Cashed = p.Net, false
	got := p.Net
	p.Net -= p.Extra
	text, brief := "Забрали за "+money(p.Sold), "Забрали за "+short(p.Sold)
	switch gain := p.Net - p.Buy; {
	case p.NoCost:
		text, brief = text+", после комиссии "+money(got), brief+", пришло "+short(got)
	case gain < 0:
		text, brief = text+", но в минус "+money(-gain), brief+", в минус "+short(-gain)
	default:
		text, brief = text+", чистыми +"+money(gain), brief+", чистыми +"+short(gain)
	}
	text += ". На почте сейчас " + money(w.mail())
	w.mark()
	a.tell(alert{N: p.N, ID: p.ID, Q: p.Q, P: p.P, Amount: p.Amount, Head: "Продано", Text: text, Short: brief})
}

// takeMail: человек забрал почту в игре, деньги теперь в кармане.
func (a *App) takeMail() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	for i := range w.Purchases {
		p := &w.Purchases[i]
		p.Unsure = 0
		if p.Mail == 0 {
			continue
		}
		if p.Cashed {
			p.Cashed = false // их уже видели в кармане на экране, второй раз не прибавляем
		} else if w.Known {
			w.Balance += p.Mail
			p.Cashed = true
		}
		p.Mail = 0
	}
	w.mark()
	a.save()
	a.bump()
	return nil
}

// gotMail сравнивает деньги на экране с почтой. Прибавилось ровно столько, сколько
// там лежало, значит, почту забрали. Прибавилось больше, значит, может быть, и забрали:
// решит человек, но второй раз к карману эти деньги уже не пойдут.
func (w *Wallet) gotMail(more int64) {
	sum := w.mail()
	if sum == 0 || more < sum {
		return
	}
	for i := range w.Purchases {
		if p := &w.Purchases[i]; p.Mail > 0 {
			p.Cashed = more != sum
			if !p.Cashed {
				p.Mail = 0
			}
		}
	}
}

// settle смотрит, что стало с выставленным. Говорит, стоит ли перечитать
// историю продаж уже в следующий раз.
func (a *App) settle(s *itemState, seen map[int64]Lot, lots []Lot, total int, now time.Time) (again bool) {
	w, ms, changed := a.wallet(), now.UnixMilli(), false
	for i := range w.Purchases {
		p := &w.Purchases[i]
		if p.ID != s.id || p.SoldAt != 0 || p.List == 0 {
			continue
		}
		if l, ok := seen[p.N]; ok {
			if !p.Exact && p.Ends > 0 {
				p.Ends, p.Exact, p.Bonus, changed = int64(l.End), true, l.V.Bonus.String(), true
			}
			p.Live, p.Gone = ms, 0
			continue
		}
		ended := p.Ends > 0 && ms > p.Ends
		if (!p.Exact && !ended) || !covers(lots, total, p.List) {
			continue // на аукционе его ещё не видели, судить рано
		}
		if p.Gone == 0 {
			p.Gone, again = ms, true
			continue
		}
		if x, ok := a.saleOf(p, s.sales); ok && p.Exact {
			a.soldOut(p, int64(x.Time))
			changed = true
			continue
		}
		if ms-p.Gone < int64(goneWait/time.Millisecond) {
			again = true
			continue
		}
		was, met := p.List, p.Exact
		p.unlist()
		changed = true
		// Вышло время, а продажи нет: вернулся. Пропал раньше или на аукционе его так
		// и не видели: наверняка не знаем, так и говорим.
		if !ended || !met {
			p.Unsure = was
		} else {
			text, brief := "За "+money(was)+" не взяли", "За "+short(was)+" не взяли"
			if u, ok := a.nowUnit(p, s, now); ok {
				u *= int64(p.Amount)
				text, brief = text+". Сейчас выставляй за "+money(u), brief+", сейчас "+short(u)
			}
			a.tell(alert{N: p.N, ID: p.ID, Q: p.Q, P: p.P, Amount: p.Amount, Head: "Лот вернулся", Text: text, Short: brief})
		}
	}
	if changed {
		a.save()
	}
	return
}

// cheaper считает, сколько таких же лотов стоит дешевле твоего и почём лучший.
func (a *App) cheaper(p *Purchase, s *itemState) (n int, best int64) {
	if s == nil || p.List == 0 {
		return
	}
	v, mine := Variant{Q: int16(p.Q), P: int16(p.P), Bonus: bonusOf(p.Bonus)}, float64(p.List)/float64(p.Amount)
	for _, l := range s.lots {
		if l.Buyout > 0 && l.V == v && bucket(l.Amount) == bucket(int32(p.Amount)) && l.Unit() < mine {
			if n++; best == 0 || int64(l.Unit()) < best {
				best = int64(l.Unit())
			}
		}
	}
	return
}

// setCost дописывает, за сколько вещь куплена. Ноль значит «сам нафармил».
func (a *App) setCost(n, price int64) error {
	if price < 0 || price > 1e13 {
		return errors.New("Напиши сумму числом, можно коротко: 2кк или 500к")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	for i := range w.Purchases {
		if p := &w.Purchases[i]; p.N == n {
			p.Buy, p.NoCost = price, false
			w.mark()
			a.save()
			a.bump()
			return nil
		}
	}
	return errors.New("Такой покупки нет")
}

// takeDown отмечает, что лот снят с аукциона.
func (a *App) takeDown(n int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	for i := range w.Purchases {
		if p := &w.Purchases[i]; p.N == n && p.SoldAt == 0 && p.List > 0 {
			p.unlist()
			a.save()
			a.bump()
			return nil
		}
	}
	return errors.New("Такого лота нет")
}

// unsell возвращает вещь, если продажу засчитали по ошибке.
func (a *App) unsell(n int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	for i := range w.Purchases {
		p := &w.Purchases[i]
		if p.N != n || p.SoldAt == 0 {
			continue
		}
		if p.Cashed && p.Mail == 0 {
			w.Balance = max(w.Balance-p.Net-p.Extra, 0)
		}
		p.Sold, p.SoldAt, p.Net, p.Fee, p.Auto, p.Cashed, p.Mail = 0, 0, 0, 0, false, false, 0
		p.unlist()
		w.mark()
		a.save()
		a.bump()
		return nil
	}
	return errors.New("Такой продажи нет")
}
