package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestTabs: сколько бы вкладок ни открыли, на связи остаются последние три. Иначе они
// займут все соединения браузера, и страница зависнет во всех сразу.
func TestTabs(t *testing.T) {
	s := &server{app: newApp(t.TempDir(), "")}
	srv := httptest.NewServer(http.HandlerFunc(s.events))
	defer srv.Close()
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	var ends []chan struct{}
	for i := 0; i < tabsMost+2; i++ {
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		r, end := bufio.NewReader(res.Body), make(chan struct{})
		if l, _ := r.ReadString('\n'); l != "data: hi\n" {
			t.Fatal(l)
		}
		go func() {
			for {
				if _, err := r.ReadString('\n'); err != nil {
					close(end)
					return
				}
			}
		}()
		ends = append(ends, end)
	}
	for _, end := range ends[:2] {
		select {
		case <-end:
		case <-ctx.Done():
			t.Fatal("старую вкладку не отпустили")
		}
	}
	for _, end := range ends[2:] {
		select {
		case <-end:
			t.Error("отпустили лишнюю вкладку")
		default:
		}
	}
}

// TestAppWindow: меняешь настройку, и страница сразу открывается по-новому, а вкладка
// браузера узнаёт, что отдельное окно уже на связи.
func TestAppWindow(t *testing.T) {
	a := newApp(t.TempDir(), "")
	s := &server{app: a}
	opened := make(chan bool, 4)
	a.page = func() { opened <- true }
	set := func(v string) {
		t.Helper()
		if err := a.setConfig(map[string]json.RawMessage{"appWindow": json.RawMessage(v)}); err != nil {
			t.Fatal(err)
		}
	}
	set("true")
	set("true") // ничего не поменялось, второй раз не открываем
	<-opened
	windows := func() int {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.windows
	}
	wait := func(want int) {
		t.Helper()
		for i := 0; windows() != want; i++ {
			if i > 1000 {
				t.Fatal("окон", windows(), "а надо", want)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for _, x := range []struct {
		url  string
		want int
	}{{"/api/events", 0}, {"/api/events?w=1", 1}} {
		ctx, stop := context.WithCancel(context.Background())
		w, end := httptest.NewRecorder(), make(chan bool)
		go func() { s.events(w, httptest.NewRequest("GET", x.url, nil).WithContext(ctx)); close(end) }()
		wait(x.want)
		stop()
		<-end
		wait(0)
	}
	set("false")
	<-opened
	if len(opened) > 0 {
		t.Error("открыл лишний раз")
	}
}
