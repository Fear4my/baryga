package main

import (
	"context"
	"slices"
	"testing"
	"time"
)

// fewLots это аукцион с одним предметом. Лоты на нём можно менять на ходу.
type fewLots struct {
	lots  []Lot
	sales []Sale
}

func (m *fewLots) Lots(_ context.Context, _ string, off int) ([]Lot, int, error) {
	return slices.Clone(m.lots[min(off, len(m.lots)):]), len(m.lots), nil
}

func (m *fewLots) History(_ context.Context, _ string, off int) ([]Sale, int, error) {
	return slices.Clone(m.sales[min(off, len(m.sales)):]), len(m.sales), nil
}

func (m *fewLots) Universe() []string { return nil }
func (m *fewLots) Demo() bool         { return false }

// TestBuyAfterLotIsGone: купил в игре, Барыч успел перепроверить предмет и лота
// уже не увидел, и только потом человек нажал «Купил».
func TestBuyAfterLotIsGone(t *testing.T) {
	var id string
	for _, it := range items {
		if it.Cat == "ammo" && it.Odd == 0 {
			id = it.ID
			break
		}
	}
	now := time.Now()
	m := &fewLots{lots: []Lot{{Buyout: 60000, Amount: 1, End: stamp(now.Add(20 * time.Hour)), V: Variant{Q: -1}}}}
	for i := 0; i < 10; i++ {
		m.lots = append(m.lots, Lot{Buyout: int64(100000 + i*1000), Amount: 1, End: stamp(now.Add(30 * time.Hour)), V: Variant{Q: -1}})
	}
	for i := 0; i < 90; i++ {
		m.sales = append(m.sales, Sale{Price: 100000, Amount: 1, Time: stamp(now.Add(-time.Duration(i) * 30 * time.Minute)), V: Variant{Q: -1}})
	}
	a := newApp(t.TempDir(), "")
	s := &itemState{id: id}
	a.market, a.started, a.st, a.order = m, now, map[string]*itemState{id: s}, []string{id}
	a.seeMoney(357177)
	scan := func() {
		t.Helper()
		if err := a.scan(context.Background(), s, a.gen, false); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	if len(s.deals) == 0 || s.deals[0].Buy != 60000 {
		t.Fatal("дешёвый лот не нашёлся", s.deals)
	}
	key := s.deals[0].Key

	m.lots = m.lots[1:]
	scan()
	if slices.ContainsFunc(s.deals, func(d Deal) bool { return d.Key == key }) {
		t.Fatal("лота уже нет, а мы его предлагаем")
	}
	if _, err := a.buy(key); err != nil {
		t.Fatal("купленное не попало в покупки:", err)
	}
	w := a.wallet()
	if h := a.view().Wallet.Hold; len(h) != 1 || h[0].ID != id || h[0].Buy != 60000 || h[0].Target == 0 || w.Balance != 297177 {
		t.Fatal(h, w.Balance)
	}
	if _, err := a.buy(key); err == nil {
		t.Fatal("один лот записан дважды")
	}
	if a.unbuy(1) != nil || w.Balance != 357177 {
		t.Fatal("отмена покупки", w.Balance)
	}
	if _, err := a.buy("не было такого"); err == nil {
		t.Fatal("записали лот, которого не видели")
	}
	// Помним такие лоты час, потом забываем.
	s.past[0].at = now.Add(-2 * pastLife)
	scan()
	if len(s.past) != 0 {
		t.Fatal("старое не забылось", s.past)
	}
}

// TestBuyTwoThenPress: купил в игре две вещи подряд, Барыч увидел на экране уже
// новый баланс, и только потом человек отметил обе.
func TestBuyTwoThenPress(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.market = newAPI("http://127.0.0.1:1", "RU", "1", "2", a.lim)
	a.st = map[string]*itemState{"9nd0": {id: "9nd0", deals: []Deal{{Key: "a", ID: "9nd0", Buy: 150000, Amount: 1},
		{Key: "b", ID: "9nd0", Buy: 200000, Amount: 1}, {Key: "c", ID: "9nd0", Buy: 100000, Amount: 1}}}}
	a.seeMoney(357177)
	a.seeMoney(7177)
	for _, key := range []string{"a", "b"} {
		if _, err := a.buy(key); err != nil {
			t.Fatal(key, err)
		}
	}
	if w := a.wallet(); w.Balance != 7177 || w.invested() != 350000 {
		t.Fatal("деньги вычли дважды", w.Balance, w.invested())
	}
	if _, err := a.buy("c"); err == nil {
		t.Fatal("купил на деньги, которых нет")
	}
}

// TestOverlayKeepsPicked: пока человек покупал в игре, лот пропал из списка.
// Кнопка «Купил» должна остаться у него, а не перескочить на соседний.
func TestOverlayKeepsPicked(t *testing.T) {
	deal := func(key string) Deal {
		return Deal{Key: key, ID: "9nd0", Q: 2, Amount: 1, Buy: 150000, SellTotal: 200000, Afford: true}
	}
	m := &overlayModel{st: stateView{Deals: []Deal{deal("a"), deal("b"), deal("c")}}, key: "Alt+B"}
	button := func() string {
		_, hits := drawOverlay(m, 1)
		for _, h := range hits {
			if h.action == "buy" {
				return h.arg
			}
		}
		return ""
	}
	m.choose(deal("b"))
	if got := button(); got != "b" || m.lost {
		t.Fatal(got, m.lost)
	}
	m.st.Deals = []Deal{deal("a"), deal("c")}
	if got := button(); got != "b" || !m.lost {
		t.Fatal("лот пропал, и кнопка перескочила на", got)
	}
	// Баланс уже уменьшился: лот в списке есть, но стал не по карману.
	poor := deal("b")
	poor.Afford = false
	m.st.Deals = []Deal{deal("a"), poor}
	if got := button(); got != "b" {
		t.Fatal("не по карману, и кнопка перескочила на", got)
	}
	// На других вкладках ему делать нечего.
	m.tab = tabSharp
	if len(m.buyable()) != 0 {
		t.Fatal("лот на перепродажу попал в заточку")
	}
	m.tab = tabBuy
	m.st.Wallet.Hold = []holding{{Purchase: Purchase{DealKey: "b"}}}
	if got := button(); got != "a" {
		t.Fatal("уже записан, а его всё ещё предлагают", got)
	}
}
