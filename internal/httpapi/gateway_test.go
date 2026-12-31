package httpapi

import (
	"fmt"
	"net/http"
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
	// Straight on the internet: only this name, and no borrowed addresses.
	h.bridges.all[0].ip = "2001:db8::1"
	h.Cfg.GatewayHost = "gateway.example.test"
	direct := httptest.NewUnstartedServer(h.gatewayServer(nil).Handler)
	direct.EnableHTTP2 = true
	direct.StartTLS()
	defer direct.Close()
	send := func(host, token string) int {
		r, _ := http.NewRequest("POST", direct.URL+"/ws/x", strings.NewReader("hi"))
		r.Host = host
		r.Header.Set("CF-Connecting-IP", "2001:db8::1")
		r.Header.Set("Authtoken", token)
		res, err := direct.Client().Do(r)
		must(t, err)
		_ = res.Body.Close()
		return res.StatusCode
	}
	if c := send("noculus.example.test", ""); c != 404 {
		t.Fatal(c)
	}
	if c := send("gateway.example.test", w.ta); c != 503 || len(h.chatNotes.last) != 1 {
		t.Fatal(c, "noted a stranger")
	}
	h.chatNotes.meet(w.a.ID, "2001:db8::1")
	if c := send("gateway.example.test", w.ta); c != 503 || len(h.chatNotes.last) != 2 || h.chatNotes.last[1].ip != "2001:db8::1" {
		t.Fatal(c, len(h.chatNotes.last))
	}
	// Of anybody else only the outline is kept.
	if c := send("gateway.example.test", w.tb); c != 503 || len(h.chatNotes.last) != 3 {
		t.Fatal(c)
	}
	if n := h.chatNotes.last[2]; strings.Contains(fmt.Sprint(n.Header), w.tb[5:]) || strings.Contains(string(n.Body), "hi") {
		t.Fatal(n)
	}
	if c := ask("/readyz").Code; c != 200 {
		t.Fatal(c)
	}
}
