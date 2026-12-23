package main

import (
	"context"
	"encoding/json"
	"html"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Патчноут выдуманный, но сделан так же, как настоящие.
const patchRu = `<div class="bb_h1"><b>Содержание</b></div><ul class="bb_ul"><li><p class="bb_paragraph">Передовой кейс</p></li></ul>
<div class="bb_h3"><b>Передовой кейс</b></div><p class="bb_paragraph">Новый <b>кейс</b> с наградой — <b>Рюкзак ZIVCAS Sisyphus-6</b>.</p><p><img src="https://a/b.png style=x" crossorigin="anonymous" /></p>
<div class="bb_h2"><b>Баланс</b></div><ul><li><p>АК-15</p></li><li><p>Урон: 46.8 → 47</p></li><li><p>AK-308</p></li><li><p>Отдача: 0,55 → 0,58</p></li></ul>
<p>HK417</p><p>Урон: 45 → 46</p><p>Время перезарядки: 2 → 2,5 с</p>
<div class="bb_h2">Прочее</div><p>Громкость теперь в разделе Настройки → Звук.</p><p>Исправлен магазин для FN F2000 Tactical, раньше он пропадал.</p><p>Снижен шанс появления артефактов: Гантель, Вихрь.</p><p>Плод воображения больше не мешает.</p><p>«Батарейка» — «Изнаночная», «Электрическая», «Иней»;</p>`

const patchEn = `[h2][b]Special case[/b][/h2][p]Key rewards:[/p][list][*][p]Ganymede Jumpsuit;[/p][/*][*][p]АК-308;[/p][/*][*][p]VSK-94.[/p][/*][/list]
[h2]Season crate[img src="data:image/png;base64,AA=="][/img][/h2][p]K15[/p][h3]Artifacts[/h3][p]Heel[/p][p]Bullet resistance: 5.2 → 3.5[/p][p]Opal[/p][p]Vitality: -2.9% → −3.3%[/p]`

func TestReadPatch(t *testing.T) {
	check := func(raw string, ru bool, want map[string]string) {
		t.Helper()
		got := map[string]patchHit{}
		for _, h := range readPatch(raw, ru) {
			got[nameOf(h.ID)] = h
		}
		for name, kind := range want {
			if got[name].Kind != kind {
				t.Errorf("%s: %q, а надо %q", name, got[name].Kind, kind)
			}
			delete(got, name)
		}
		if len(got) > 0 {
			t.Error("лишнее:", got)
		}
	}
	check(patchRu, true, map[string]string{"ZIVCAS Sisyphus-6": patchCase, "АК-15": patchUp, "АК-308": patchDown, "HK417": patchMix,
		"FN F2000 Tactical": patchTalk, "Гантель": patchTalk, "Вихрь": patchTalk})
	check(patchEn, false, map[string]string{"Комбинезон «Ганимед»": patchCase, "АК-308": patchCase, "ВСК-94": patchCase, "K15": patchTalk, "Каблук": patchDown, "Опал": patchDown})
	for title, want := range map[string]string{"Патчноут [23.12.2026]": "2026-12-23", " ❄ Патчноут [09.12.2026]": "2026-12-09", "Patch Notes [09.12.26]": "2026-12-09",
		"Изменения «Ёлочки» [16.12.2026]": "", "Патчноут [45.12.2026]": "", "Технические работы": ""} {
		if got := patchDate(title); got != want {
			t.Errorf("%q: %q", title, got)
		}
	}
	for link, want := range map[string]string{"https://store.steampowered.com/news/app/1818450/view/759": "/view/759", "https://steamstore-a.akamaihd.net/news/externalpost/x/18": "/view/18", "javascript:alert(1)": "/app/1818450"} {
		if got := patchLink(link); !strings.HasPrefix(got, "https://store.steampowered.com/") || !strings.HasSuffix(got, want) {
			t.Error(link, got)
		}
	}
}

// TestPatchFeed: лента на русском и архив на английском складываются в один патчноут.
func TestPatchFeed(t *testing.T) {
	now := time.Now().UTC()
	day := now.Format("02.01.2006")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/feeds") {
			w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><item><title>Технические работы</title><description>x</description><link>https://a/1</link><pubDate>` + now.Format(time.RFC1123Z) + `</pubDate></item>
			<item><title>Патчноут [` + day + `]</title><description>` + html.EscapeString(patchRu) + `</description><link><![CDATA[https://store.steampowered.com/news/app/1818450/view/77]]></link><pubDate>` + now.Format(time.RFC1123Z) + `</pubDate></item></channel></rss>`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"appnews": map[string]any{"newsitems": []map[string]any{
			{"title": "Patch Notes [" + day + "]", "url": "https://x/5", "date": now.Unix(), "contents": patchEn},
			{"title": "Patch Notes [01.07.2026]", "url": "https://x/6", "date": 1782864000, "contents": patchEn}}}})
	}))
	defer srv.Close()
	web, api := steamWeb, steamAPI
	steamWeb, steamAPI = srv.URL, srv.URL
	defer func() { steamWeb, steamAPI = web, api }()
	fresh, err := freshPatches(context.Background())
	if err != nil || len(fresh) != 1 {
		t.Fatal(fresh, err)
	}
	old, err := oldPatches(context.Background(), 60)
	if err != nil || len(old) != 2 {
		t.Fatal(old, err)
	}
	for _, all := range [][]patchNote{mergePatches(mergePatches(nil, old), fresh), mergePatches(mergePatches(nil, fresh), old)} {
		if len(all) != 2 || !all[0].Ru || all[1].Ru || all[0].Date != now.Format("2006-01-02") {
			t.Fatal(all)
		}
		n := map[string]string{}
		for _, h := range all[0].Hits {
			n[nameOf(h.ID)] = h.Kind + " " + h.Line
		}
		if n["АК-308"] != "down Отдача: 0,55 → 0,58" || n["Опал"] != "down " {
			t.Error("языки не сложились:", n)
		}
	}
}

