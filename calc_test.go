package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func init() {
	if err := loadItems(); err != nil {
		panic(err)
	}
}

var t0 = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func sales(n int, price int64, amount int32, v Variant) (out []Sale) {
	for i := 0; i < n; i++ {
		out = append(out, Sale{Amount: amount, Price: price, Time: stamp(t0.Add(-time.Duration(30+i*3) * time.Hour / 2)), V: v})
	}
	return
}
func lot(buy int64, amount int32, v Variant) Lot {
	return Lot{Amount: amount, Buyout: buy, End: stamp(t0.Add(10 * time.Hour)), V: v}
}

var opt = quoteOpts{Now: t0, Days: 3, Covered: 3, MinSales: 5}
var plain = Variant{Q: -1}

func TestProfit(t *testing.T) {
	// Продаётся по 100 000, лот за 80 000: 100 000 − 5 000 − 80 000 = 15 000
	ds := findDeals("x", []Lot{lot(80000, 1, plain), lot(110000, 1, plain), lot(120000, 1, plain)}, sales(20, 100000, 1, plain), opt, 5)
	if len(ds) != 1 || ds[0].Profit != 15000 || ds[0].Fee != 5000 || ds[0].Percent != 18.75 || ds[0].SellTotal != 100000 {
		t.Fatalf("%+v", ds)
	}
}

func TestCompetitorsLowerPrice(t *testing.T) {
	// Все остальные стоят 90 000, значит за 100 000 не продать
	ls := []Lot{lot(80000, 1, plain)}
	for i := 0; i < 6; i++ {
		ls = append(ls, lot(90000, 1, plain))
	}
	ds := findDeals("x", ls, sales(20, 100000, 1, plain), opt, 5)
	if len(ds) != 1 || ds[0].SellTotal != 90000 || !ds[0].Capped || ds[0].Profit != 5500 {
		t.Fatalf("%+v", ds)
	}
}

func TestVariantsNotMixed(t *testing.T) {
	rare, common := Variant{Q: 3, P: 5}, Variant{Q: 0}
	// Дешёвый обычный артефакт не выгоден только потому, что редкий дорогой
	if ds := findDeals("x", []Lot{lot(100000, 1, common)}, sales(30, 900000, 1, rare), opt, 5); len(ds) != 0 {
		t.Fatalf("%+v", ds)
	}
}

func TestStacks(t *testing.T) {
	// Поштучно 1000, пачкой по 700. Пачку за 60 000 нельзя считать по 1000 за штуку.
	h := append(sales(20, 1000, 1, plain), sales(20, 70000, 100, plain)...)
	ds := findDeals("x", []Lot{lot(60000, 100, plain)}, h, opt, 5)
	if len(ds) != 1 || ds[0].SellTotal != 70000 || ds[0].Profit != 6500 {
		t.Fatalf("%+v", ds)
	}
}

func TestJunkAndBlocked(t *testing.T) {
	h := append(sales(20, 100000, 1, plain), sales(8, 1, 1, plain)...)
	l := lot(80000, 1, plain)
	if ds := findDeals("x", []Lot{l}, h, opt, 5); len(ds) != 1 || ds[0].SellTotal != 100000 {
		t.Fatalf("продажи за рубль испортили цену: %+v", ds)
	}
	l.Blocked = true
	noBuyout := lot(0, 1, plain)
	ending := lot(80000, 1, plain)
	ending.End = stamp(t0.Add(time.Minute))
	if ds := findDeals("x", []Lot{l, noBuyout, ending}, h, opt, 5); len(ds) != 0 {
		t.Fatalf("%+v", ds)
	}
	if ds := findDeals("x", []Lot{lot(80000, 1, plain)}, sales(4, 100000, 1, plain), opt, 5); len(ds) != 0 {
		t.Fatalf("четырёх продаж мало, чтобы верить цене: %+v", ds)
	}
}

func TestSameLotsGetOwnKeys(t *testing.T) {
	ds := findDeals("x", []Lot{lot(50000, 1, plain), lot(50000, 1, plain), lot(120000, 1, plain), lot(120000, 1, plain), lot(120000, 1, plain), lot(120000, 1, plain), lot(120000, 1, plain)}, sales(20, 100000, 1, plain), opt, 5)
	if len(ds) != 2 || ds[0].Key == ds[1].Key {
		t.Fatalf("%+v", ds)
	}
}

