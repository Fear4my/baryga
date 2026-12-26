package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Настоящий аукцион. Описание: https://eapi.stalcraft.net/overview.html
// Лимит 400 очков в минуту, один запрос к аукциону стоит 2 очка.

// У аукциона несколько адресов. Первый указан в документации как основной,
// остальные запасные: программа сама переходит на тот, который отвечает.
const apiBase = "https://eapi.stalzone.com,https://eapi.stalcraft.net,https://eapi.stalzone.net"

var (
	errKey     = errors.New("ключ не подходит")
	errAccess  = errors.New("ключу закрыт доступ к аукциону")
	errOffline = errors.New("нет связи с аукционом")
	errCert    = errors.New("компьютер не доверяет сертификату аукциона")
	errNoItem  = errors.New("такого предмета на аукционе не бывает")
)

// limiter следит, чтобы не превысить лимит. Обход идёт ровным шагом, а то,
// что человек нажал сам, проходит без очереди за счёт небольшого запаса.
type limiter struct {
	mu     sync.Mutex
	budget int
	window time.Duration
	spare  int           // сколько запросов в окне бережём для кнопок
	gap    time.Duration // пауза между запросами обхода
	marks  []time.Time
	pause  time.Time
	line   chan struct{} // очередь обхода: отмеряет время только первый в ней

	// Что про лимит сказал сам сервер. Он считает в очках.
	points, left int
	reset        time.Time
}

const reqCost = 2 // столько очков стоит один запрос

// told запоминает, сколько разрешает сервер, и подстраивает под это обход.
func (l *limiter) told(points, left int, reset time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.left, l.reset = left, reset
	if points == l.points {
		return
	}
	l.points = points
	l.budget = max(points/reqCost-10, l.spare+1)
	l.gap = l.window * 97 / 100 / time.Duration(l.budget-l.spare)
}

// limitView это запросы к аукциону для страницы: всё уже в запросах, не в очках.
type limitView struct {
	Max  int `json:"max"`  // сколько сервер разрешает в минуту, 0 пока не сказал
	Left int `json:"left"` // сколько из них осталось сейчас
	Used int `json:"used"` // сколько сделали за последнюю минуту
}

func (l *limiter) view(now time.Time) limitView {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := limitView{Max: l.points / reqCost, Left: l.left / reqCost}
	if now.After(l.reset) {
		v.Left = v.Max // минута кончилась, счётчик начался заново
	}
	for _, t := range l.marks {
		if now.Sub(t) < l.window {
			v.Used++
		}
	}
	return v
}

type urgentKey struct{}

func urgent(ctx context.Context) context.Context { return context.WithValue(ctx, urgentKey{}, true) }

type dearKey struct{}

// dear это запросы о купленном и выставленном. Работников много, и в общей
// очереди такой запрос мог бы ждать минуту, а тут важно, продался ли лот.
func dear(ctx context.Context) context.Context { return context.WithValue(ctx, dearKey{}, true) }

type huntKey struct{}

// hunting это поиск артефактов для сборки. Он обгоняет обход, но не кнопки и не
// свои лоты.
func hunting(ctx context.Context) context.Context { return context.WithValue(ctx, huntKey{}, true) }

// wait ждёт, пока можно сделать ещё один запрос.
func (l *limiter) wait(ctx context.Context) error {
	budget, gap := l.budget-l.spare, l.gap
	switch {
	case ctx.Value(huntKey{}) != nil:
		budget, gap = l.budget-l.spare*3/4, 0
	case ctx.Value(urgentKey{}) != nil:
		budget, gap = l.budget, 0
	case ctx.Value(dearKey{}) != nil:
		budget, gap = l.budget-l.spare/2, 0
	default:
		// Работников много. Без очереди место доставалось бы кому попало, и
		// невезучий ждал бы минутами.
		l.mu.Lock()
		if l.line == nil {
			l.line = make(chan struct{}, 1)
		}
		line := l.line
		l.mu.Unlock()
		select {
		case line <- struct{}{}:
			defer func() { <-line }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	for {
		l.mu.Lock()
		now := time.Now()
		for len(l.marks) > 0 && now.Sub(l.marks[0]) >= l.window {
			l.marks = l.marks[1:]
		}
		var d time.Duration
		switch {
		case now.Before(l.pause):
			d = l.pause.Sub(now)
		case len(l.marks) >= budget:
			d = l.window - now.Sub(l.marks[0])
		case len(l.marks) > 0 && now.Sub(l.marks[len(l.marks)-1]) < gap:
			d = gap - now.Sub(l.marks[len(l.marks)-1])
		default:
			l.marks = append(l.marks, now)
			l.mu.Unlock()
			return nil
		}
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d + 5*time.Millisecond):
		}
	}
}

func (l *limiter) stopUntil(t time.Time) {
	l.mu.Lock()
	if t.After(l.pause) {
		l.pause = t
	}
	l.mu.Unlock()
}

// apiHost это один из адресов и то, что мы про него поняли.
type apiHost struct {
	url    string
	down   time.Time // до какого времени не трогать: не отвечает
	broken bool      // отвечает, но отдаёт только первые лоты
}

