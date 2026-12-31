package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGateway(t *testing.T) {
	w := newWorld(t)
	w.s.Cfg.PatchBundles = "com.meta.quest:gateway.facebook.com=gateway.example.test"
	h := New(w.s.Cfg, w.s.Store, w.s.Auth, nil, w.s.Blob, w.s.Graph, w.s.Log)
	ask := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://gateway.example.test"+path, strings.NewReader("hello omu_abc-DEF_1 bye"))
		r.Header.Set("X-Dgw-Authtoken", "omu_secret-1")
		rec := httptest.NewRecorder()
		h.Handler().ServeHTTP(rec, r)
		return rec
	}
	if c := ask("/ws/streamcontroller").Code; c != 503 || len(h.chatNotes.last) != 0 {
		t.Fatal(c, "noted without a bridge")
	}
	h.bridges.all = append(h.bridges.all, &bridge{ip: "192.0.2.1"})
	if c := ask("/ws/streamcontroller?t=omu_secret-1").Code; c != 503 || len(h.chatNotes.last) != 1 {
		t.Fatal(c)
	}
	n := h.chatNotes.last[0]
	if string(n.Body) != "hello omu_ bye" || strings.Contains(n.Request+n.Header["X-Dgw-Authtoken"][0], "secret") || !strings.Contains(n.Request, "/ws/streamcontroller") {
		t.Fatal(n)
	}
	head := httptest.NewRecorder()
	h.Handler().ServeHTTP(head, httptest.NewRequest("HEAD", "https://gateway.example.test/", nil))
	if head.Code != 200 || len(h.chatNotes.last) != 1 {
		t.Fatal(head.Code)
	}
	if c := ask("/readyz").Code; c != 200 {
		t.Fatal(c)
	}
}
