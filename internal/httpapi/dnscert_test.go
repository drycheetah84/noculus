package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"crypto/tls"
	"crypto/x509"
)

func TestDNSRecord(t *testing.T) {
	var calls []string
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" {
			writeJSON(w, 403, map[string]any{"success": false, "errors": []any{map[string]any{"code": 9109, "message": "Invalid access token"}}})
			return
		}
		calls = append(calls, r.Method+" "+r.URL.String())
		var result any = []any{map[string]any{"id": "z1", "name": "example.test"}}
		if r.Method == "POST" {
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["type"] != "TXT" || in["name"] != "_acme-challenge.gw.example.test" || in["content"] != `"proof"` {
				t.Error(in)
			}
			result = map[string]any{"id": "r1"}
		}
		writeJSON(w, 200, map[string]any{"success": true, "result": result})
	}))
	defer cf.Close()
	c := &dnsCert{host: "gw.example.test", token: "key", api: cf.URL}
	undo, err := c.record(t.Context(), "_acme-challenge.gw.example.test", "proof")
	must(t, err)
	undo()
	if len(calls) != 3 || calls[0] != "GET /zones?name=example.test" || calls[2] != "DELETE /zones/z1/dns_records/r1" {
		t.Fatal(calls)
	}
	c.token = "other"
	if _, err := c.record(t.Context(), "x", "y"); err == nil {
		t.Fatal("a refused key")
	}
	if _, err := c.get(nil); err == nil {
		t.Fatal("no certificate yet")
	}
	now := time.Now()
	if d := due(&tls.Certificate{Leaf: &x509.Certificate{NotBefore: now, NotAfter: now.Add(90 * 24 * time.Hour)}}); d.Sub(now) != 60*24*time.Hour {
		t.Fatal(d)
	}
}
