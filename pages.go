package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Аукцион отдаёт списки по страницам, по 200 записей. Но перед ним стоит хранилище
// готовых ответов: последнюю отданную страницу оно с минуту раздаёт всем подряд и не
// смотрит, какую у него просили. Попросишь вторую, а придёт первая, и продажи
// посчитаются дважды. Попросишь первую, а придёт чужая вторая, где дешёвых лотов
// нет, и твой лот покажется пропавшим. Здесь мы такие подмены замечаем.

var errPage = errors.New("аукцион прислал не ту страницу, попробую ещё раз")

// sheet это то, по чему видно, какая страница пришла.
type sheet struct {
	got, total int
	first, mid int64 // цена или время первой и средней записи, на следующих страницах больше
}

// fill это страница, которую хранилище запомнило из-за нас.
type fill struct {
	offset int
	at     time.Time
}

type pager struct {
	mu    sync.Mutex
	fills map[string]fill  // по адресу и предмету
	mids  map[string]int64 // середина настоящей первой страницы
}

const fillTTL = 45 * time.Second // меньше этого хранилище ничего не забывает

// taken говорит, что спрашивать незачем: там ещё лежит другая страница, её помнят ttl.
func (p *pager) taken(host, path string, offset int, ttl time.Duration) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.fills[host+path]
	return ok && f.offset != offset && time.Since(f.at) < ttl
}

// right говорит, та ли это страница, которую просили.
func (p *pager) right(host, path string, offset int, h http.Header, s sheet) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fills == nil {
		p.fills, p.mids = map[string]fill{}, map[string]int64{}
	}
	switch state := strings.ToUpper(h.Get("Cf-Cache-Status")); state {
	case "HIT", "STALE", "UPDATING", "REVALIDATED":
	default: // отвечал сам аукцион, а он страницы не путает
		if state == "MISS" || state == "EXPIRED" {
			p.fills[host+path] = fill{offset, time.Now()}
		}
		if offset == 0 {
			p.mids[path] = s.mid
		}
		return true
	}
	age, err := strconv.Atoi(h.Get("Age"))
	if f, ok := p.fills[host+path]; ok && err == nil && (time.Since(f.at)-time.Duration(age)*time.Second).Abs() < 3*time.Second {
		return f.offset == offset // это та, что запомнили из-за нас
	}
	if offset > 0 {
		return s.got < pageSize && s.got == s.total-offset // хвост списка ни с чем не спутать
	}
	if s.got < min(pageSize, s.total) {
		return false
	}
	mid, ok := p.mids[path]
	return !ok || s.total <= pageSize || s.first <= mid
}

// repeats говорит, что в новой странице в основном то, что уже прочитано.
// Пара общих записей бывает и просто так: пока листали, что-то продалось.
func repeats[T comparable](all, page []T) bool {
	if len(all) == 0 || len(page) == 0 {
		return false
	}
	had := make(map[T]bool, len(all))
	for _, x := range all {
		had[x] = true
	}
	n := 0
	for _, x := range page {
		if had[x] {
			n++
		}
	}
	return n*2 > len(page)
}

// turn читает следующую страницу. Если её не получить, возвращает пустую:
// того, что уже прочитано, хватит.
func turn[T comparable](all []T, ask func() ([]T, int, error)) ([]T, int, error) {
	l, total, err := ask()
	if len(all) > 0 && (errors.Is(err, errPage) || (err == nil && repeats(all, l))) {
		return nil, total, nil
	}
	return l, total, err
}

// firstOnly убирает повторы из истории, которую записали прошлые версии.
func firstOnly(sales []Sale) ([]Sale, bool) {
	const same = 5 // столько продаж подряд сами собой не совпадут
	for i := same; i+same <= len(sales); i++ {
		if [same]Sale(sales[i:i+same]) == [same]Sale(sales[:same]) {
			return sales[:i:i], true
		}
	}
	return sales, false
}