// TestPatchLessons: по прошлым случаям видно, что бывает с ценой, а разное качество не мешаем.
func TestPatchLessons(t *testing.T) {
	now := time.Now()
	at := now.Add(-40 * 24 * time.Hour)
	r := openPrices("", "RU")
	ids := []string{byName(t, "АК-15"), byName(t, "АК-203"), byName(t, "HK417"), byName(t, "FN SCAR-H"), byName(t, "HK XM8"), byName(t, "M60E4")}
	var ev []patchEvent
	for i, id := range ids {
		m := &longMarket{now: now, days: 90, perDay: 20, price: func(day float64) float64 {
			if day < 40 {
				return 1000 * (1.2 + .02*float64(i)) // после патча подорожал процентов на 20-30
			}
			return 1000
		}}
		m.read(t, r, id, 60)
		ev = append(ev, patchEvent{id, patchUp, at.UnixMilli()}, patchEvent{id, patchDown, now.UnixMilli()})
	}
	l := r.lessons(ev, now.UnixMilli())
	if u := l[patchUp]; u.N != len(ids) || math.Abs(u.Mid-25) > 4 || u.Low > u.Mid || u.High < u.Mid {
		t.Error("посчитал не так:", u)
	}
	if _, ok := l[patchDown]; ok {
		t.Error("патч вышел только что, выводы делать рано")
	}
	// Дешёвых серых стало больше, чем дорогих, а цена у каждого качества прежняя.
	b := &priceBook{Days: map[kind][]dayCell{}}
	d := dayOf(now.UnixMilli())
	for i := int32(1); i < 20; i++ {
		cheap, dear := int32(2), int32(30)
		if i < 10 {
			cheap, dear = 30, 3
		}
		b.Days[kind{0, 0}] = append([]dayCell{{d - i, cheap, 100}}, b.Days[kind{0, 0}]...)
		b.Days[kind{4, 0}] = append([]dayCell{{d - i, dear, 9000}}, b.Days[kind{4, 0}]...)
	}
	r.book["x"] = b
	t0 := now.UnixMilli()
	if x, y, ok := r.shift("x", t0-19*dayMs, t0-10*dayMs, t0-9*dayMs, t0); !ok || x != y {
		t.Error("перепутал качества:", x, y, ok)
	}
}

// TestPatchEvents: что ушло из Особого кейса, видно по следующему составу, даже новому.
func TestPatchEvents(t *testing.T) {
	aks, k15 := byName(t, "АК-308"), byName(t, "K15")
	ev := patchEvents([]patchNote{{Date: "2027-03-03", At: 1804032000000, Hits: []patchHit{{ID: k15, Kind: patchCase, Line: "Особый"}}}})
	has := func(id, kind, day string) (n int) {
		for _, e := range ev {
			if e.id == id && e.kind == kind && time.UnixMilli(e.at).UTC().Format("2006-01-02") == day {
				n++
			}
		}
		return
	}
	if has(aks, patchGone, "2027-03-03") != 1 || has(k15, patchCase, "2027-03-03") != 1 || has(aks, patchCase, "2026-12-02") != 1 || has(aks, patchGone, "2026-09-02") != 1 {
		t.Error(ev)
	}
}

// TestTellPatch: о новом патчноуте говорим один раз, а о старом и пустом молчим.
func TestTellPatch(t *testing.T) {
	aks, k15 := byName(t, "АК-308"), byName(t, "K15")
	a := &App{st: map[string]*itemState{aks: {id: aks, total: 5}, k15: {id: k15}}}
	now := time.Now()
	n := patchNote{Date: now.Format("2006-01-02"), At: now.UnixMilli(), Hits: []patchHit{{ID: k15, Kind: patchCase, Line: "Особый"}, {ID: aks, Kind: patchDown}}}
	a.tellPatch(n)
	if len(a.alerts) != 1 || a.alerts[0].ID != aks || a.alerts[0].Head != "Патчноут "+now.Format("02.01") {
		t.Fatal(a.alerts)
	}
	n.At -= 3 * dayMs
	a.tellPatch(n)
	n.At, n.Hits = now.UnixMilli(), n.Hits[:1]
	a.tellPatch(n)
	if len(a.alerts) != 1 {
		t.Error("лишнее сообщение:", a.alerts)
	}
	if img, _ := drawAlert(a.alerts[0], "black", 1); img.Bounds().Dx() == 0 {
		t.Error("не нарисовалось")
	}
}
