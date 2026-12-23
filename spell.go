package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"math"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Новые вещи появляются в игре раньше, чем в официальной базе. Название такой
// вещи среди известных не найти, поэтому читаем его по буквам.

const letters = "абвгдеёжзийклмнопрстуфхцчшщъыьэюяАБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯ0123456789 «»-+.,|()\"№/&'" +
	"bdfghijklmnqrstuvwzDFGIJLNQRSUVWYZ" // из латинских только те, каких нет среди русских

const newID = "?" // так начинается номер вещи, которой нет в базе

func unknown(id string) bool { return strings.HasPrefix(id, newID) }

const phases = 4 // на сколько долей точки сдвигаем каждую букву

// letterArt это буква, заранее нарисованная в нужном размере.
type letterArt struct {
	adv  float64
	left int // где начинается рисунок относительно пера
	p    patch
}

type spelling struct {
	s   string
	x   float64
	err float64
}

// spell читает строку по буквам. Говорит ещё, насколько прочитанное не
// совпало с экраном.
func (t *textFont) spell(p patch, x, base, em float64) (string, float64) {
	art := map[rune][phases]letterArt{}
	for _, r := range letters {
		g := t.glyph(r)
		var a [phases]letterArt
		for i := range a {
			w := int(g.adv*em) + 6
			a[i] = letterArt{g.adv * em, -2, newPatch(w, p.h)}
			t.write(a[i].p, string(r), 2+float64(i)/phases, base, em)
		}
		art[r] = a
	}
	_, end := p.ends()
	// Идём слева направо и помним несколько лучших начал для каждого места.
	at := map[int][]spelling{int(x * phases): {{"", x, 0}}}
	best := spelling{err: math.Inf(1)}
	for i := int(x * phases); i <= int((end+3)*phases); i++ {
		hs := at[i]
		delete(at, i)
		sort.Slice(hs, func(a, b int) bool { return hs[a].err < hs[b].err })
		for n, h := range hs {
			if n == 3 || h.err > best.err {
				break
			}
			if h.x >= end-1.2 {
				if h.err < best.err {
					best = h
				}
				continue
			}
			px := int(math.Floor(h.x))
			ph := int((h.x - float64(px)) * phases)
			for _, r := range letters {
				if r == ' ' && (h.s == "" || strings.HasSuffix(h.s, " ")) {
					continue
				}
				if mixed(h.s, r) {
					continue
				}
				l := art[r][ph]
				from, to := int(math.Round(h.x)), int(math.Round(h.x+l.adv))
				e := h.err
				for c := from; c < min(to, p.w); c++ {
					lc := c - px - l.left
					if c < 0 || lc < 0 || lc >= l.p.w {
						continue
					}
					for y := 0; y < p.h; y++ {
						d := l.p.p[y*l.p.w+lc] - math.Min(p.p[y*p.w+c], 1)
						e += d * d
					}
				}
				if e < best.err {
					nx := h.x + l.adv
					k := int(nx * phases)
					at[k] = append(at[k], spelling{h.s + string(r), nx, e})
				}
			}
		}
	}
	s := []rune(strings.TrimSpace(best.s))
	if len(s) == 0 {
		return "", 1
	}
	// Второй взгляд: вся строка уже на месте, и похожие буквы видно точнее.
	low := t.miss(p, string(s), x, base, em, 0, p.w)
	for i, was := range s {
		for _, r := range letters {
			if r == ' ' || r == was || math.Abs(t.glyph(r).adv-t.glyph(was).adv) > .06 || mixed(string(s[:i]), r) || (i+1 < len(s) && mixed(string(r), s[i+1])) {
				continue
			}
			old := s[i]
			s[i] = r
			if e := t.miss(p, string(s), x, base, em, 0, p.w); e < low-1e-4 {
				low = e
			} else {
				s[i] = old
			}
		}
	}
	for i := range s {
		if s[i] == '.' && i+1 < len(s) && unicode.IsLetter(s[i+1]) {
			s[i] = ' ' // точка посреди названия это соринка на месте пробела
		}
	}
	return strings.Replace(string(s), " J +", " | +", 1), low
}

// mixed говорит, что после этих букв такая стоять не может: русские и
// латинские в одном слове не мешают.
func mixed(before string, r rune) bool {
	if before == "" || !unicode.IsLetter(r) {
		return false
	}
	last, _ := utf8.DecodeLastRuneInString(before)
	return unicode.IsLetter(last) && unicode.Is(unicode.Cyrillic, last) != unicode.Is(unicode.Cyrillic, r)
}

// closest ищет среди известных названий почти такое же: одну букву мог закрыть курсор.
func closest(s string, names []pdaName) (out pdaName, ok bool) {
	r := []rune(s)
	if len(r) < 6 {
		return
	}
	low := 3
	for _, n := range names {
		if d := len([]rune(n.s)) - len(r); d > 2 || d < -2 {
			continue
		}
		if e := edits(r, []rune(n.s), low); e < low {
			low, out, ok = e, n, true
		}
	}
	return
}

// edits это сколько букв надо поменять, чтобы из одного слова вышло другое.
func edits(a, b []rune, most int) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range a {
		prev, low := row[0], i+1
		row[0] = i + 1
		for j := range b {
			c := prev
			if a[i] != b[j] {
				c++
			}
			prev = row[j+1]
			row[j+1] = min(c, row[j]+1, row[j+1]+1)
			low = min(low, row[j+1])
		}
		if low >= most {
			return most
		}
	}
	return row[len(b)]
}

// ---------- картинки новых вещей ----------

var (
	newPicMu sync.Mutex
	newPics  = map[string]image.Image{} // по номеру вещи
)

// cutPicture вырезает с экрана картинку вещи, чтобы её было видно в списке.
func cutPicture(img *image.RGBA, r image.Rectangle) string {
	var b bytes.Buffer
	if r = r.Intersect(img.Rect); r.Empty() || png.Encode(&b, img.SubImage(r)) != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// learn узнаёт в «новых» вещах те, что уже появились в базе, а для остальных
// достаёт картинки.
func (a *App) learn() {
	byName := map[string]string{}
	for _, it := range items {
		if k := plainName(it.Name); byName[k] == "" {
			byName[k] = it.ID
		}
	}
	for _, w := range a.cfg.Wallets {
		for i := range w.Purchases {
			p := &w.Purchases[i]
			if !unknown(p.ID) {
				if p.Q < 0 && catOf(p.ID) == "art" {
					p.Q = 0
				}
				if it := itemByID[p.ID]; it != nil && it.Icon == "" {
					keepPicture(p.ID, p.Pic)
				}
				continue
			}
			if id := byName[plainName(strings.TrimPrefix(p.ID, newID))]; id != "" {
				p.ID = id
				if itemByID[id].Icon != "" {
					p.Pic = ""
				} else {
					keepPicture(id, p.Pic) // своей картинки у вещи нет, оставим с экрана
				}
				if catOf(id) == "art" {
					p.Q = 0
				}
				continue
			}
			keepPicture(p.ID, p.Pic)
		}
	}
}

// plainName это название без кавычек и больших букв: по буквам их легко спутать.
func plainName(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.NewReplacer("«", "", "»", "", "\"", "").Replace(s)), "ё", "е")
}

func keepPicture(id, pic string) {
	b, err := base64.StdEncoding.DecodeString(pic)
	if err != nil {
		return
	}
	if img, err := png.Decode(bytes.NewReader(b)); err == nil {
		newPicMu.Lock()
		newPics[id] = img
		newPicMu.Unlock()
	}
}
