package httpapi

import (
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The headset's own chat screen (SocialPlatform) keeps its messages in a
// database that Meta's sync engine fills. Without its live connection it asks
// https://web.facebook.com/messaging/lightspeed/request, which patched systems
// turn into this server's name.

func (s *Server) chatSync(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "the request can't be read", "BadRequest", 400)
		return
	}
	s.chatNotes.add(r, s.requestToken(r), body)
	writeAPIError(w, http.StatusServiceUnavailable, "not available yet", "Unavailable", 2)
}

// chatNotes keeps the last requests for whoever has a bridge open in the same
// network, to find out what the engine sends. Sign-in tokens are left out.
type chatNotes struct {
	mu   sync.Mutex
	last []chatNote
}

type chatNote struct {
	ip      string
	At      time.Time           `json:"at"`
	Request string              `json:"request"`
	Header  map[string][]string `json:"header"`
	Body    []byte              `json:"body"`
}

func (n *chatNotes) add(r *http.Request, token string, body []byte) {
	hide := func(s string) string {
		if token == "" {
			return s
		}
		return strings.ReplaceAll(s, token, "TOKEN")
	}
	h := map[string][]string{}
	for k, v := range r.Header {
		switch k {
		case "Authorization", "Cookie", "X-Access-Token", "Cf-Connecting-Ip", "X-Forwarded-For", "Cf-Ipcountry":
			h[k] = []string{"(left out)"}
		default:
			h[k] = []string{hide(clip(strings.Join(v, ", "), 300))}
		}
	}
	u := *r.URL
	q := u.Query()
	for _, k := range []string{"access_token", "token"} {
		if q.Has(k) {
			q.Set(k, "TOKEN")
		}
	}
	u.RawQuery = q.Encode()
	n.mu.Lock()
	defer n.mu.Unlock()
	n.last = append(n.last, chatNote{clientIP(r), time.Now(), r.Method + " " + u.String(), h, []byte(hide(string(body[:min(len(body), 32<<10)])))})
	if len(n.last) > 16 {
		n.last = n.last[len(n.last)-16:]
	}
}

func (n *chatNotes) near(ip string) []chatNote {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := []chatNote{}
	for _, x := range n.last {
		if sameHome(x.ip, ip) {
			out = append(out, x)
		}
	}
	return out
}

// sameHome is whether two addresses belong to one connection to the internet.
func sameHome(a, b string) bool {
	x, y := net.ParseIP(a), net.ParseIP(b)
	if x == nil || y == nil {
		return false
	}
	if x.To4() != nil || y.To4() != nil {
		return x.Equal(y)
	}
	return x.Mask(net.CIDRMask(64, 128)).Equal(y.Mask(net.CIDRMask(64, 128)))
}
