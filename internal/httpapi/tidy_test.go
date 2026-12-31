package httpapi

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestPathsOfSystemApps(t *testing.T) {
	w := newWorld(t)
	for _, path := range []string{"//graphql", "/graphql", "/v1.20/graphql", "//v1.20//graphql"} {
		r := httptest.NewRequest("POST", "https://api.example.test/graphql", strings.NewReader(url.Values{"doc_id": {"1"}}.Encode()))
		r.URL.Path = path
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		w.h.ServeHTTP(rec, r)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"data"`) {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if r := w.call("GET", "/api/v1/me", w.ta, nil); r.code != 200 {
		t.Error("own API:", r.code)
	}
}
