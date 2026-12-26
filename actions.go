package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// То, что человек делает кнопками.

func (a *App) setKey(ctx context.Context, id, secret, region string) (string, error) {
	a.mu.Lock()
	if region == "" {
		region = a.cfg.Region
	}
	if secret == "" && id == a.cfg.ClientID {
		secret = a.cfg.Secret // менял только регион
	}
	a.mu.Unlock()
	if id == "" && secret == "" {
		a.mu.Lock()
		a.cfg.ClientID, a.cfg.Secret, a.cfg.Region = "", "", region
		a.save()
		a.mu.Unlock()
		a.restart()
		return "Ключ убран, снова демо", nil
	}
	if id == "" || secret == "" {
		return "", errors.New("Нужны обе строки: Client ID и Client Secret")
	}
	probe := newAPI(a.apiURL, region, id, secret, a.lim)
	if _, _, err := probe.Lots(urgent(ctx), "y1q9", 0); err != nil && !errors.Is(err, errNoItem) {
		switch {
		case errors.Is(err, errKey):
			return "", errors.New("Ключ не подошёл. Скопируй обе строки из бота ещё раз, без пробелов")
		case errors.Is(err, errAccess):
			return "", errors.New("Ключ верный, но доступ к аукциону закрыт. Проверь в боте, одобрена ли заявка")
		case errors.Is(err, errCert):
			return "", errors.New("Компьютер не доверяет сертификату аукциона. Проверь дату и время в Windows, а ещё антивирус или VPN: они могут вмешиваться")
		case errors.Is(err, errOffline):
			return "", errors.New("Ни один адрес аукциона не отвечает. Проверь интернет и VPN, потом попробуй ещё раз")
		}
		return "", errors.New("Не вышло проверить: " + err.Error())
	}
	a.mu.Lock()
	a.cfg.ClientID, a.cfg.Secret, a.cfg.Region = id, secret, region
	a.save()
	a.mu.Unlock()
	a.restart()
	return "Ключ работает, цены настоящие", nil
}