type apiMarket struct {
	pager
	mu                 sync.Mutex
	hosts              []*apiHost
	region, id, secret string
	http               *http.Client
	lim                *limiter
	onSales            func(id string, offset, total int, sales []Sale) // сюда попадает каждая страница истории
}

func newAPI(bases, region, id, secret string, lim *limiter) *apiMarket {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = 40 // работников много, пусть не соединяются каждый раз заново
	a := &apiMarket{region: region, id: id, secret: secret, lim: lim, http: &http.Client{Timeout: 20 * time.Second, Transport: t}}
	for _, b := range strings.Split(bases, ",") {
		a.hosts = append(a.hosts, &apiHost{url: b})
	}
	return a
}

// host выбирает адрес: лучше целый, потом неполный, потом тот, что отдохнул дольше всех.
// skip это адреса, где сейчас лежит не та страница. Если остались только они, вернёт nil.
func (a *apiMarket) host(skip map[*apiHost]bool) *apiHost {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	var part, old *apiHost
	for _, h := range a.hosts {
		if skip[h] {
			continue
		}
		if now.After(h.down) {
			if !h.broken {
				return h
			}
			if part == nil {
				part = h
			}
		}
		if old == nil || h.down.Before(old.down) {
			old = h
		}
	}
	if part != nil {
		return part
	}
	if len(skip) > 0 {
		return nil
	}
	return old
}

// Partial значит, что целых адресов не осталось и часть лотов не видна.
func (a *apiMarket) Partial() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, h := range a.hosts {
		if h.broken {
			return !slices.ContainsFunc(a.hosts, func(x *apiHost) bool { return !x.broken && time.Now().After(x.down) })
		}
	}
	return false
}

func (a *apiMarket) markDown(h *apiHost, err error) error {
	var ua x509.UnknownAuthorityError
	var ci x509.CertificateInvalidError
	var hn x509.HostnameError
	var cv *tls.CertificateVerificationError
	cert := errors.As(err, &ua) || errors.As(err, &ci) || errors.As(err, &hn) || errors.As(err, &cv)
	a.mu.Lock()
	known := h.down.After(time.Now()) // остальные работники уже ждали ответа оттуда же
	rest := 2 * time.Minute
	if cert && h != a.hosts[0] {
		rest = time.Hour // за две минуты сертификат у запасного адреса не починят
	}
	h.down = time.Now().Add(rest)
	a.mu.Unlock()
	if !known {
		logf("%s не отвечает: %v", h.url, err)
	}
	if cert {
		return errCert
	}
	return errOffline
}

// checkWhole замечает адрес, который не слушает, сколько лотов у него просят.
func (a *apiMarket) checkWhole(h *apiHost, got, offset, total int) bool {
	if got > defaultPage || total-offset-got <= 5 {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !h.broken {
		logf("%s отдал %d из %d, ищу адрес получше", h.url, got, total)
	}
	h.broken = true
	return slices.ContainsFunc(a.hosts, func(x *apiHost) bool { return !x.broken && time.Now().After(x.down) }) == false
}

func (a *apiMarket) Universe() []string { return nil }
func (a *apiMarket) Demo() bool         { return false }

// get спрашивает аукцион. look говорит, что за страница пришла.
func (a *apiMarket) get(ctx context.Context, path string, q url.Values, offset int, out any, look func() sheet) error {
	var last error
	skip := map[*apiHost]bool{}
	old, ttl := ctx.Value(pastKey{}) != nil, fillTTL
	if old {
		ttl = pastRest // за прошлым не спешим, ждём с запасом
	}
	for _, h := range a.hosts {
		if a.taken(h.url, path, offset, ttl) {
			skip[h] = true
		}
	}
	if old && len(a.hosts) > 1 {
		if h := a.host(nil); h != nil {
			skip[h] = true // основной адрес нужен для свежих цен
		}
	}
	for try := 0; try < len(a.hosts)+2; try++ {
		h := a.host(skip)
		if h == nil {
			return errPage
		}
		if err := a.lim.wait(ctx); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, "GET", h.url+path+"?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("Client-Id", a.id)
		req.Header.Set("Client-Secret", a.secret)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Baryga/1.0")
		res, err := a.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if e := a.markDown(h, err); last != errCert {
				last = e
			}
			if try >= len(a.hosts)-1 {
				sleep(ctx, time.Second)
			}
			continue
		}
		body, rerr := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		res.Body.Close()
		a.readLimits(res.Header, res.StatusCode)
		switch {
		case res.StatusCode == 200 && rerr == nil:
			reflect.ValueOf(out).Elem().SetZero() // убираем остатки прошлой попытки
			if err := json.Unmarshal(body, out); err != nil {
				last = a.markDown(h, fmt.Errorf("непонятный ответ: %w", err))
				continue
			}
			s := look()
			if !a.right(h.url, path, offset, res.Header, s) {
				skip[h], last = true, errPage
				continue
			}
			if !old && !a.checkWhole(h, s.got, offset, s.total) {
				last = errOffline
				continue // есть адрес получше, спросим его
			}
			return nil
		case res.StatusCode == 401:
			return errKey
		case res.StatusCode == 403 && !strings.Contains(res.Header.Get("Content-Type"), "html"):
			return errAccess
		case res.StatusCode == 400 || res.StatusCode == 404:
			return errNoItem
		case res.StatusCode == 429 || res.StatusCode >= 500 || rerr != nil:
			last = fmt.Errorf("аукцион перегружен (%d)", res.StatusCode)
			if res.StatusCode != 429 {
				sleep(ctx, time.Duration(1+try)*time.Second)
			}
		default:
			return fmt.Errorf("аукцион ответил ошибкой %d", res.StatusCode)
		}
	}
	return last
}