// План всегда влезает в деньги, а на маленьких наборах сверяем его с полным перебором.
func TestPlan(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	worst := 1.0
	for n := 0; n < 300; n++ {
		var ds []Deal
		for i := 0; i < 12; i++ {
			b := int64(1000 + r.Intn(900000))
			ds = append(ds, Deal{ID: fmt.Sprint(i), Buy: b, Profit: int64(float64(b) * (.05 + r.Float64()*.5)), Hours: r.Float64() * 60})
		}
		cash := int64(20000 + r.Intn(3000000))
		var sum int64
		got := pickPlan(ds, cash)
		seen := map[int]bool{}
		for _, i := range got {
			if seen[i] {
				t.Fatal("лот взят дважды")
			}
			seen[i] = true
			sum += ds[i].Buy
		}
		if sum > cash || len(got) > planMax {
			t.Fatalf("потратили %d из %d, лотов %d", sum, cash, len(got))
		}
		k := knapsack(ds, cash, cash)
		best := 0.0
		for m := 0; m < 1<<12; m++ {
			var c int64
			var s float64
			cnt := 0
			for i := range ds {
				if m>>i&1 == 1 {
					c += ds[i].Buy
					s += score(ds[i])
					cnt++
				}
			}
			if c <= cash && cnt <= planMax && s > best {
				best = s
			}
		}
		if best > 0 {
			if q := planScore(ds, k) / best; q < worst {
				worst = q
			}
		}
	}
	if worst < .9 {
		t.Fatalf("план хуже лучшего: %.3f", worst)
	}
	t.Logf("худший план против полного перебора: %.3f", worst)
	if pickPlan(nil, 100) != nil || pickPlan([]Deal{{Buy: 10, Profit: 5}}, 0) != nil {
		t.Fatal("пустые случаи")
	}
}

// Поддельный аукцион с тем же форматом ответа, что у настоящего.
func fakeAPI(t *testing.T, hits *int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		if r.Header.Get("Client-Id") != "1" || r.Header.Get("Client-Secret") != "ok" {
			w.WriteHeader(401)
			w.Write([]byte(`{"title":"Unauthorized"}`))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/RU/auction/busy/") && *hits < 2 {
			w.Header().Set("X-Ratelimit-Reset", fmt.Sprint(time.Now().Add(300*time.Millisecond).UnixMilli()))
			w.WriteHeader(429)
			return
		}
		if r.URL.Query().Get("additional") != "true" || r.URL.Query().Get("limit") != "200" {
			w.WriteHeader(400)
			return
		}
		now := time.Now().UTC()
		if strings.HasSuffix(r.URL.Path, "/lots") {
			fmt.Fprintf(w, `{"total":3,"lots":[
			{"itemId":"9nd0","amount":1,"startPrice":100,"currentPrice":null,"buyoutPrice":0,"startTime":"2026-02-01T12:00:00Z","endTime":"%[1]s","additional":{}},
			{"itemId":"9nd0","amount":1,"startPrice":1,"currentPrice":11,"buyoutPrice":70000,"startTime":"2026-02-01T12:00:00Z","endTime":"%[1]s","additional":{"qlt":2,"ptn":5,"bonus_properties":["B","A"],"stats_random":0.3}},
			{"itemId":"9nd0","amount":1,"startPrice":1,"buyoutPrice":70000,"startTime":"2026-02-01T12:00:00Z","endTime":"%[1]s"}]}`, now.Add(9*time.Hour).Format(time.RFC3339))
			return
		}
		var ps []map[string]any
		for i := 0; i < 40; i++ {
			ps = append(ps, map[string]any{"amount": 1, "price": 100000, "time": now.Add(-time.Duration(i) * time.Hour).Format(time.RFC3339Nano),
				"additional": map[string]any{"qlt": 2, "ptn": 5, "bonus_properties": []string{"A", "B"}}})
		}
		json.NewEncoder(w).Encode(map[string]any{"total": 40, "prices": ps})
	}))
}

