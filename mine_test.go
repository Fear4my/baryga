package main

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"
)

// Маленький аукцион, которым управляет проверка.
type testMarket struct {
	lots  map[string][]Lot
	sales map[string][]Sale
	asked int
}

func (m *testMarket) Demo() bool         { return false }
func (m *testMarket) Universe() []string { return nil }
func (m *testMarket) Lots(_ context.Context, id string, offset int) ([]Lot, int, error) {
	m.asked++
	all := append([]Lot{}, m.lots[id]...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Buyout < all[j].Buyout })
	return all[min(offset, len(all)):min(offset+pageSize, len(all))], len(all), nil
}
func (m *testMarket) History(_ context.Context, id string, offset int) ([]Sale, int, error) {
	m.asked++
	all := m.sales[id]
	return all[min(offset, len(all)):min(offset+pageSize, len(all))], len(all), nil
}

func byName(t *testing.T, name string) string {
	t.Helper()
	for _, it := range items {
		if it.Name == name {
			return it.ID
		}
	}
	t.Fatal("нет предмета", name)
	return ""
}

func lotsApp(t *testing.T) (*App, *testMarket) {
	a := newApp(t.TempDir(), "")
	m := &testMarket{map[string][]Lot{}, map[string][]Sale{}, 0}
	a.market, a.st = m, map[string]*itemState{}
	w := a.wallet()
	w.Known, w.Balance = true, 1000000
	return a, m
}

// drop убирает лот с аукциона.
func (m *testMarket) drop(id string, l Lot) {
	for i, x := range m.lots[id] {
		if x == l {
			m.lots[id] = append(m.lots[id][:i:i], m.lots[id][i+1:]...)
			return
		}
	}
}

func scanNow(t *testing.T, a *App, id string) {
	t.Helper()
	if err := a.scan(context.Background(), a.st[id], a.gen, false); err != nil {
		t.Fatal(err)
	}
}