// readLimits слушается сервера: если очки кончились, ждём сколько просят.
func (a *apiMarket) readLimits(h http.Header, code int) {
	reset := time.Time{}
	if ms, err := strconv.ParseInt(h.Get("X-Ratelimit-Reset"), 10, 64); err == nil && ms > 0 {
		if ms > 1e11 {
			reset = time.UnixMilli(ms)
		} else {
			reset = time.Unix(ms, 0)
		}
	}
	if d := time.Until(reset); d <= 0 || d > 90*time.Second {
		reset = time.Now().Add(10 * time.Second)
	}
	if code == 429 {
		a.lim.stopUntil(reset)
		return
	}
	left, err := strconv.Atoi(h.Get("X-Ratelimit-Remaining"))
	if err != nil {
		return
	}
	if points, err := strconv.Atoi(h.Get("X-Ratelimit-Limit")); err == nil && points >= 40 && points <= 10000 {
		a.lim.told(points, left, reset)
	}
	if left < 6 {
		a.lim.stopUntil(reset)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (a *apiMarket) path(item, what string) string {
	return "/" + a.region + "/auction/" + url.PathEscape(item) + "/" + what
}

func catOf(id string) string {
	if it := itemByID[id]; it != nil {
		return it.Cat
	}
	return ""
}

func (a *apiMarket) Lots(ctx context.Context, item string, offset int) ([]Lot, int, error) {
	var r struct {
		Total int `json:"total"`
		Lots  []struct {
			Amount int            `json:"amount"`
			Buyout int64          `json:"buyoutPrice"`
			Start  int64          `json:"startPrice"`
			Bid    int64          `json:"currentPrice"`
			From   time.Time      `json:"startTime"`
			End    time.Time      `json:"endTime"`
			Add    map[string]any `json:"additional"`
		} `json:"lots"`
	}
	q := url.Values{"limit": {itoa(pageSize)}, "offset": {itoa(int64(offset))}, "sort": {"buyout_price"},
		"order": {"asc"}, "additional": {"true"}}
	if err := a.get(ctx, a.path(item, "lots"), q, offset, &r, func() sheet {
		s := sheet{got: len(r.Lots), total: r.Total}
		if s.got > 0 {
			s.first, s.mid = r.Lots[0].Buyout, r.Lots[s.got/2].Buyout
		}
		return s
	}); err != nil {
		return nil, 0, err
	}
	out := make([]Lot, 0, len(r.Lots))
	for _, l := range r.Lots {
		if l.Amount <= 0 {
			l.Amount = 1
		}
		blocked := truthy(l.Add["sell_is_blocked"])
		if l.Bid <= l.Start {
			l.Bid = 0 // похоже, это ещё не ставка, а начальная цена
		}
		v := parseVariant(catOf(item), l.Add)
		out = append(out, Lot{Amount: int32(l.Amount), Buyout: l.Buyout, Bid: l.Bid, From: stamp(l.From), End: stamp(l.End),
			V: v, Pct: studied(v, l.Add), Blocked: blocked})
	}
	return out, r.Total, nil
}

func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != "" && x != "false" && x != "0"
	}
	return false
}

func (a *apiMarket) History(ctx context.Context, item string, offset int) ([]Sale, int, error) {
	var r struct {
		Total  int `json:"total"`
		Prices []struct {
			Amount int            `json:"amount"`
			Price  int64          `json:"price"`
			Time   time.Time      `json:"time"`
			Add    map[string]any `json:"additional"`
		} `json:"prices"`
	}
	q := url.Values{"limit": {itoa(pageSize)}, "offset": {itoa(int64(offset))}, "additional": {"true"}}
	if err := a.get(ctx, a.path(item, "history"), q, offset, &r, func() sheet {
		s := sheet{got: len(r.Prices), total: r.Total}
		if s.got > 0 { // новые идут первыми
			s.first, s.mid = -r.Prices[0].Time.UnixMilli(), -r.Prices[s.got/2].Time.UnixMilli()
		}
		return s
	}); err != nil {
		return nil, 0, err
	}
	out := make([]Sale, 0, len(r.Prices))
	for _, s := range r.Prices {
		if s.Amount <= 0 || s.Price <= 0 {
			continue
		}
		out = append(out, Sale{Amount: int32(s.Amount), Price: s.Price, Time: stamp(s.Time), V: parseVariant(catOf(item), s.Add)})
	}
	if a.onSales != nil {
		a.onSales(item, offset, r.Total, out)
	}
	return out, r.Total, nil
}
