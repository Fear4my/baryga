package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestWanted(t *testing.T) {
	now := time.Now()
	var sales []Sale
	sell := func(q, p int16, price int64, n int) {
		for i := 0; i < n; i++ {
			sales = append(sales, Sale{Amount: 1, Price: price, V: Variant{Q: q, P: p}, Time: stamp(now.Add(-time.Duration(i*13*24/n) * time.Hour))})
		}
	}
	sell(2, 15, 3000000, 42) // три в день
	sell(1, 15, 900000, 14)  // раз в день
	sell(1, 0, 50000, 10)
	sell(1, 10, 400000, 8)
	sell(1, 10, 1, 5) // передали между своими за рубль
	stock := map[kind]int{{2, 15}: 20, {1, 0}: 300}
	got := wantedKinds(sales, stock, 14, now)
	if d := got[kind{2, 15}]; d.Day != 3 || d.Grade != "hot" {
		t.Errorf("+15: %+v", d)
	}
	if d := got[kind{1, 15}]; d.Day != 1 || d.Grade != "ok" {
		t.Errorf("раз в день: %+v", d)
	}
	if d := got[kind{1, 10}]; d.Day != 8./14 || d.Grade != "ok" {
		t.Errorf("+10: %+v", d)
	}
	if d, ok := got[kind{1, 0}]; ok {
		t.Errorf("продаётся, но завалено: %+v", d)
	}
	if len(got) != 3 {
		t.Errorf("%+v", got)
	}
	// Не видно всех лотов, значит, судим только по продажам.
	if d := wantedKinds(sales, nil, 14, now)[kind{2, 15}]; d.Grade != "hot" {
		t.Errorf("%+v", d)
	}
}

// TestArtPicks: во вкладку попадают только выгодные лоты и только на то, что берут.
func TestArtPicks(t *testing.T) {
	now := time.Now()
	var sales []Sale
	put := func(q, p int16, price int64, perDay float64) {
		for h := 1.0; h < 14*24; h += 24 / perDay {
			sales = append(sales, Sale{Price: price, Amount: 1, V: Variant{Q: q, P: p}, Time: stamp(now.Add(-time.Duration(h * float64(time.Hour))))})
		}
	}
	put(1, 0, 100_000, 10)   // берут хорошо
	put(1, 15, 1_000_000, 3) // и точат
	put(0, 0, 30_000, 20)    // обычный: берут, но не носят
	put(5, 0, 200_000, 20)   // берут, но точат одну из двадцати
	put(5, 15, 1_500_000, 1)
	put(3, 15, 9_000_000, 1) // дорогой, продаётся раз в день: за три дня продаж мало
	put(2, 0, 100_000, .1)   // никому не нужен
	put(4, 0, 100_000, 3)    // берут, но завален
	lot := func(q, p int16, price int64) Lot {
		return Lot{Buyout: price, Amount: 1, V: Variant{Q: q, P: p}, End: stamp(now.Add(20 * time.Hour))}
	}
	lots := []Lot{lot(1, 0, 60_000), lot(1, 0, 101_000), lot(3, 15, 6_000_000), lot(2, 0, 10_000), lot(0, 0, 10_000), lot(0, 0, 30_000), lot(5, 0, 100_000), lot(5, 0, 200_000)}
	for i := 0; i < 90; i++ {
		lots = append(lots, lot(4, 0, 50_000+int64(i)*2000))
	}
	var fresh []Sale
	for _, s := range sales {
		if s.Time.Age(now) < 72*time.Hour {
			fresh = append(fresh, s)
		}
	}
	quick := findDeals("9nd0", lots, fresh, quoteOpts{Now: now, Days: 3, Covered: 3, MinSales: 5}, 5)
	got := map[string]Deal{}
	for _, d := range artPicks("9nd0", lots, quick, sales, countLots(lots), 14, 5, 5, now) {
		if d.Profit <= 0 {
			t.Errorf("%+v", d)
		}
		got[itoa(int64(d.Q))+"+"+itoa(int64(d.P))+">"+itoa(int64(d.To))] = d
	}
	if len(got) != 2 || got["1+0>0"].Buy != 60_000 || got["3+15>0"].Buy != 6_000_000 {
		t.Errorf("%+v", got)
	}
}