func TestAPI(t *testing.T) {
	hits := 0
	srv := fakeAPI(t, &hits)
	defer srv.Close()
	ctx := context.Background()
	l := &limiter{budget: 190, window: time.Minute}
	bad := newAPI(srv.URL, "RU", "1", "нет", l)
	if _, _, err := bad.Lots(ctx, "9nd0", 0); err != errKey {
		t.Fatal(err)
	}
	a := newAPI(srv.URL, "RU", "1", "ok", l)
	lots, total, err := a.Lots(ctx, "9nd0", 0)
	if err != nil || total != 3 || len(lots) != 3 {
		t.Fatal(err, total, lots)
	}
	if lots[0].Bid != 0 || lots[1].Bid != 11 || lots[2].Bid != 0 {
		t.Fatalf("ставки %+v", lots)
	}
	if lots[1].V != (Variant{Q: 2, P: 5, Bonus: bonusOf("A,B")}) || lots[2].V != (Variant{Q: 0}) {
		t.Fatalf("%+v", lots)
	}
	s, covered, err := fetchSales(ctx, a, "9nd0", 3, 2)
	if err != nil || len(s) != 40 || covered != 3 {
		t.Fatal(err, len(s), covered)
	}
	ds := findDeals("9nd0", lots, s, quoteOpts{Now: time.Now(), Days: 3, Covered: covered, MinSales: 5}, 5)
	if len(ds) != 1 || ds[0].Profit != 25000 || ds[0].Q != 2 {
		t.Fatalf("%+v", ds)
	}
	hits = 0
	begin := time.Now()
	if _, _, err := a.Lots(ctx, "busy", 0); err != nil || time.Since(begin) < 250*time.Millisecond {
		t.Fatal("после 429 надо подождать и повторить", err, time.Since(begin))
	}
}

func TestLimiter(t *testing.T) {
	l := &limiter{budget: 5, window: 300 * time.Millisecond}
	begin := time.Now()
	for i := 0; i < 11; i++ {
		l.wait(context.Background())
	}
	if d := time.Since(begin); d < 600*time.Millisecond || d > 900*time.Millisecond {
		t.Fatal(d)
	}
	l = &limiter{budget: 100, window: time.Second, spare: 10, gap: 30 * time.Millisecond}
	begin = time.Now()
	for i := 0; i < 6; i++ {
		l.wait(context.Background())
	}
	if d := time.Since(begin); d < 145*time.Millisecond {
		t.Fatal("обход должен идти ровно", d)
	}
	begin = time.Now()
	for i := 0; i < 20; i++ {
		l.wait(urgent(context.Background()))
	}
	if d := time.Since(begin); d > 30*time.Millisecond {
		t.Fatal("кнопки должны проходить без очереди", d)
	}
}

// TestDear: запрос о своём лоте не стоит в общей очереди, но и лимит не ломает.
func TestDear(t *testing.T) {
	l := &limiter{budget: 10, window: time.Hour, spare: 4, gap: time.Hour}
	try := func(ctx context.Context) bool {
		ctx, stop := context.WithTimeout(ctx, 20*time.Millisecond)
		defer stop()
		return l.wait(ctx) == nil
	}
	all, own, button := context.Background(), dear(context.Background()), urgent(context.Background())
	if !try(all) || try(all) {
		t.Fatal("обход должен идти ровно")
	}
	for i := 0; i < 7; i++ {
		if !try(own) {
			t.Fatal("свой лот ждёт в общей очереди", i)
		}
	}
	if try(own) || !try(button) || !try(button) || try(button) {
		t.Error("запас для кнопок съели свои лоты, или лимит превышен")
	}

	// В общей очереди идут по порядку: кто раньше встал, тот раньше и прошёл.
	l = &limiter{budget: 1000, window: time.Hour, gap: 2 * time.Millisecond}
	l.wait(all)
	l.line = make(chan struct{}, 1)
	l.line <- struct{}{} // первый в очереди пока занят
	order := make(chan int, 20)
	for i := 0; i < 20; i++ {
		up := make(chan bool)
		go func() { close(up); l.wait(all); order <- i }()
		<-up
		time.Sleep(5 * time.Millisecond) // чтобы встали именно в этом порядке
	}
	<-l.line
	late := 0
	for i := 0; i < 20; i++ {
		if n := <-order; n > i+5 || n < i-5 {
			late++
		}
	}
	if late > 0 {
		t.Error("обогнали очередь:", late)
	}
}

