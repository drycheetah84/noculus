package httpapi

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quest-private/meta-backend/internal/dgw"
	"github.com/quest-private/meta-backend/internal/store"
)

// headset is the other end of a live connection.
type headset struct {
	t   *testing.T
	out *io.PipeWriter
	in  *bufio.Reader
	got chan dgw.Frame
}

func connect(t *testing.T, direct *httptest.Server, host, token string) (*headset, int) {
	t.Helper()
	return connectTo(t, direct, "/streamcontroller", host, token)
}

func connectTo(t *testing.T, direct *httptest.Server, path, host, token string) (*headset, int) {
	t.Helper()
	r, w := io.Pipe()
	q, _ := http.NewRequest("POST", direct.URL+path, r)
	q.Host = host
	if token != "" {
		q.Header.Set("Authorization", token) // the service leaves out the word before it
	}
	res, err := direct.Client().Do(q)
	must(t, err)
	t.Cleanup(func() { _ = w.Close(); _ = res.Body.Close() })
	h := &headset{t: t, out: w, in: bufio.NewReader(res.Body), got: make(chan dgw.Frame, 100)}
	if res.StatusCode == 200 {
		if res.ProtoMajor != 2 {
			t.Fatal(res.Proto)
		}
		go func() {
			defer close(h.got)
			for {
				f, err := dgw.Read(h.in)
				if err != nil {
					return
				}
				h.got <- f
			}
		}()
	}
	return h, res.StatusCode
}

func (h *headset) ask(id uint16, method, doc, vars string) {
	h.t.Helper()
	about, _ := json.Marshal(map[string]string{"x-dgw-app-XRSS-method": method, "x-dgw-app-XRSS-client_doc_id": doc})
	body := `{"variables":` + vars + `,"%options":{"useOSSResponseFormat":true}}`
	msg := append(binary.AppendUvarint([]byte{0x2c, 0x18}, uint64(len(body))), body+"\x00\x00"...)
	_, err := h.out.Write(append(dgw.Frame{Kind: dgw.Open, Stream: id, Body: about}.Bytes(), dgw.Frame{Kind: dgw.Data, Stream: id, WantAck: true, Body: msg}.Bytes()...))
	must(h.t, err)
}

// next waits for a frame; none means that nothing should come.
func (h *headset) next(wait time.Duration) *dgw.Frame {
	select {
	case f, ok := <-h.got:
		if ok {
			return &f
		}
		return nil
	case <-time.After(wait):
		return nil
	}
}

func (h *headset) expect(kind byte, id uint16, part string) string {
	h.t.Helper()
	f := h.next(8 * time.Second)
	if f == nil || f.Kind != kind || f.Stream != id || !strings.Contains(string(f.Body), part) {
		h.t.Fatalf("wanted %d %d %q, got %+v", kind, id, part, f)
	}
	return string(f.Body)
}

func TestGateway(t *testing.T) {
	w := newWorld(t)
	w.s.Cfg.PatchBundles = "com.meta.quest:gateway.facebook.com=gw.example.test:8443"
	s := New(w.s.Cfg, w.s.Store, w.s.Auth, nil, w.s.Blob, w.s.Graph, w.s.Log)
	for path, want := range map[string]int{"HEAD /": 200, "GET /readyz": 200, "GET /": 404, "POST /graphql/x": 404, "POST /rpsignaling": 401} {
		method, p, _ := strings.Cut(path, " ")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(method, "https://gw.example.test"+p, nil))
		if rec.Code != want {
			t.Fatal(path, rec.Code)
		}
	}
	s.Cfg.GatewayHost = "gw.example.test"
	direct := httptest.NewUnstartedServer(s.gatewayServer(nil).Handler)
	direct.EnableHTTP2 = true
	direct.StartTLS()
	t.Cleanup(direct.Close)
	if _, c := connect(t, direct, "noculus.example.test", w.ta); c != 404 {
		t.Fatal(c)
	}
	for _, token := range []string{"", "omu_wrong"} {
		if _, c := connect(t, direct, "gw.example.test", token); c != 401 {
			t.Fatal(c)
		}
	}
	h, c := connect(t, direct, "gw.example.test:8443", w.ta)
	if c != 200 {
		t.Fatal(c)
	}
	_, err := h.out.Write([]byte{dgw.Ping})
	must(t, err)
	if f := h.next(5 * time.Second); f == nil || f.Kind != dgw.Pong {
		t.Fatal(f)
	}

	// A group's screen hears of a new name.
	d, err := w.s.Store.CreateGroup(t.Context(), store.Group{Creator: w.a.ID, IsDirect: true}, []string{w.b.ID})
	must(t, err)
	const group = "16198350459404909066284604536"
	vars := `{"group_id":"` + d.ID + `","groupID":"` + d.ID + `","id":"` + d.ID + `"}`
	h.ask(3, "FBLQ:OCFetchDetailedGroupLiveQuery", group, vars)
	h.expect(dgw.Open, 3, "200")
	h.expect(dgw.Ack, 3, "")
	if got := h.expect(dgw.Data, 3, `{"data":{"fetch__XOCGroup":`); !strings.HasPrefix(got, "\x5c\x29\x3c\x15\x02\x00\x15\x04\x00\x4c\x18") {
		t.Fatalf("%x", got[:20])
	}
	h.ask(5, "FBGQLS:CurrentPartySubscription", "104263392615628465134417677124", `{"input":{}}`)
	h.expect(dgw.Open, 5, "200")
	h.expect(dgw.Ack, 5, "")
	if f := h.expect(dgw.Data, 5, ""); strings.Contains(f, "data") {
		t.Fatal("a subscription began with an answer")
	}
	// Looking must not count as a change, or it would never end.
	if f := h.next(3 * livePause); f != nil {
		t.Fatalf("news without a change: %s", f.Body)
	}
	must(t, w.s.Store.UpdateUserNames(t.Context(), w.b.ID, "bobby", "Bobby the Second"))
	h.expect(dgw.Data, 3, "Bobby the Second")

	// Nothing that changes something, and nothing after the end.
	h.ask(7, "FBLQ:SomethingElse", "1", `{}`)
	h.expect(dgw.Open, 7, "200")
	h.expect(dgw.Ack, 7, "")
	if f := h.expect(dgw.Data, 7, ""); strings.Contains(f, "data") {
		t.Fatal(f)
	}
	_, err = h.out.Write(dgw.Frame{Kind: dgw.End, Stream: 3}.Bytes())
	must(t, err)
	h.expect(dgw.End, 3, "")
	must(t, w.s.Store.UpdateUserNames(t.Context(), w.b.ID, "bobby", "Bobby the Third"))
	if f := h.next(2 * livePause); f != nil {
		t.Fatal(f)
	}
	_ = h.out.Close()
	for range 50 {
		s.live.mu.Lock()
		n := s.live.n
		s.live.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the connection stays counted")
}