func TestSeeLots(t *testing.T) {
	a, m := lotsApp(t)
	re, hedge, bird := byName(t, "Реагенты"), byName(t, "Стальной Ежик"), byName(t, "Жар-птица")
	page, _ := readLots(openPicture(t, "testdata/lots.png"))
	at := time.Now()
	skew := 40 * time.Second // часы компьютера чуть врут
	lot := func(id string, price int64, n int32, h, mi, s int, v Variant) Lot {
		l := Lot{Buyout: price, Amount: n, End: stamp(at.Add(skew + time.Duration(h)*time.Hour + time.Duration(mi)*time.Minute + time.Duration(s)*time.Second + 400*time.Millisecond)), V: v}
		m.lots[id] = append(m.lots[id], l)
		return l
	}
	plain, art := Variant{Q: -1}, Variant{Q: 4, P: 0, Bonus: bonusOf("a,b")}
	art1 := Variant{Q: 1, Bonus: bonusOf("c")}
	// Чужие лоты: дешевле, дороже и с такой же ценой, но с другим временем.
	for i := 0; i < 250; i++ {
		lot(re, 30000+int64(i), 50, 3, i%60, 7, plain)
	}
	lot(re, 50000, 50, 44, 20, 0, plain)
	lot(re, 50000, 50, 12, 0, 0, plain)
	lot(re, 90000, 50, 12, 0, 0, plain)
	lot(hedge, 119999, 1, 1, 0, 0, art1)
	lot(bird, 562000, 1, 46, 30, 0, art1)
	r1, r2, r3 := lot(re, 50000, 50, 44, 31, 34, plain), lot(re, 50000, 50, 44, 31, 40, plain), lot(re, 50000, 50, 44, 31, 29, plain)
	h1, h2 := lot(hedge, 119999, 1, 44, 34, 34, art1), lot(hedge, 119999, 1, 44, 34, 40, art1)
	lot(hedge, 119999, 1, 44, 34, 51, art1)
	lot(hedge, 119999, 1, 44, 35, 0, art1)
	b := lot(bird, 562000, 1, 46, 28, 19, art)

	// Одну вещь покупали по подсказке, а сотню реагентов купили пачкой и выставили по частям.
	w := a.wallet()
	w.Next = 2
	w.Purchases = []Purchase{{N: 1, ID: bird, Q: 4, Amount: 1, Buy: 400000, Target: 550000, Bought: 1},
		{N: 2, ID: re, Q: -1, Amount: 120, Buy: 60000, Target: 100000, Bought: 1}}

	all, fresh, err := a.seeLots(context.Background(), page, at)
	if err != nil || all != 8 || fresh != 8 {
		t.Fatal(all, fresh, err)
	}
	if n := len(w.Purchases); n != 9 {
		t.Fatal("покупок", n) // 8 лотов и 20 реагентов, которые ещё не выставлены
	}
	ends, cost := map[int64]bool{}, map[string]int64{}
	unknown, left := 0, 0
	for _, p := range w.Purchases {
		if p.List == 0 {
			left = p.Amount
			if p.ID != re || p.Buy != 10000 {
				t.Errorf("остаток %+v", p)
			}
			continue
		}
		if !p.Exact {
			t.Errorf("не нашёл на аукционе %+v", p)
		}
		ends[p.Ends] = true
		cost[p.ID] += p.Buy
		if p.NoCost {
			unknown++
		}
	}
	for _, l := range []Lot{r1, r2, r3, h1, h2, b} {
		if !ends[int64(l.End)] {
			t.Error("потерял лот", l)
		}
	}
	if left != 20 || unknown != 5 || cost[re] != 50000 || cost[bird] != 400000 || len(ends) != 8 {
		t.Error(left, unknown, cost, len(ends))
	}
	if p := w.Purchases[0]; p.N != 1 || p.Bonus != "a,b" || p.List != 562000 {
		t.Errorf("жар-птица %+v", p)
	}

	// Второй раз ничего нового.
	if all, fresh, _ := a.seeLots(context.Background(), page, at.Add(time.Second)); all != 8 || fresh != 0 || len(w.Purchases) != 9 {
		t.Error("задвоил", all, fresh, len(w.Purchases))
	}
	// Свои лоты к покупке не предлагаются и себе не мешают.
	scanNow(t, a, re)
	if n := len(a.st[re].lots); n != 253 {
		t.Error("свои среди чужих", n)
	}
	v := a.view()
	for _, h := range v.Wallet.Hold {
		if h.ID == re && h.List > 0 && (h.Cheaper != 250 || h.Best != 600) {
			t.Error("дешевле", h.Cheaper, h.Best)
		}
	}

	// Продали: лот пропал, а в истории есть продажа.
	find := func(l Lot) *Purchase {
		for i := range w.Purchases {
			if p := &w.Purchases[i]; p.Ends == int64(l.End) || (p.SoldAt > 0 && p.Sold == l.Buyout) {
				return p
			}
		}
		t.Fatal("нет покупки")
		return nil
	}
	m.drop(bird, b)
	m.sales[bird] = []Sale{{Price: 562000, Amount: 1, V: art, Time: stamp(time.Now().Add(-time.Minute))},
		{Price: 562000, Amount: 1, V: art, Time: stamp(at.Add(-2 * time.Hour))}}
	scanNow(t, a, bird)
	if p := find(b); p.SoldAt != 0 || p.Gone == 0 {
		t.Error("поспешил", p)
	}
	scanNow(t, a, bird)
	p := find(b)
	if p.SoldAt == 0 || !p.Auto || p.Net != 533900 || p.Mail != 533900 || w.mail() != 533900 || w.Balance != 1000000 {
		t.Errorf("продажа %+v, баланс %d", p, w.Balance)
	}
	if al := a.alerts[len(a.alerts)-1]; al.Head != "Продано" || al.Short == "" {
		t.Errorf("%+v", al)
	}
	// В игре список открыт давно, и проданное в нём ещё видно.
	if all, fresh, _ := a.seeLots(context.Background(), page, at); all != 7 || fresh != 0 || len(a.unseen(page.Lots, at)) != 0 {
		t.Error("проданный лот вернулся", all, fresh)
	}
	if a.unsell(p.N) != nil || w.Balance != 1000000 || p.SoldAt != 0 || p.List != 0 {
		t.Error("не вернулось", w.Balance)
	}

	// Сняли и выставили дешевле: это та же вещь, а не новая.
	m.drop(hedge, h1)
	n := find(h1).N
	l2 := lot(hedge, 99999, 1, 47, 0, 0, art1)
	again := pdaPage{Rows: 1, Lots: []pdaLot{{IDs: []string{hedge}, Rank: 1, Amount: 1, Price: 99999, Left: 47 * time.Hour}}}
	if all, fresh, _ := a.seeLots(context.Background(), again, at); all != 1 || fresh != 1 || find(l2).N != n {
		t.Error("переставленный лот", all, fresh, find(l2).N, n)
	}

	// Время вышло, никто не купил.
	m.drop(hedge, h2)
	q := find(h2)
	q.Ends = time.Now().Add(-time.Minute).UnixMilli()
	n = q.N
	scanNow(t, a, hedge)
	q.Gone -= int64(10 * time.Minute / time.Millisecond)
	scanNow(t, a, hedge)
	for _, p := range w.Purchases {
		if p.N == n && (p.List != 0 || p.SoldAt != 0) {
			t.Errorf("не вернулся %+v", p)
		}
	}
	if al := a.alerts[len(a.alerts)-1]; al.Head != "Лот вернулся" {
		t.Errorf("%+v", al)
	}
	// Сам вписал, за сколько брал.
	if a.setCost(n, 0) != nil || a.setCost(99, 5) == nil {
		t.Error("цена покупки")
	}
}