func TestLimitsTold(t *testing.T) {
	a := newApp(t.TempDir(), "")
	m := newAPI("http://127.0.0.1:1", "RU", "1", "x", a.lim)
	if v := a.lim.view(time.Now()); v != (limitView{}) {
		t.Fatal(v)
	}
	say := func(limit, left string, reset time.Time) {
		h := http.Header{}
		h.Set("X-Ratelimit-Limit", limit)
		h.Set("X-Ratelimit-Remaining", left)
		h.Set("X-Ratelimit-Reset", fmt.Sprint(reset.UnixMilli()))
		m.readLimits(h, 200)
	}
	now := time.Now()
	gap := a.lim.gap
	a.lim.wait(context.Background())
	say("400", "150", now.Add(30*time.Second))
	if v := a.lim.view(time.Now()); v != (limitView{Max: 200, Left: 75, Used: 1}) {
		t.Fatal(v)
	}
	if a.lim.budget != 190 || a.lim.gap < gap-5*time.Millisecond || a.lim.gap > gap+5*time.Millisecond {
		t.Fatal("обычный лимит не должен менять скорость", a.lim.budget, a.lim.gap)
	}
	if v := a.lim.view(now.Add(31 * time.Second)); v.Left != 200 {
		t.Fatal("минута прошла, счётчик должен обнулиться", v)
	}
	say("800", "700", now.Add(30*time.Second))
	if a.lim.budget != 390 || a.lim.gap > 170*time.Millisecond {
		t.Fatal("разрешили больше, а быстрее не стало", a.lim.budget, a.lim.gap)
	}
	say("100", "90", now.Add(30*time.Second))
	if a.lim.budget != 40 || a.lim.gap < time.Second {
		t.Fatal("разрешили меньше, а медленнее не стало", a.lim.budget, a.lim.gap)
	}
	say("5", "3", now.Add(30*time.Second)) // чепуху не слушаем, но паузу держим
	if a.lim.budget != 40 || !a.lim.pause.After(now) {
		t.Fatal(a.lim.budget, a.lim.pause)
	}
}

func TestWallet(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.market = newDemo(1)
	a.st = map[string]*itemState{"9nd0": {id: "9nd0", scanned: time.Now(), deals: []Deal{{Key: "k", ID: "9nd0", Buy: 1500000, SellTotal: 2000000, Amount: 1}, {Key: "z", ID: "9nd0", Buy: 9000000, Amount: 1}}}}
	a.order = []string{"9nd0"}
	if a.wallet().Balance != 2000000 || a.spendable() != 1800000 {
		t.Fatal(a.wallet())
	}
	if _, err := a.buy("z"); err == nil {
		t.Fatal("купил на деньги, которых нет")
	}
	n, err := a.buy("k")
	if err != nil || a.wallet().Balance != 500000 || a.wallet().invested() != 1500000 {
		t.Fatal(err, a.wallet())
	}
	if _, err := a.buy("k"); err == nil {
		t.Fatal("один лот куплен дважды")
	}
	if n != "1" || a.unbuy(1) != nil || a.wallet().Balance != 2000000 {
		t.Fatal("отмена покупки")
	}
	a.buy("k")
	gain, err := a.sell(2, 2000000)
	if err != nil || gain != "400000" || a.wallet().Balance != 2400000 || a.wallet().earned() != 400000 {
		t.Fatal(gain, err, a.wallet())
	}
	if _, err := a.sell(2, 5); err == nil {
		t.Fatal("продал дважды")
	}
	b := loadConfig(a.dir + "/config.json")
	if b.Wallets["demo"].Balance != 2400000 || len(b.Wallets["demo"].Purchases) != 1 {
		t.Fatal("после перезапуска кошелёк потерялся")
	}
}

func TestAutoMin(t *testing.T) {
	for in, want := range map[int64]int64{0: 300, 50000: 500, 1800000: 18000, 5e9: 200000} {
		if got := autoMinProfit(in, true); got != want {
			t.Errorf("%d: %d, ждал %d", in, got, want)
		}
	}
}

