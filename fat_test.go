package main

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

func TestFat(t *testing.T) {
	a := newApp(t.TempDir(), "")
	a.market = newDemo(1)
	w := a.wallet()
	w.Known, w.Balance = true, 357177
	a.cfg.Either = true // «хватит чего-то одного» на жирных не действует
	id := pickItem(t, "armor", "master")
	good := Deal{Key: "a", ID: id, Q: -1, Amount: 1, Buy: 150000, SellTotal: 221000, Profit: 60000, Percent: 40, Hours: 5}
	if a.fatProfit() != 48000 || !a.fat(good) {
		t.Fatal(a.fatProfit())
	}
	for name, change := range map[string]func(*Deal){
		"проценты большие, денег мало":    func(d *Deal) { d.Percent, d.Profit = 300, 900 },
		"денег много, процентов мало":     func(d *Deal) { d.Percent, d.Profit = 4, 900000 },
		"оценка грубая":                   func(d *Deal) { d.Rough = true },
		"будет висеть три дня":            func(d *Deal) { d.Hours = 72 },
		"чуть-чуть не дотянул до рублей":  func(d *Deal) { d.Profit = 47999 },
		"чуть-чуть не дотянул процентами": func(d *Deal) { d.Percent = 29.9 },
	} {
		d := good
		if change(&d); a.fat(d) {
			t.Error(name)
		}
	}
	a.cfg.FatProfit = 70000
	if a.fat(good) {
		t.Error("своя сумма не действует")
	}
	a.cfg.FatProfit = 0
	for money, want := range map[int64]int64{0: 5000, 20000: 5000, 1000000: 150000, 900000000: 3000000} {
		if got := autoFatProfit(money, true); got != want {
			t.Error(money, got, want)
		}
	}

	// Сообщаем один раз, с указанием лота, и обычные лоты сюда не попадают.
	plain := good
	plain.Key, plain.Percent, plain.Profit = "b", 15, 20000
	s := &itemState{id: id, deals: []Deal{good, plain}, scanned: time.Now()}
	a.st, a.order = map[string]*itemState{id: s}, []string{id}
	a.announce(s, map[string]int64{}, false)
	a.announce(s, map[string]int64{}, false)
	if a.fats != 1 || a.fresh != 2 || len(a.alerts) != 1 || a.alerts[0].Key != "a" || len(a.notes) != 2 || !a.notes[0].deal.Fat || a.notes[1].deal.Fat {
		t.Fatal(a.fats, a.fresh, a.alerts, a.notes)
	}
	if a.alerts[0].Text != "Купи за "+money(150000)+", чистыми выйдет +"+money(60000)+", это 40%" {
		t.Fatal(a.alerts[0].Text)
	}
	a.cfg.FatOn = false
	good.Key = "c"
	s.deals = []Deal{good}
	if a.announce(s, map[string]int64{}, false); a.fats != 1 || a.fresh != 3 {
		t.Fatal("выключенное сообщение пришло")
	}
}

func TestFatSounds(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range fatSounds {
		b := fatSound(name)
		if string(b[:4]) != "RIFF" || string(b[8:16]) != "WAVEfmt " || int(binary.LittleEndian.Uint32(b[40:])) != len(b)-44 ||
			binary.LittleEndian.Uint32(b[24:]) != soundRate || binary.LittleEndian.Uint16(b[20:]) != 1 || binary.LittleEndian.Uint16(b[34:]) != 16 {
			t.Fatal(name, "файл собран неправильно")
		}
		top := 0.0
		for i := 44; i < len(b); i += 2 {
			top = math.Max(top, math.Abs(float64(int16(binary.LittleEndian.Uint16(b[i:])))))
		}
		if top < 20000 || top > 32000 || len(b) > 300000 {
			t.Error(name, top, len(b))
		}
		seen[string(b)] = true
	}
	if len(seen) != len(fatSounds) {
		t.Error("звуки одинаковые")
	}
}