func (a *App) setWebhook(ctx context.Context, hook string) (string, error) {
	if hook != "" {
		if !validWebhook(hook) {
			return "", errors.New("Это не ссылка вебхука. Она начинается с https://discord.com/api/webhooks/")
		}
		if err := sendDiscord(ctx, hook, "Барыч на связи. Сюда будут падать выгодные лоты.", nil); err != nil {
			return "", err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.Webhook, a.hookErr = hook, ""
	a.save()
	a.bump()
	if hook == "" {
		return "Дискорд отключён", nil
	}
	return "Готово, проверочное сообщение уже в канале", nil
}

func (a *App) setConfig(set map[string]json.RawMessage) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := *a.cfg
	fields := map[string]any{"minPercent": &c.MinPercent, "artPercent": &c.ArtPercent, "minProfit": &c.MinProfit, "auto": &c.Auto, "either": &c.Either,
		"fee": &c.Fee, "reserve": &c.Reserve, "days": &c.Days, "minSales": &c.MinSales, "off": &c.Off, "gearRanks": &c.GearRanks, "artRanks": &c.ArtRanks,
		"paint": &c.Paint, "sound": &c.Sound, "fatOn": &c.FatOn, "fatPercent": &c.FatPercent, "fatProfit": &c.FatProfit, "fatSound": &c.FatSound, "paused": &c.Paused, "background": &c.Background, "appWindow": &c.AppWindow, "copy": &c.Copy, "sharpOn": &c.SharpOn, "sharpTo": &c.SharpTo, "sharpCost": &c.SharpCost, "build": &c.Build, "farmOn": &c.FarmOn, "farm": &c.Farm, "stashOn": &c.StashOn, "farmPercent": &c.FarmPercent, "overlay": &c.Overlay, "overlayKey": &c.OverlayKey, "overlayZoom": &c.OverlayZoom, "overlayMoved": &c.OverlayMoved, "readMoney": &c.ReadMoney, "discordOn": &c.DiscordOn}
	for k, raw := range set {
		p, ok := fields[k]
		if !ok || json.Unmarshal(raw, p) != nil {
			return errors.New("Не понял настройку " + k)
		}
	}
	c.clamp()
	// Эти настройки меняют сам расчёт, поэтому предметы надо пересчитать.
	if c.Fee != a.cfg.Fee || c.Days != a.cfg.Days || c.MinSales != a.cfg.MinSales {
		now := time.Now()
		for _, s := range a.st {
			if s.scanned.IsZero() {
				continue
			}
			if c.Days != a.cfg.Days {
				s.histAt = time.Time{}
			}
			found := map[string]int64{}
			for _, d := range s.deals {
				found[d.Key] = d.Found
			}
			s.deals = findDeals(s.id, s.lots, s.sales, quoteOpts{Now: now, Days: c.Days, Covered: s.covered, MinSales: c.MinSales}, c.Fee)
			for i := range s.deals {
				if s.deals[i].Found = found[s.deals[i].Key]; s.deals[i].Found == 0 {
					s.deals[i].Found = now.UnixMilli()
				}
			}
		}
	}
	again := c.SharpOn != a.cfg.SharpOn || c.SharpTo != a.cfg.SharpTo || c.SharpCost != a.cfg.SharpCost || c.Fee != a.cfg.Fee
	if c.AppWindow != a.cfg.AppWindow && a.page != nil {
		go a.page() // открываем по-новому, а старая страница закроется сама
	}
	*a.cfg = c
	for _, s := range a.st {
		if again && catOf(s.id) == "art" {
			a.sharpen(s, time.Now())
		}
	}
	if m, ok := a.market.(*demoMarket); ok {
		for _, id := range slices.Concat(farmList, stashList) {
			m.ensure(id)
			a.track(id)
		}
	}
	a.save()
	a.bump()
	if a.over != nil {
		a.over.reload()
	}
	return nil
}

func (a *App) setBalance(v int64) error {
	if v < 0 || v > 1e13 {
		return errors.New("Напиши сумму числом, можно коротко: 2кк или 500к")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	w.Known, w.Balance = true, v
	w.mark()
	a.save()
	a.bump()
	return nil
}

type drop struct {
	sum int64
	at  time.Time
}

// seeMoney принимает баланс, прочитанный с экрана. Говорит, изменился ли он.
func (a *App) seeMoney(v int64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.market.Demo() || v < 0 || v > 1e13 {
		return false
	}
	if a.blurry != nil {
		a.blurry, a.blurryAt, a.blurryLots = nil, 0, 0
		a.bump()
	}
	w := a.wallet()
	w.Seen = time.Now().UnixMilli()
	if w.Known && w.Balance == v {
		return false
	}
	if w.Known && v < w.Balance {
		a.drops = append(a.drops, drop{w.Balance - v, time.Now()})
	}
	if w.Known && v > w.Balance {
		a.gains = append(slices.DeleteFunc(a.gains, func(g drop) bool { return g.sum == 0 || time.Since(g.at) > time.Hour }), drop{v - w.Balance, time.Now()})
		a.gotMail()
	}
	w.Known, w.Balance = true, v
	w.mark()
	a.save()
	a.bump()
	return true
}

// paidAlready проверяет, не ушли ли эти деньги со счёта ещё до нажатия «Купил»:
// тогда второй раз вычитать их нельзя. Если купили несколько вещей подряд, со
// счёта ушла их общая сумма. Поэтому, когда на вещь уже не хватает (short), ищем
// её цену и внутри большей траты.
func (a *App) paidAlready(sum int64, short bool) bool {
	for i, d := range a.drops {
		if d.sum == sum && time.Since(d.at) < time.Hour {
			a.drops = append(a.drops[:i:i], a.drops[i+1:]...)
			return true
		}
	}
	for i, d := range a.drops {
		if short && d.sum > sum && time.Since(d.at) < time.Hour {
			a.drops[i].sum -= sum
			return true
		}
	}
	return false
}

func (a *App) buy(key string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	for _, s := range a.st {
		for _, d := range s.offers() {
			if d.Key != key {
				continue
			}
			if a.hidden[key] {
				return "", errors.New("Этот лот уже записан")
			}
			paid := a.paidAlready(d.Buy, w.Known && d.Buy > w.Balance)
			if w.Known && !paid && d.Buy > w.Balance {
				return "", errors.New("Не хватает " + money(d.Buy-w.Balance) + ". Если деньги есть, поправь баланс наверху")
			}
			bonus := ""
			for i, l := range s.lots {
				if l.Buyout == d.Buy && int(l.V.Q) == d.Q && int(l.V.P) == d.P && int(l.Amount) == d.Amount && int64(l.End) == d.Ends {
					bonus = l.V.Bonus.String()
					// Лот теперь твой, конкурентом сам себе он быть не должен.
					s.lots = append(s.lots[:i:i], s.lots[i+1:]...)
					if m, ok := a.market.(*demoMarket); ok {
						m.take(d.ID, l)
					}
					break
				}
			}
			w.Next++
			w.Purchases = append(w.Purchases, Purchase{N: w.Next, ID: d.ID, Name: d.Name, Q: d.Q, P: d.P, Bonus: bonus, Amount: d.Amount,
				To: d.To, Extra: d.Cost, Buy: d.Buy, Target: d.SellTotal, Bought: time.Now().UnixMilli(), DealKey: key, FromCash: w.Known && !paid})
			if w.Known && !paid {
				w.Balance -= d.Buy
			}
			a.hidden[key] = true
			// Лот куплен, предлагать его для другого дела уже нельзя.
			for _, o := range s.offers() {
				if o.Buy == d.Buy && o.Ends == d.Ends && o.Q == d.Q && o.P == d.P {
					a.hidden[o.Key] = true
				}
			}
			w.mark()
			a.save()
			a.bump()
			return itoa(w.Next), nil
		}
	}
	return "", errors.New("Этот лот я уже забыл. Добавь его сам: «Покупки», раздел «Купил сам, без подсказки?»")
}

// unbuy отменяет покупку, записанную по ошибке, и возвращает деньги на счёт.
func (a *App) unbuy(n int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	for i, p := range w.Purchases {
		if p.N != n || p.SoldAt != 0 {
			continue
		}
		if p.FromCash {
			w.Balance += p.Buy
		}
		delete(a.hidden, p.DealKey)
		w.Purchases = append(w.Purchases[:i:i], w.Purchases[i+1:]...)
		w.mark()
		a.save()
		a.bump()
		return nil
	}
	return errors.New("Такой покупки нет")
}

func (a *App) sell(n, price int64) (string, error) {
	if price <= 0 || price > 1e13 {
		return "", errors.New("Напиши, за сколько продал")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	for i := range w.Purchases {
		p := &w.Purchases[i]
		if p.N != n || p.SoldAt != 0 {
			continue
		}
		p.Sold, p.SoldAt, p.Fee = price, time.Now().UnixMilli(), a.cfg.Fee
		p.Net = netOf(price, a.cfg.Fee)
		if w.Known {
			w.Balance += p.Net
			p.Cashed = true
		}
		p.Net -= p.Extra // за заточку заплатил раньше, но прибыль считаем с ней
		p.Unsure = 0
		w.mark()
		a.save()
		a.bump()
		return itoa(p.Net - p.Buy), nil
	}
	return "", errors.New("Такой покупки нет")
}

// own записывает покупку, сделанную без подсказки Барыча. Баланс не трогаем:
// эти деньги уже потрачены.
func (a *App) own(id string, q, p int, amount, price, goal int64) (string, error) {
	it := itemByID[id]
	switch {
	case it == nil:
		return "", errors.New("Такого предмета нет")
	case price <= 0 || price > 1e13 || goal < 0 || goal > 1e13:
		return "", errors.New("Напиши, за сколько купил")
	case amount < 1 || amount > 1e6:
		return "", errors.New("Напиши, сколько штук")
	case p < 0 || p > 15:
		return "", errors.New("Заточка бывает от 0 до 15")
	}
	if it.Cat != "art" {
		q = -1
	} else if q < 0 || q >= len(qualityNames) {
		q = 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	w.Next++
	w.Purchases = append(w.Purchases, Purchase{N: w.Next, ID: id, Q: q, P: p, Amount: int(amount), Buy: price, Goal: goal, Bought: time.Now().UnixMilli()})
	a.track(id)
	a.checkHeld(a.st[id], time.Now()) // цена может быть уже известна, тогда минуту ждать незачем
	w.mark()
	a.save()
	a.bump()
	return itoa(w.Next), nil
}

// setGoal меняет цену, о которой надо сказать. Ноль значит «реши сам».
func (a *App) setGoal(n, goal int64) error {
	if goal < 0 || goal > 1e13 {
		return errors.New("Напиши сумму числом, можно коротко: 2кк или 500к")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.wallet()
	for i := range w.Purchases {
		if p := &w.Purchases[i]; p.N == n && p.SoldAt == 0 {
			p.Goal, p.Told = goal, 0
			if s := a.st[p.ID]; s != nil {
				a.checkHeld(s, time.Now())
			}
			a.save()
			a.bump()
			return nil
		}
	}
	return errors.New("Такой покупки нет")
}

// ban прячет предмет насовсем или возвращает его обратно.
func (a *App) ban(id string, on bool) error {
	if itemByID[id] == nil {
		return errors.New("Такого предмета нет")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.Banned = slices.DeleteFunc(slices.Clone(a.cfg.Banned), func(x string) bool { return x == id })
	if on {
		a.cfg.Banned = append(a.cfg.Banned, id)
	}
	a.save()
	a.bump()
	return nil
}

// track добавляет предмет в обход, если его там ещё нет, и просит проверить его пораньше.
func (a *App) track(id string) {
	if itemByID[id] == nil {
		return // такой вещи в базе нет, и спросить о ней аукцион нельзя
	}
	if m, ok := a.market.(*demoMarket); ok {
		m.ensure(id)
	}
	if a.st[id] == nil {
		a.st[id] = &itemState{id: id}
		a.order = append(a.order, id)
	}
}

func (a *App) setFav(id string, on bool, q, p int, below, above int64) error {
	if itemByID[id] == nil {
		return errors.New("Такого предмета нет")
	}
	if !uneven(id) {
		p = -1
	}
	p = min(max(p, -1), 15)
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.cfg.Favs[:0:0]
	was := false
	for _, f := range a.cfg.Favs {
		if f.ID != id {
			out = append(out, f)
			continue
		}
		if on {
			was = true
			out = append(out, Fav{ID: id, Q: q, P: p, Below: max(below, 0), Above: max(above, 0)})
		}
	}
	if on && !was {
		if len(out) >= 60 {
			return errors.New("Следить можно за 60 предметами, убери что-нибудь лишнее")
		}
		out = append(out, Fav{ID: id, Q: q, P: p, Below: max(below, 0), Above: max(above, 0)})
	}
	a.cfg.Favs = out
	delete(a.alerted, id)
	delete(a.alerted, "up "+id)
	if on {
		a.track(id)
	}
	a.save()
	a.bump()
	return nil
}