func TestDiscordMessage(t *testing.T) {
	var got map[string]any
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n++; n == 1 {
			w.Header().Set("Retry-After", "0.2")
			w.WriteHeader(429)
			return
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	d := Deal{ID: "9nd0", Q: 3, P: 5, Amount: 1, Buy: 1500000, SellTotal: 2000000, SellUnit: 2000000, Profit: 400000, Percent: 26.7}
	if err := sendDiscord(context.Background(), srv.URL, "", []card{dealEmbed(d)}); err != nil {
		t.Fatal(err)
	}
	e := got["embeds"].([]any)[0].(map[string]any)
	if e["title"] != "Призрачный кристалл, редкий +5" || !strings.HasSuffix(e["thumbnail"].(map[string]any)["url"].(string), "/icons/artefact/electrophysical/9nd0.png") {
		t.Fatal(e)
	}
	for s, ok := range map[string]bool{"https://discord.com/api/webhooks/1/a": true, "http://discord.com/api/webhooks/1/a": false,
		"https://evil.com/api/webhooks/1/a": false, "https://discord.com.evil.com/api/webhooks/1": false, "привет": false} {
		if validWebhook(s) != ok {
			t.Error(s)
		}
	}
}

func TestBoughtLotIsNotCompetitor(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.restart()
	a.cancel()
	for i := 0; i < 100; i++ {
		a.mu.Lock()
		for _, s := range a.st {
			if len(s.deals) == 0 {
				continue
			}
			d, n := s.deals[0], len(s.lots)
			a.wallet().Balance = 1e12
			a.mu.Unlock()
			if _, err := a.buy(d.Key); err != nil || len(s.lots) != n-1 {
				t.Fatal(err, n, len(s.lots))
			}
			return
		}
		a.mu.Unlock()
		a.restart()
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal("в демо не нашлось сделок")
}

// У первого адреса чужой сертификат, второй не слушает запрос, третий нормальный.
func TestHostFallback(t *testing.T) {
	hits := 0
	good := fakeAPI(t, &hits)
	defer good.Close()
	badCert := httptest.NewTLSServer(http.NotFoundHandler())
	defer badCert.Close()
	lazy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		end := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
		one := `{"amount":1,"buyoutPrice":5,"endTime":"` + end + `","startTime":"` + end + `"}`
		fmt.Fprintf(w, `{"total":300,"lots":[%s]}`, strings.TrimSuffix(strings.Repeat(one+",", 20), ","))
	}))
	defer lazy.Close()
	ctx := context.Background()
	l := &limiter{budget: 190, window: time.Minute}

	a := newAPI(badCert.URL+","+lazy.URL+","+good.URL, "RU", "1", "ok", l)
	lots, total, err := a.Lots(ctx, "9nd0", 0)
	if err != nil || total != 3 || len(lots) != 3 || a.Partial() {
		t.Fatal(err, total, len(lots), a.Partial())
	}
	before := hits
	a.Lots(ctx, "9nd0", 0)
	if hits != before+1 {
		t.Fatal("должен сразу идти на рабочий адрес")
	}

	a = newAPI(badCert.URL+","+lazy.URL, "RU", "1", "ok", l)
	if lots, _, err := a.Lots(ctx, "9nd0", 0); err != nil || len(lots) != 20 || !a.Partial() {
		t.Fatal("неполный адрес лучше никакого", err, len(lots), a.Partial())
	}
	a = newAPI(badCert.URL, "RU", "1", "ok", l)
	if _, _, err := a.Lots(ctx, "9nd0", 0); err != errCert {
		t.Fatal(err)
	}
	a = newAPI("http://127.0.0.1:1,"+badCert.URL, "RU", "1", "ok", l)
	if _, _, err := a.Lots(ctx, "9nd0", 0); err != errCert {
		t.Fatal(err)
	}
	a = newAPI("http://127.0.0.1:1", "RU", "1", "ok", l)
	if _, _, err := a.Lots(ctx, "9nd0", 0); err != errOffline {
		t.Fatal(err)
	}
	a = newAPI("http://127.0.0.1:1,"+good.URL, "RU", "1", "нет", l)
	if _, _, err := a.Lots(ctx, "9nd0", 0); err != errKey {
		t.Fatal(err)
	}
}

