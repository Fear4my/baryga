package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUpdateCheck(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	file := func(v string) string {
		return fmt.Sprintf(`{"version":%q,"notes":"что нового\n","files":{%q:{"size":10,"sha256":%q}}}`, v, assetName(), sum)
	}
	api := func(v, files string) string {
		return fmt.Sprintf(`{"tag_name":"v%s","body":"из API","assets":[%s]}`, v, files)
	}
	asset := fmt.Sprintf(`{"name":%q,"size":10,"digest":"sha256:%s","browser_download_url":"http://x/y"}`, assetName(), sum)
	for name, c := range map[string]struct {
		file, api    string
		code         int
		found, notes string
		err          string
		asked        bool
	}{
		"файл":             {file: file("99.1"), code: 403, found: "99.1", notes: "что нового"},
		"файл, не новее":   {file: file("1.0"), code: 403},
		"битый файл":       {file: `{"version":"99.1"}`, api: api("99.2", asset), code: 200, found: "99.2", notes: "из API", asked: true},
		"файла ещё нет":    {api: api("99.2", asset), code: 200, found: "99.2", notes: "из API", asked: true},
		"ещё собирается":   {api: api("99.2", ""), code: 200, err: "Версия 99.2 ещё собирается", asked: true},
		"лимит":            {code: 403, err: "через 31 мин", asked: true},
		"выпусков не было": {code: 404, asked: true},
	} {
		asked := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/repos/") {
				asked = true
				w.Header().Set("X-Ratelimit-Reset", fmt.Sprint(time.Now().Add(30*time.Minute+30*time.Second).Unix()))
				w.WriteHeader(c.code)
				w.Write([]byte(c.api))
				return
			}
			if r.URL.Path != "/"+updateRepo+"/releases/latest/download/update.json" || c.file == "" {
				w.WriteHeader(404)
				return
			}
			w.Write([]byte(c.file))
		}))
		wasA, wasW := githubAPI, githubWeb
		githubAPI, githubWeb = srv.URL, srv.URL
		u := &updater{}
		err := u.check(context.Background())
		githubAPI, githubWeb = wasA, wasW
		srv.Close()
		v := u.view()
		if v.Found != c.found || v.Notes != c.notes || asked != c.asked || (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: %+v, ошибка %v, API спрашивали: %v", name, v, err, asked)
		}
		if name == "файл" && u.found.url != srv.URL+"/"+updateRepo+"/releases/download/v99.1/"+assetName() {
			t.Error(u.found.url)
		}
	}
}
