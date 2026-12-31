package httpapi

import (
	"strings"
	"testing"
	"time"
)

func TestBridge(t *testing.T) {
	w := newWorld(t)
	made := w.want(201, w.call("POST", "/bridge", "", map[string]any{}))
	host, code := made.str("host"), made.str("code")
	if len(host) != 32 || len(code) != 32 || host == code {
		t.Fatal(made)
	}
	job := map[string]any{"kind": "shell", "command": "id"}
	// Neither side's secret works for the other one, nor does an account.
	for _, tok := range []string{"", "x", host, w.ta} {
		w.want(404, w.call("POST", "/bridge/run", tok, job))
	}
	w.want(404, w.call("POST", "/bridge/next", code, map[string]any{}))
	w.want(404, w.call("DELETE", "/bridge", code, nil))
	w.want(400, w.call("POST", "/bridge/run", code, map[string]any{"kind": "local", "command": "id"}))

	id := w.want(202, w.call("POST", "/bridge/run", code, job)).str("id")
	got := w.want(200, w.call("POST", "/bridge/next", host, map[string]any{}))
	if got.str("id") != id || got.str("command") != "id" {
		t.Fatal(got)
	}
	// The next question brings the answer, and here also another job.
	w.want(202, w.call("POST", "/bridge/run", code, job))
	w.want(200, w.call("POST", "/bridge/next", host, map[string]any{"id": id, "ok": true, "output": "dWlkPTA="}))
	if r := w.want(200, w.call("GET", "/bridge/result/"+id, code, nil)); r.str("output") != "dWlkPTA=" || r.j["ok"] != true {
		t.Fatal(r)
	}
	w.want(404, w.call("GET", "/bridge/result/"+id, code, nil))
	w.want(400, w.call("POST", "/messaging/lightspeed/request?access_token="+w.ta, "", map[string]any{"a": w.ta}))
	if r := w.want(200, w.call("GET", "/bridge/notes", code, nil)); len(r.j["notes"].([]any)) != 1 || strings.Contains(string(r.raw), w.ta) {
		t.Fatal(string(r.raw))
	}
	w.want(404, w.call("GET", "/bridge/notes", w.ta, nil))
	if sameHome("1.2.3.4", "1.2.3.5") || !sameHome("1.2.3.4", "1.2.3.4") || !sameHome("2001:db8:1:2::3", "2001:db8:1:2:9::1") || sameHome("2001:db8:1:2::3", "2001:db8:1:3::3") || sameHome("", "") {
		t.Fatal("same home")
	}
	w.want(200, w.call("DELETE", "/bridge", host, nil))
	w.want(404, w.call("POST", "/bridge/run", code, job))

	// After a restart the same secrets work again, but not twice.
	same := map[string]any{"host": host, "code": code}
	if r := w.want(201, w.call("POST", "/bridge", "", same)); r.str("code") != code {
		t.Fatal(r)
	}
	w.want(202, w.call("POST", "/bridge/run", code, job))
	w.want(400, w.call("POST", "/bridge", "", same))
	w.want(400, w.call("POST", "/bridge", "", map[string]any{"host": "short", "code": "short"}))
	w.want(200, w.call("DELETE", "/bridge", host, nil))

	// One that went quiet or got old is closed.
	made = w.want(201, w.call("POST", "/bridge", "", map[string]any{}))
	w.s.bridges.mu.Lock()
	w.s.bridges.all[0].seen = time.Now().Add(-2 * bridgeQuiet)
	w.s.bridges.mu.Unlock()
	w.want(404, w.call("POST", "/bridge/run", made.str("code"), job))
}

func TestBridgeGuessing(t *testing.T) {
	w := newWorld(t)
	for range 200 {
		if w.call("POST", "/bridge/run", "guess", map[string]any{"kind": "shell"}).code == 429 {
			return
		}
	}
	t.Fatal("guessing codes is not limited")
}