// TestLotFate: продано, вернулось и «не пойму» нельзя путать между собой.
func TestLotFate(t *testing.T) {
	a, m := lotsApp(t)
	re, plain, now := byName(t, "Реагенты"), Variant{Q: -1}, time.Now()
	a.track(re)
	w := a.wallet()
	put := func(n, price int64, exact bool, ends, live time.Duration) Lot {
		l := Lot{Buyout: price, Amount: 50, V: plain, End: stamp(now.Add(ends))}
		w.Purchases = append(w.Purchases, Purchase{N: n, ID: re, Q: -1, Amount: 50, Buy: 10000, Bought: 1, List: price,
			ListAt: now.Add(live - time.Hour).UnixMilli(), Live: now.Add(live).UnixMilli(), Ends: int64(l.End), Exact: exact})
		return l
	}
	get := func(n int64) *Purchase { return &w.Purchases[n-1] }
	// Барыч был выключен восемь часов. За это время первый лот купили, а после него
	// таких же вещей продали ещё полторы тысячи.
	put(1, 60000, true, 20*time.Hour, -8*time.Hour)
	put(2, 61000, true, 20*time.Hour, -8*time.Hour)  // сняли сами
	put(3, 62000, true, -2*time.Hour, -8*time.Hour)  // никто не взял
	put(4, 63000, false, -2*time.Hour, -8*time.Hour) // на аукционе его так и не увидели
	stay := put(5, 64000, true, 20*time.Hour, -8*time.Hour)
	m.lots[re] = []Lot{stay}
	for i := 0; i < 1500; i++ {
		m.sales[re] = append(m.sales[re], Sale{Price: 50000, Amount: 50, V: plain, Time: stamp(now.Add(-time.Duration(i) * 15 * time.Second))})
	}
	sold := now.Add(-7 * time.Hour)
	m.sales[re] = append(m.sales[re], Sale{Price: 60000, Amount: 50, V: plain, Time: stamp(sold)})
	scanNow(t, a, re)
	for i := range w.Purchases { // записи о продаже ждём несколько минут
		if p := &w.Purchases[i]; p.Gone > 0 {
			p.Gone -= int64(10 * time.Minute / time.Millisecond)
		}
	}
	scanNow(t, a, re)

	if p := get(1); p.SoldAt != sold.UnixMilli() || !p.Auto || p.Mail != 57000 {
		t.Errorf("проданный без нас: %+v", p)
	}
	if p := get(2); p.SoldAt != 0 || p.List != 0 || p.Unsure != 61000 {
		t.Errorf("пропал раньше срока: %+v", p)
	}
	if p := get(3); p.SoldAt != 0 || p.List != 0 || p.Unsure != 0 {
		t.Errorf("вернулся: %+v", p)
	}
	if p := get(4); p.SoldAt != 0 || p.List != 0 || p.Unsure != 63000 {
		t.Errorf("не видели ни разу: %+v", p)
	}
	if p := get(5); p.List != 64000 || p.Gone != 0 || time.Since(time.UnixMilli(p.Live)) > time.Minute {
		t.Errorf("стоит: %+v", p)
	}
	heads := map[string]int{}
	for _, al := range a.alerts {
		heads[al.Head]++
	}
	if heads["Продано"] != 1 || heads["Лот вернулся"] != 1 || len(a.alerts) != 2 {
		t.Error("сообщения", heads)
	}
	// Последняя продажа сверху, даже если купили вещь давным-давно.
	w.Purchases = append(w.Purchases, Purchase{N: 6, ID: re, Q: -1, Amount: 1, Buy: 1, Sold: 5, SoldAt: now.Add(-30 * time.Hour).UnixMilli()})
	if v := a.view().Wallet; len(v.Sold) != 2 || v.Sold[0].N != 1 || v.Mail != 57000 {
		t.Errorf("проданное: %+v", v)
	}
	if a.takeMail() != nil || get(2).Unsure != 0 || get(4).Unsure != 0 {
		t.Error("ответ принят, а вопрос остался")
	}
}