func TestOverlayDrawsEveryState(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.market = newDemo(1)
	long := Deal{Key: "a", ID: "9nd0", Q: 5, P: 15, Amount: 300, Buy: 999999999, SellUnit: 1234567, SellTotal: 1999999999, Profit: 888888888, Percent: 88, Afford: true, Rough: true}
	many := []Deal{long}
	for i := 0; i < 20; i++ {
		d := long
		d.Key = fmt.Sprint(i)
		many = append(many, d)
	}
	lots := []holding{{Purchase: Purchase{ID: "9nd0", Q: 2, Amount: 1, List: 5000, Ends: 1}, Cheaper: 3, Best: 4000}}
	farm := []farmPrice{}
	for i := 0; i < 24; i++ {
		lots = append(lots, holding{Purchase: Purchase{ID: "y7po", Q: -1, Amount: 50, List: 999999999, NoCost: true}, NowNet: 1 << 30})
		farm = append(farm, farmPrice{ID: "y7po", Now: 1234567890, Usual: 1000000000, Percent: float64(i)})
	}
	worth := &worthView{}
	for i := 0; i < 24; i++ {
		worth.Items = append(worth.Items, worthItem{ID: "gn975", Also: []string{"gn976"}, Q: -1, Rank: "master", Amount: 1 << 20, Done: true, Unit: 1 << 40, Total: 1 << 50, Net: 1 << 50, Verdict: "wait", Brief: "подожди, дешевле обычного на 25%"},
			worthItem{Rank: "legend", Done: true, Verdict: "unknown", Brief: "не узнал, в базе такой нет"}, worthItem{ID: "9nd0", Q: 5})
	}
	for name, m := range map[string]*overlayModel{
		"оценка":         {st: stateView{Worth: worth, Wallet: walletView{Hold: lots}}, tab: tabWorth, key: "Alt+B", pick: "Ctrl+Alt+B", skip: 3},
		"оценка пустая":  {tab: tabWorth, key: "Alt+B"},
		"оценка смотрит": {st: stateView{Worth: &worthView{Look: true}}, tab: tabWorth, key: "Alt+B", pick: "Ctrl+Alt+B"},
		"оценка ошибка":  {st: stateView{Worth: &worthView{Err: errNoGrid.Error()}}, tab: tabWorth, key: "Alt+B"},
		"много лотов":    {st: stateView{Wallet: walletView{Hold: lots}}, tab: tabSell, key: "F8"},
		"много фарма":    {st: stateView{FarmAll: farm, Stash: farm}, tab: tabFarm, key: "Alt+B", skip: 5},
		"фарма нет":      {tab: tabFarm, key: "Alt+B"},
		"пусто":          {st: stateView{}, key: "F8"},
		"нищий":          {st: stateView{Deals: []Deal{{ID: "нет такого", Buy: 5}}, Wallet: walletView{Known: true}}, key: "F8"},
		"заточка":        {st: stateView{Sharps: []Deal{{Key: "z", ID: "9nd0", Q: 2, Buy: 5, To: 15, Afford: true}}, FarmUp: []farmTip{{Stash: true}}}, key: "Alt+B", tab: tabSharp},
		"фарм":           {st: stateView{FarmUp: []farmTip{{farmPrice: farmPrice{ID: "gn975", Now: 1234567890, Percent: 120}}}}, key: "Alt+B"},
		"лоты":           {st: stateView{Deals: many}, key: "Alt+B", sel: "15", copied: true},
		"продажа":        {st: stateView{Wallet: walletView{Hold: []holding{{Purchase: Purchase{ID: "9nd0", Q: 9, P: 5, Amount: 0, Buy: 100}, NowNet: 5}}}}, tab: tabSell, key: "Alt+B"},
	} {
		for _, s := range []float64{1, 1.25, 2} {
			img, hits := drawOverlay(m, s)
			if img.Rect.Dx() != int(overW*s+.999) || len(hits) == 0 {
				t.Error(name, img.Rect)
			}
			for _, h := range hits {
				if !h.r.In(img.Rect) {
					t.Errorf("%s: кнопка %s за краем: %v из %v", name, h.action, h.r, img.Rect)
				}
			}
		}
	}
	// Двадцать пять лотов в окошко не влезают, но пролистать можно все.
	m := &overlayModel{st: stateView{Wallet: walletView{Hold: lots}}, tab: tabSell}
	if drawOverlay(m, 1); m.skip != 0 || m.selling()[0].Cheaper != 3 {
		t.Error("перебитый лот должен быть сверху")
	}
	for i := 0; i < 40; i++ {
		m.move(1)
		drawOverlay(m, 1)
	}
	if m.skip != 25-overRows-2 {
		t.Error("пролистал до", m.skip)
	}
	// На любом экране окошко занимает меньше половины высоты.
	for _, high := range []float64{768, 1080, 1440, 2160} {
		for _, s := range []float64{.6, .9, 1, high / 1080} {
			for tab := range 5 {
				m := &overlayModel{st: stateView{Deals: many, Sharps: many, FarmAll: farm, Stash: farm, Worth: worth, Wallet: walletView{Hold: lots}}, tab: tab, key: "Alt+B", room: high * overPart / s}
				img, _ := drawOverlay(m, s)
				if part := float64(img.Rect.Dy()) / high; part > overPart+.01 && (high > 1000 || part > .55) {
					t.Errorf("вкладка %d, экран %.0f, размер %.2f: окошко на %.0f%% экрана", tab, high, s, part*100)
				}
			}
		}
	}
	m = &overlayModel{st: stateView{Deals: many}, key: "Alt+B", room: 480}
	for i := 0; i < 30; i++ {
		m.move(1)
		_, hits := drawOverlay(m, 1)
		seen := false
		for _, h := range hits {
			seen = seen || h.action == "pick" && h.arg == m.sel
		}
		if !seen {
			t.Fatal("выбранный лот не виден", i, m.sel)
		}
	}
	if m.sel != "19" {
		t.Fatal(m.sel)
	}
}

