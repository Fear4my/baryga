package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
)

// Item это предмет из официальной базы игры.
type Item struct {
	ID   string `json:"id"`
	Name string `json:"n"`
	Eng  string `json:"e"`
	Cat  string `json:"c"`
	Rank string `json:"r"`
	Icon string `json:"i"`
	Odd  int    `json:"x"` // 1: почти наверняка не продаётся
}

//go:embed ui/items.json
var itemsJSON []byte

var (
	items    []Item
	itemByID = map[string]*Item{}
)

func loadItems() error {
	if err := json.Unmarshal(itemsJSON, &items); err != nil {
		return err
	}
	for i := range items {
		itemByID[items[i].ID] = &items[i]
	}
	return nil
}

// Variant различает предметы с одним названием: качество артефакта,
// заточка (+N) и набор дополнительных свойств. Цены у них разные.
type Variant struct {
	Q     int16   // качество артефакта 0..6, -1 если не артефакт
	P     int16   // заточка
	Bonus bonusID // дополнительные свойства
}

// Продаж в памяти сотни тысяч, поэтому они ужаты: вместо длинной строки
// со свойствами хранится её номер, вместо даты одно число.
type bonusID uint32

var (
	bonusMu    sync.RWMutex
	bonusNames = []string{""}
	bonusIndex = map[string]bonusID{"": 0}
	bonusLast  = []bonusID{0} // третье слово модуля, 0 если это не модуль
)

func bonusOf(s string) bonusID {
	bonusMu.RLock()
	id, ok := bonusIndex[s]
	bonusMu.RUnlock()
	if ok {
		return id
	}
	bonusMu.Lock()
	defer bonusMu.Unlock()
	if id, ok := bonusIndex[s]; ok {
		return id
	}
	id = bonusID(len(bonusNames))
	bonusNames, bonusLast = append(bonusNames, s), append(bonusLast, 0)
	bonusIndex[s] = id
	if p := strings.Split(s, "|"); len(p) == 4 && p[0] == modMark {
		last, ok := bonusIndex["|"+p[3]]
		if !ok {
			last = bonusID(len(bonusNames))
			bonusNames, bonusLast = append(bonusNames, "|"+p[3]), append(bonusLast, 0)
			bonusIndex["|"+p[3]] = last
		}
		bonusLast[id] = last
	}
	return id
}

func (b bonusID) String() string {
	bonusMu.RLock()
	defer bonusMu.RUnlock()
	return bonusNames[b]
}

// concept это номер третьего слова в имени модуля, 0 если это не модуль.
func (b bonusID) concept() bonusID {
	if b == 0 {
		return 0
	}
	bonusMu.RLock()
	defer bonusMu.RUnlock()
	return bonusLast[b]
}

// Stamp это момент времени в миллисекундах.
type Stamp int64

func stamp(t time.Time) Stamp           { return Stamp(t.UnixMilli()) }
func (s Stamp) Before(t time.Time) bool { return int64(s) < t.UnixMilli() }
func (s Stamp) After(t time.Time) bool  { return int64(s) > t.UnixMilli() }
func (s Stamp) Left(now time.Time) time.Duration {
	return time.Duration(int64(s)-now.UnixMilli()) * time.Millisecond
}
func (s Stamp) Age(now time.Time) time.Duration { return -s.Left(now) }

// Lot это активный лот. Цены указаны за весь лот, а не за штуку.
type Lot struct {
	Buyout  int64
	Bid     int64 // текущая ставка, 0 если её нет
	From    Stamp // когда выставили, 0 если неизвестно
	End     Stamp
	V       Variant
	Amount  int32
	Pct     int16 // сколько процентов у изученного артефакта, в десятых; 0, если не изучен
	Blocked bool  // перепродать нельзя
}

func (l Lot) Unit() float64 { return float64(l.Buyout) / float64(l.Amount) }

// Sale это состоявшаяся продажа.
type Sale struct {
	Price  int64
	Time   Stamp
	V      Variant
	Amount int32
}

func (s Sale) Unit() float64 { return float64(s.Price) / float64(s.Amount) }

// Market это источник цен: настоящий аукцион или демо.
type Market interface {
	Lots(ctx context.Context, item string, offset int) (lots []Lot, total int, err error)
	History(ctx context.Context, item string, offset int) (sales []Sale, total int, err error)
	Universe() []string // какие предметы вообще есть; nil значит все
	Demo() bool
}

// Редкость по возрастанию, как в игре: белая отмычка, зелёный новичок, синий
// сталкер, розовый ветеран, красный мастер, жёлтая легенда. У артефактов
// в игре те же цвета, но зависят они от качества.
var (
	rankOrder   = []string{"default", "newbie", "stalker", "veteran", "master", "legend"}
	qualityRank = []string{"default", "newbie", "stalker", "veteran", "master", "legend", "legend"}
)

func rankName(id string, q int) string {
	it := itemByID[id]
	if it == nil {
		return rankOrder[0]
	}
	if graded(id) && q >= 0 && q < len(qualityRank) {
		return qualityRank[q]
	}
	return it.Rank
}

// isGear отличает снаряжение от расходников: у еды и патронов редкость
// ничего не значит, поэтому фильтр по цвету их не трогает.
func isGear(cat string) bool {
	return cat == "weapon" || cat == "armor" || cat == "attach" || cat == "bags"
}

// uneven это предметы, которые бывают заточенными: под одним названием
// на аукционе лежат вещи с разной ценой.
func uneven(id string) bool {
	cat := catOf(id)
	return cat == "art" || cat == "weapon" || cat == "armor"
}

const (
	pageSize    = 200 // сколько записей просим за раз
	defaultPage = 20  // сколько приходит, если аукцион не послушал просьбу
)

func parseVariant(cat string, add map[string]any) Variant {
	v := Variant{Q: -1}
	if cat == "art" {
		v.Q = 0
	}
	if n, ok := add["qlt"].(float64); ok {
		v.Q = int16(n)
	}
	if n, ok := add["ptn"].(float64); ok {
		v.P = int16(n)
	}
	if list, ok := add["bonus_properties"].([]any); ok && len(list) > 0 {
		var b []string
		for _, x := range list {
			if s, ok := x.(string); ok && s != "" {
				b = append(b, s)
			}
		}
		sort.Strings(b)
		v.Bonus = bonusOf(strings.Join(b, ","))
	}
	if list, ok := add["attributes"].([]any); ok {
		if s, ok := parseModule(list); ok {
			v.Bonus = bonusOf(s)
		}
	}
	return v
}

func (v Variant) bonusCount() int {
	if v.Bonus == 0 || v.Bonus.concept() != 0 {
		return 0
	}
	return strings.Count(v.Bonus.String(), ",") + 1
}

var qualityNames = []string{"обычный", "необычный", "особый", "редкий", "исключительный", "легендарный", "уникальный"}

func (v Variant) label() string {
	var p []string
	if v.Q >= 0 && int(v.Q) < len(qualityNames) {
		p = append(p, qualityNames[v.Q])
	}
	if v.P > 0 {
		p = append(p, "+"+itoa(int64(v.P)))
	}
	return strings.Join(p, " ")
}