// TestMail: деньги с продажи лежат на почте, пока их не заберут, и не считаются дважды.
func TestMail(t *testing.T) {
	a, _ := lotsApp(t)
	w := a.wallet()
	start := func() { // два лота купили: на почте 95 000 и 47 500
		w.Known, w.Balance, w.Purchases, w.Capital = true, 1000000, nil, nil
		for i, price := range []int64{100000, 50000} {
			w.Purchases = append(w.Purchases, Purchase{N: int64(i + 1), ID: "x", Q: -1, Amount: 1, Buy: 40000, List: price, ListAt: 1})
			a.soldOut(&w.Purchases[i], int64(1000+i))
		}
	}
	check := func(what string, balance, mail, total int64) {
		t.Helper()
		if w.Balance != balance || w.mail() != mail || w.total() != total {
			t.Errorf("%s: в кармане %d, на почте %d, всего %d", what, w.Balance, w.mail(), w.total())
		}
	}
	start()
	check("продали", 1000000, 142500, 1142500)
	if al := a.alerts[len(a.alerts)-1]; !strings.Contains(al.Text, "На почте сейчас "+money(142500)) {
		t.Error(al.Text)
	}
	a.takeMail()
	check("забрал", 1142500, 0, 1142500)
	a.takeMail()
	check("нажал дважды", 1142500, 0, 1142500)
	a.unsell(1)
	check("не продал", 1047500, 0, 1087500)

	start()
	a.unsell(1)
	check("не продал, пока на почте", 1000000, 47500, 1087500)

	start()
	a.seeMoney(1142500)
	check("забрал, и это видно на экране", 1142500, 0, 1142500)

	start()
	a.seeMoney(900000)
	check("потратил, а почту не трогал", 900000, 142500, 1042500)
	a.takeMail()
	check("и забрал", 1042500, 0, 1042500)

	start()
	a.seeMoney(1500000) // пришло больше, чем лежало на почте: могли забрать и её
	check("пришло больше", 1500000, 142500, 1500000)
	a.takeMail()
	check("второй раз не прибавляем", 1500000, 0, 1500000)
}