// TestPacks: настоящий случай. Барыч предложил 40 штук за 511 982 и велел выставить
// за 676 000, а рядом лежали 50 штук за 610 000 и 659 000.
func TestPacks(t *testing.T) {
	h := append(sales(40, 169000, 10, plain), sales(40, 610000, 50, plain)...)
	h = append(h, sales(20, 16490, 1, plain)...)
	market := []Lot{lot(511982, 40, plain), lot(169900, 10, plain), lot(174990, 10, plain), lot(610000, 50, plain), lot(646442, 50, plain), lot(659000, 50, plain)}
	if ds := findDeals("x", market, h, opt, 5); len(ds) != 0 {
		t.Fatalf("%+v", ds)
	}
	if q, ok := quoteLot(market[0], 0, market, h, opt); !ok || q.Sell > 12200 {
		t.Errorf("40 штук оценил по %v", q.Sell)
	}
	// Десяток по дешёвке это по-прежнему сделка, и продавать его надо по цене десятка.
	market[0] = lot(130000, 10, plain)
	if ds := findDeals("x", market, h, opt, 5); len(ds) != 1 || ds[0].SellTotal != 169000 {
		t.Errorf("%+v", ds)
	}
	// Пачек по 25 не продавали. Судим по тем, что больше, и не дороже полусотни целиком.
	if q, ok := quoteLot(lot(250000, 25, plain), -1, market, h, opt); !ok || !q.Rough || q.Sell > 12200 {
		t.Errorf("25 штук: %+v %v", q, ok)
	}
	// А если крупные вдруг подешевели, мелкую пачку за те же деньги не возьмут.
	market = append(market, lot(150000, 50, plain))
	if q, _ := quoteLot(market[0], 0, market, h, opt); q.Sell > 14250 {
		t.Errorf("десяток дороже полусотни: %+v", q)
	}
	for _, x := range []struct {
		a, b int32
		want bool
	}{{1, 1, true}, {1, 2, false}, {2, 3, true}, {10, 16, true}, {10, 40, false}, {50, 40, true}, {50, 49, true}, {100, 200, false}} {
		if samePack(x.a, x.b) != x.want || samePack(x.b, x.a) != x.want {
			t.Error(x)
		}
	}
}
