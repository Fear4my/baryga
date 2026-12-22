package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type note struct {
	deal  *Deal
	watch string // текст для «слежу»
	id    string
	v     Variant
}

func validWebhook(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || !strings.HasPrefix(u.Path, "/api/webhooks/") {
		return false
	}
	switch u.Host {
	case "discord.com", "discordapp.com", "ptb.discord.com", "canary.discord.com":
		return true
	}
	return false
}

func money(n int64) string {
	s := itoa(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteRune('\u00a0')
		}
		b.WriteRune(r)
	}
	if neg {
		return "−" + b.String() + "\u00a0₽"
	}
	return b.String() + "\u00a0₽"
}

func fullName(id string, v Variant, amount int) string {
	name := id
	if it := itemByID[id]; it != nil {
		name = it.Name
	}
	if l := v.label(); l != "" {
		name += ", " + l
	}
	if amount > 1 {
		name += fmt.Sprintf(" ×%d", amount)
	}
	return name
}

type card map[string]any

func iconURL(id string) string {
	it := itemByID[id]
	if it == nil || it.Icon == "" {
		return ""
	}
	return "https://raw.githubusercontent.com/EXBO-Studio/stalcraft-database/main/ru/icons/" + it.Icon + ".png"
}

func dealEmbed(d Deal) card {
	sell := money(d.SellTotal)
	if d.Amount > 1 {
		sell += "\nпо " + money(d.SellUnit) + " за штуку"
	}
	name := fullName(d.ID, Variant{Q: int16(d.Q), P: int16(d.P)}, d.Amount)
	if d.Fat {
		name = "Жирный лот: " + name
	}
	e := card{
		"title": name,
		"color": 0xFFD24A,
		"fields": []card{
			{"name": "Купить", "value": money(d.Buy), "inline": true},
			{"name": "Выставить", "value": sell, "inline": true},
			{"name": "Прибыль", "value": fmt.Sprintf("**%s** (%.0f%%)", money(d.Profit), d.Percent), "inline": true},
		},
	}
	if u := iconURL(d.ID); u != "" {
		e["thumbnail"] = card{"url": u}
	}
	return e
}

func sendDiscord(ctx context.Context, hook, text string, embeds []card) error {
	body, _ := json.Marshal(map[string]any{"username": "Барыга", "content": text, "embeds": embeds,
		"allowed_mentions": map[string]any{"parse": []string{}}})
	for try := 0; try < 3; try++ {
		req, err := http.NewRequestWithContext(ctx, "POST", hook, bytes.NewReader(body))
		if err != nil {
			return errors.New("ссылка вебхука не похожа на настоящую")
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			return errors.New("Дискорд не отвечает, проверь интернет")
		}
		res.Body.Close()
		switch {
		case res.StatusCode < 300:
			return nil
		case res.StatusCode == 429:
			s, _ := strconv.ParseFloat(res.Header.Get("Retry-After"), 64)
			sleep(ctx, time.Duration(clampF(s, 1, 30)*float64(time.Second)))
		case res.StatusCode == 401 || res.StatusCode == 404:
			return errors.New("такого вебхука нет: проверь ссылку или создай новый")
		default:
			return fmt.Errorf("Дискорд ответил ошибкой %d", res.StatusCode)
		}
	}
	return errors.New("Дискорд просит подождать, сообщений слишком много")
}
