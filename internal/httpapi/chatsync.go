package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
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
	if ip := clientIP(r); s.bridges.near(ip) {
		s.chatNotes.add(r, s.requestToken(r), body)
	}
	p := s.authed(w, r, true)
	if p == nil {
		return
	}
	if ip := clientIP(r); s.bridges.near(ip) {
		s.chatNotes.meet(p.User.ID, ip)
	}
	var in struct {
		Tasks []graphapi.ChatTask `json:"tasks"`
	}
	kind, payload := chatForm(r.Header.Get("Content-Type"), body)
	if err := json.Unmarshal(payload, &in); err != nil || kind != "3" {
		s.Log.Info("unknown request of the chat engine", "type", kind)
		writeAPIError(w, http.StatusBadRequest, "not a request of the chat engine", "BadRequest", 400)
		return
	}
	out, err := s.Graph.SyncChats(r.Context(), *p.User, in.Tasks)
	if errors.Is(err, graphapi.ChatProblem) {
		writeAPIError(w, http.StatusBadRequest, "not a request of the chat engine", "BadRequest", 400)
		return
	}
	if err != nil {
		if r.Context().Err() == nil {
			s.fail(w, r, err)
		}
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(out)
}

// chatForm reads the two fields of the engine's form. The form's end lacks the
// closing "--", so Go's reader reports an error after the last field.
func chatForm(contentType string, body []byte) (kind string, payload []byte) {
	_, p, err := mime.ParseMediaType(contentType)
	if err != nil {
		return "", nil
	}
	for _, part := range bytes.Split(append([]byte("\r\n"), body...), []byte("\r\n--"+p["boundary"])) {
		head, value, ok := bytes.Cut(part, []byte("\r\n\r\n"))
		if !ok {
			continue
		}
		switch {
		case bytes.Contains(head, []byte(`name="request_type"`)):
			kind = string(value)
		case bytes.Contains(head, []byte(`name="request_payload"`)):
			payload = value
		}
	}
	return kind, payload
}

// chatNotes keeps the last requests, and only for whoever has a bridge open in the same
// network, to find out what the engine sends. Sign-in tokens are left out.
type chatNotes struct {
	mu   sync.Mutex
	last []chatNote
	met  map[string]meeting // users whose headset is in a bridge's network
}

// outline notes what a stranger's request looks like, without what is in it, for
// the bridge that met a headset last.
func (n *chatNotes) outline(r *http.Request, size int) {
	n.mu.Lock()
	var ip string
	var at time.Time
	for _, m := range n.met {
		if m.at.After(at) && time.Since(m.at) < time.Hour {
			ip, at = m.ip, m.at
		}
	}
	n.mu.Unlock()
	if ip == "" {
		return
	}
	c := r.Clone(r.Context())
	c.URL.RawQuery = ""
	for k, vs := range c.Header {
		for i, v := range vs {
			vs[i] = strconv.Itoa(len(v)) + " characters: " + v[:min(len(v), 5)] + "..."
		}
		c.Header[k] = vs
	}
	n.addFor(ip, c, "", []byte(fmt.Sprintf("%d characters of query, %d bytes", len(r.URL.RawQuery), size)))
}

type meeting struct {
	ip string
	at time.Time
}

// friend returns the address that such a user's headset has on the site. The
// gateway may see another address than the site: IPv4 for one, IPv6 for the other.
func (n *chatNotes) friend(s *Server, r *http.Request, body []byte) string {
	texts := []string{r.URL.RawQuery, string(body)}
	for _, v := range r.Header {
		texts = append(texts, v...)
	}
	for _, t := range texts {
		p, err := s.Auth.Resolve(r.Context(), tokenRE.FindString(t))
		if err == nil && p.User != nil {
			n.mu.Lock()
			defer n.mu.Unlock()
			if m := n.met[p.User.ID]; time.Since(m.at) < time.Hour {
				return m.ip
			}
			return ""
		}
	}
	return ""
}

var tokenRE = regexp.MustCompile(`omu_[A-Za-z0-9_-]+`)

func (n *chatNotes) anybody() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.met) > 0
}

func (n *chatNotes) meet(user, ip string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.met == nil {
		n.met = map[string]meeting{}
	}
	n.met[user] = meeting{ip, time.Now()}
}

type chatNote struct {
	ip      string
	At      time.Time           `json:"at"`
	Request string              `json:"request"`
	Header  map[string][]string `json:"header"`
	Body    []byte              `json:"body"`
}

func (n *chatNotes) add(r *http.Request, token string, body []byte) {
	n.addFor(clientIP(r), r, token, body)
}

func (n *chatNotes) addFor(ip string, r *http.Request, token string, body []byte) {
	hide := func(s string) string {
		if token != "" {
			s = strings.ReplaceAll(s, token, "TOKEN")
		}
		return hideTokens(s)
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
	n.last = append(n.last, chatNote{ip, time.Now(), r.Method + " " + r.Host + hide(u.String()), h, []byte(hide(string(body[:min(len(body), 32<<10)])))})
	if len(n.last) > 40 {
		n.last = n.last[len(n.last)-40:]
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

// handleChatFile serves a voice message or picture to whoever has its address.
func (s *Server) handleChatFile(w http.ResponseWriter, r *http.Request) {
	f, err := s.Graph.OpenChatFile(r.Context(), r.PathValue("id"), r.PathValue("key"))
	if err != nil {
		s.fail(w, r, store.ErrNotFound)
		return
	}
	typ, name := asStringAny(f.Data["mime"]), ""
	if !(strings.HasPrefix(typ, "audio/") || strings.HasPrefix(typ, "video/") || strings.HasPrefix(typ, "image/") && !strings.Contains(typ, "svg")) {
		typ, name = "application/octet-stream", f.ID // shown nowhere, only offered as a download
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	s.serveBlob(w, r, asStringAny(f.Data["path"]), name, typ, f.CreatedAt)
}