// Аукцион может не ответить, а лот ещё не успеть появиться в списке. Тогда верим экрану.
func TestSeeLotsAlone(t *testing.T) {
	a, _ := lotsApp(t)
	page, _ := readLots(openPicture(t, "testdata/lots.png"))
	if all, fresh, err := a.seeLots(context.Background(), page, time.Now()); all != 8 || fresh != 8 || err != nil {
		t.Fatal(all, fresh, err)
	}
	bird := byName(t, "Жар-птица")
	for i := 0; i < 3; i++ {
		scanNow(t, a, bird)
	}
	seen := 0
	for _, p := range a.wallet().Purchases {
		if p.Exact || p.List == 0 || !p.NoCost {
			t.Errorf("%+v", p)
		}
		if p.ID == bird && p.Q == 4 {
			seen++
		}
	}
	if seen != 1 {
		t.Error("жар-птица красная, значит исключительная")
	}
	if a.wallet().earned() != 0 {
		t.Error("прибыль из ничего")
	}
}

// Двадцать пять лотов на трёх страницах, одинаковые выставлены с разницей в
// несколько секунд. Каждый должен записаться один раз, сколько ни листай.
func TestPages(t *testing.T) {
	a, m := lotsApp(t)
	re, start := byName(t, "Реагенты"), time.Now()
	var all []time.Duration
	for i := 0; i < 25; i++ {
		left := 40*time.Hour + time.Duration(i*4)*time.Second
		all = append(all, left)
		m.lots[re] = append(m.lots[re], Lot{Buyout: 50000, Amount: 50, V: Variant{Q: -1}, End: stamp(start.Add(left + 700*time.Millisecond))})
	}
	show := func(from, to int, at time.Time) (p pdaPage) {
		for _, left := range all[from:min(to, len(all))] {
			p.Lots = append(p.Lots, pdaLot{IDs: []string{re}, Rank: 1, Amount: 50, Price: 50000, Left: (left + 700*time.Millisecond - at.Sub(start)).Truncate(time.Second)})
		}
		p.Rows = len(p.Lots)
		return
	}
	at := start
	for round := 0; round < 3; round++ {
		for from := 0; from < 25; from += 5 { // листает так, что половина строк повторяется
			at = at.Add(1700 * time.Millisecond)
			p := show(from, from+10, at)
			if from > 0 || round > 0 {
				p.Lots = a.unseen(p.Lots, at)
			}
			if round > 0 && len(p.Lots) > 0 {
				t.Fatal("забыл, что уже записал", len(p.Lots))
			}
			if len(p.Lots) > 0 {
				if _, _, err := a.seeLots(context.Background(), p, at); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	ends := map[int64]bool{}
	for _, p := range a.listed("") {
		ends[p.Ends] = p.Exact
	}
	if n := len(a.listed("")); n != 25 || len(ends) != 25 {
		t.Error("записал", n, "разных", len(ends))
	}
}

// Вещи нет в базе: лот всё равно виден, а когда она в базе появится, он к ней привяжется.
func TestUnknownLot(t *testing.T) {
	a, _ := lotsApp(t)
	page := pdaPage{Rows: 1, Lots: []pdaLot{{IDs: []string{"?Кейс Ёлочки"}, Amount: 1, Price: 90000, Left: 5 * time.Hour, Pic: "AAAA"}}}
	at := time.Now()
	for i := 0; i < 2; i++ {
		if all, fresh, err := a.seeLots(context.Background(), page, at); all != 1 || fresh != 1-i || err != nil {
			t.Fatal(all, fresh, err)
		}
	}
	if len(a.unseen(page.Lots, at)) != 0 || a.st["?Кейс Ёлочки"] != nil {
		t.Error("новая вещь")
	}
	v := a.view()
	if h := v.Wallet.Hold; len(h) != 1 || h[0].Pic != "AAAA" || h[0].Checked || nameOf(h[0].ID) != "Кейс Ёлочки" {
		t.Errorf("%+v", h)
	}
	a.wallet().Purchases[0].ID = "?Жар-птица"
	a.learn()
	if p := a.wallet().Purchases[0]; p.ID != byName(t, "Жар-птица") || p.Pic != "" || p.Q != 0 {
		t.Errorf("%+v", p)
	}
}