// TestArtTab: на вкладке лежит то, что перепродают как есть, с прибылью не ниже
// заданной. Лоты под заточку туда не попадают, даже если они остались в памяти.
func TestArtTab(t *testing.T) {
	dir := t.TempDir()
	mk := func() *App {
		a := newApp(dir, "http://127.0.0.1:1")
		a.cfg.ClientID, a.cfg.Secret, a.cfg.Paused = "1", "x", true
		a.restart()
		t.Cleanup(func() { a.mu.Lock(); a.cancel(); a.mu.Unlock() })
		return a
	}
	a := mk()
	now := time.Now()
	pick := func(key string, p, to int, percent float64) Deal {
		return Deal{Key: key, ID: "kqgy", Q: 1, P: p, To: to, Buy: 1000, Profit: 50, Percent: percent, Ends: now.Add(time.Hour).UnixMilli()}
	}
	a.mu.Lock()
	s := a.st["kqgy"]
	s.scanned, s.histAt = now, now
	s.sales = []Sale{{Price: 1000, Amount: 1, V: Variant{Q: 1, P: 15}, Time: stamp(now.Add(-time.Hour))}, {Price: 100, Amount: 1, V: Variant{Q: 2}, Time: stamp(now.Add(-time.Hour))}}
	s.picks = []Deal{pick("ready", 15, 0, 12), pick("plain", 0, 0, 25), pick("little", 10, 0, 4), pick("sharpen", 0, 15, 90), pick("unworn", 0, 0, 80)}
	s.picks[4].Q = 2 // старая версия советовала и те качества, которые не носят
	a.mu.Unlock()
	a.saveCache()

	b := mk()
	see := func() (out string) {
		for _, d := range b.view().ArtLots {
			out += d.Key + " "
		}
		return
	}
	if got := see(); len(got) != len("ready plain ") {
		t.Error("от 10%:", got)
	}
	if err := b.setConfig(map[string]json.RawMessage{"artPercent": json.RawMessage("3")}); err != nil {
		t.Fatal(err)
	}
	if got := see(); len(got) != len("ready plain little ") {
		t.Error("от 3%:", got)
	}
	b.setConfig(map[string]json.RawMessage{"artPercent": json.RawMessage("20")})
	if got := see(); got != "plain " {
		t.Error("от 20%:", got)
	}
}

// TestLiquid: в «Ликвиде» только артефакты из списка и только нужных качеств.
func TestLiquid(t *testing.T) {
	for id := range liquid {
		if catOf(id) != "art" {
			t.Error("не артефакт", id)
		}
	}
	a := newApp(t.TempDir(), "")
	pick := func(id string, q int) bool { return a.goodPick(&itemState{id: id}, Deal{Q: q, Percent: 50}) }
	const bracelet, burdock, rose, atom, shard = "kqgy", "9nml", "gyv6", "wg53", "5rwq"
	if pick(bracelet, 0) || !pick(bracelet, 1) || pick(burdock, 5) || pick(rose, 3) || !pick(rose, 4) {
		t.Error("обычные и репях не нужны никому, а роза нужна от исключительной")
	}
	if pick(atom, 0) || !pick(atom, 1) || !pick(atom, 4) {
		t.Error("атом нужен, но только не серый")
	}
	if nameOf(shard) != "Осколок" || pick(shard, 0) || !pick(shard, 1) {
		t.Error("осколок нужен, но тоже не серый")
	}
	if a.goodPick(&itemState{id: bracelet}, Deal{Q: 1, Percent: a.cfg.ArtPercent - 1}) {
		t.Error("прибыль меньше порога")
	}
}

// TestWornRanks: у каждого артефакта носят не любое качество.
func TestWornRanks(t *testing.T) {
	var sales []Sale
	add := func(q, p int16, n int) {
		for i := 0; i < n; i++ {
			sales = append(sales, Sale{Price: 1, Amount: 1, V: Variant{Q: q, P: p}})
		}
	}
	// Корка с настоящего аукциона, продажи за день: без заточки и на +15.
	for q, n := range [][2]int{{221, 0}, {46, 0}, {90, 4}, {298, 24}, {106, 33}, {13, 11}} {
		add(int16(q), 0, n[0])
		add(int16(q), 15, n[1])
	}
	if got := wornRanks(sales); len(got) != 2 || !got[4] || !got[5] {
		t.Error("корка:", got)
	}
	sales = nil
	add(0, 0, 50)
	add(1, 0, 30)
	add(3, 0, 10)
	if got := wornRanks(sales); len(got) != 2 || !got[1] || !got[3] {
		t.Error("не точат совсем, а обычный всё равно не нужен:", got)
	}
}

// TestGrayOff: обычные артефакты пропадают один раз, а возвращённые не трогаем.
func TestGrayOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"region":"RU","artRanks":["default","newbie","master"]}`), 0o600)
	if c := loadConfig(path); !slices.Equal(c.ArtRanks, []string{"newbie", "master"}) || !c.GrayOff {
		t.Error("старые настройки:", c.ArtRanks, c.GrayOff)
	}
	os.WriteFile(path, []byte(`{"region":"RU","grayOff":true,"artRanks":["default","newbie"]}`), 0o600)
	if c := loadConfig(path); !slices.Equal(c.ArtRanks, []string{"default", "newbie"}) {
		t.Error("человек вернул, а Барыч убрал:", c.ArtRanks)
	}
	if c := loadConfig(path + ".нет"); slices.Contains(c.ArtRanks, "default") {
		t.Error("новые настройки:", c.ArtRanks)
	}
}

// TestOverlayTop: окошко один раз переезжает наверх, а потом стоит там, куда его поставили.
func TestOverlayTop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(path, []byte(`{"region":"RU","overlayMoved":true,"overlayX":1347,"overlayY":312}`), 0o600)
	if c := loadConfig(path); c.OverlayMoved || !c.OverlayTop {
		t.Error("старое место надо забыть")
	}
	os.WriteFile(path, []byte(`{"region":"RU","overlayTop":true,"overlayMoved":true,"overlayX":1347,"overlayY":312}`), 0o600)
	if c := loadConfig(path); !c.OverlayMoved || c.OverlayY != 312 {
		t.Error("забыл, куда его перетащили")
	}
	if x, y := overSpot(1920, .9); x+int(overW*.9) > 1920 || x < 1400 || y > 20 {
		t.Error("окошко не наверху", x, y)
	}
}
