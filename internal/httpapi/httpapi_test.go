package httpapi

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/blob"
	"github.com/quest-private/meta-backend/internal/config"
	"github.com/quest-private/meta-backend/internal/database"
	"github.com/quest-private/meta-backend/internal/graphapi"
	"github.com/quest-private/meta-backend/internal/store"
)

type world struct {
	t      *testing.T
	s      *Server
	h      http.Handler
	a, b   store.User
	ta, tb string
	app    store.App
	dev    store.Device
}

// newWorld uses a throwaway database next to META_TEST_DATABASE_URL.
func newWorld(t *testing.T) *world {
	base := os.Getenv("META_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("META_TEST_DATABASE_URL is not set")
	}
	t.Parallel()
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	must(t, err)
	name := fmt.Sprintf("meta_http_%d", time.Now().UnixNano())
	_, err = admin.Exec(ctx, "CREATE DATABASE "+name)
	must(t, err)
	u, err := url.Parse(base)
	must(t, err)
	u.Path = "/" + name
	pool, err := database.Connect(ctx, u.String())
	must(t, err)
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		admin.Close()
	})
	must(t, database.Migrate(ctx, pool))
	st := &store.Store{Pool: pool}
	ah := &auth.Service{Store: st, UserTTL: time.Hour}
	bl, err := blob.New(t.TempDir())
	must(t, err)
	log := slog.New(slog.DiscardHandler)
	g := graphapi.NewService(st, ah, nil, bl, log, "https://api.example.test")
	cfg := config.Config{PublicBaseURL: "https://api.example.test", AdminToken: "admin-secret", SessionTTL: time.Hour, MaxUploadBytes: 64 << 20, UserQuotaBytes: 64 << 20, RegistrationOpen: true}
	w := &world{t: t, s: New(cfg, st, ah, nil, bl, g, log)}
	w.h = w.s.Handler()
	w.a, w.ta, err = ah.Register(ctx, "alice@example.test", "alice", "Alice", "correct horse battery")
	must(t, err)
	w.b, w.tb, err = ah.Register(ctx, "bobby@example.test", "bobby", "Bobby", "correct horse battery")
	must(t, err)
	w.app, err = st.CreateApp(ctx, store.App{PackageName: "com.example.game", DisplayName: "Example Game", DeveloperName: "Me", Category: "GAMES", Published: true})
	must(t, err)
	must(t, st.GrantEntitlement(ctx, w.a.ID, w.app.ID, "test"))
	w.dev, err = st.CreateDevice(ctx, "Quest 3", "SERIAL1", "SOC1", []byte("{}"))
	must(t, err)
	must(t, st.BindDeviceUser(ctx, w.dev.ID, w.a.ID))
	return w
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type reply struct {
	code int
	raw  []byte
	h    http.Header
	j    map[string]any
}

func (r reply) str(k string) string { s, _ := r.j[k].(string); return s }

// call sends body as given (reader), as a form (url.Values) or as JSON.
func (w *world) call(method, target, token string, body any, headers ...string) reply {
	w.t.Helper()
	var rd io.Reader
	typ := ""
	switch b := body.(type) {
	case nil:
	case io.Reader:
		rd = b
	case url.Values:
		rd, typ = strings.NewReader(b.Encode()), "application/x-www-form-urlencoded"
	default:
		j, _ := json.Marshal(b)
		rd, typ = bytes.NewReader(j), "application/json"
	}
	req := httptest.NewRequest(method, target, rd)
	if typ != "" {
		req.Header.Set("Content-Type", typ)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	out := reply{code: rec.Code, raw: rec.Body.Bytes(), h: rec.Header()}
	_ = json.Unmarshal(out.raw, &out.j)
	return out
}

func (w *world) want(code int, r reply) reply {
	w.t.Helper()
	if r.code != code {
		w.t.Fatalf("status %d, want %d: %.300s", r.code, code, r.raw)
	}
	return r
}

func form(kv ...string) url.Values {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v
}

func multi(t *testing.T, parts ...string) (io.Reader, string) { // name, filename, content
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	for i := 0; i+2 < len(parts); i += 3 {
		var pw io.Writer
		var err error
		if parts[i+1] == "" {
			pw, err = m.CreateFormField(parts[i])
		} else {
			pw, err = m.CreateFormFile(parts[i], parts[i+1])
		}
		must(t, err)
		_, _ = io.WriteString(pw, parts[i+2])
	}
	must(t, m.Close())
	return &b, m.FormDataContentType()
}

func picture(w, h int) string {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		img.Set(i%w, i/w, color.RGBA{uint8(i), 80, 200, 255})
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.String()
}

// seal encrypts a password the way libcryptopub.so does.
func seal(t *testing.T, id int, key, pw string) string {
	block, _ := pem.Decode([]byte(key))
	if block == nil {
		t.Fatal("no PEM key")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	must(t, err)
	aesKey, iv, ts := make([]byte, 32), make([]byte, 12), fmt.Sprint(time.Now().Unix())
	_, _ = rand.Read(aesKey)
	_, _ = rand.Read(iv)
	ek, err := rsa.EncryptPKCS1v15(rand.Reader, pub.(*rsa.PublicKey), aesKey)
	must(t, err)
	c, _ := aes.NewCipher(aesKey)
	gcm, _ := cipher.NewGCM(c)
	ct := gcm.Seal(nil, iv, []byte(pw), []byte(ts))
	body, tag := ct[:len(ct)-16], ct[len(ct)-16:]
	out := append([]byte{1, byte(id)}, iv...)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(ek)))
	out = append(append(append(out, ek...), tag...), body...)
	return "#PWD_ENC:2:" + ts + ":" + base64.StdEncoding.EncodeToString(out)
}

func TestEncryptedLogin(t *testing.T) {
	w := newWorld(t)
	k := w.want(200, w.call("GET", "/pwd_key_fetch?version=2&flow=login", "", nil))
	id := int(k.j["key_id"].(float64))
	good := seal(t, id, k.str("public_key"), "correct horse battery")
	r := w.want(200, w.call("POST", "/v1.0/accounts_login", "", form("contact_point", "alice@example.test", "password", good)))
	if r.str("access_token") == "" || r.str("user_id") != w.a.OculusID {
		t.Fatalf("%s", r.raw)
	}
	w.want(200, w.call("GET", "/api/v1/me", r.str("access_token"), nil))
	w.want(401, w.call("POST", "/accounts_login", "", form("contact_point", "alice", "password", seal(t, id, k.str("public_key"), "wrong"))))
	w.want(400, w.call("POST", "/accounts_login", "", form("contact_point", "alice", "password", "#PWD_ENC:1:1:AAAA")))
	for i := 0; i < 20; i++ {
		r = w.call("POST", "/accounts_login", "", form("contact_point", "bobby", "password", "wrong"))
	}
	w.want(429, r)
	w.want(200, w.call("POST", "/accounts_login", "", form("contact_point", "alice", "password", good)))
}

func TestPIN(t *testing.T) {
	w := newWorld(t)
	ok := func(r reply, want bool) {
		t.Helper()
		if w.want(200, r); r.j["success"] != want {
			t.Fatalf("%s", r.raw)
		}
	}
	ok(w.call("POST", "/verify_pin?pin=1234", w.ta, nil), false)
	ok(w.call("POST", "/change_pin", w.ta, form("current_password", "wrong", "pin", "1234")), false)
	ok(w.call("POST", "/change_pin", w.ta, form("current_password", "correct horse battery", "pin", "1234")), true)
	ok(w.call("POST", "/verify_pin?pin=1234", w.ta, nil), true)
	ok(w.call("POST", "/verify_pin?pin=1234", w.tb, nil), false)
	for i := 0; i < 10; i++ {
		w.call("POST", "/verify_pin?pin=9999", w.ta, nil)
	}
	w.want(429, w.call("POST", "/verify_pin?pin=1234", w.ta, nil))
}

func TestAppTokens(t *testing.T) {
	w := newWorld(t)
	issue := func(token, pkg string) reply {
		return w.call("POST", "/authenticate_application", token, form("package_name", pkg, "device_scoped", "true"))
	}
	game := w.want(200, issue(w.ta, w.app.PackageName)).str("access_token")
	sys := w.want(200, issue(w.ta, "com.oculus.metacam")).str("access_token")
	fake := w.want(200, issue(w.ta, "com.oculus.evil")).str("access_token")
	w.want(200, w.call("GET", "/api/v1/me/media", sys, nil))
	for _, tok := range []string{game, fake} {
		w.want(401, w.call("GET", "/api/v1/me/media", tok, nil))
		w.want(401, issue(tok, "com.oculus.metacam"))
		w.want(401, w.call("POST", "/change_pin", tok, form("current_password", "correct horse battery", "pin", "1234")))
		w.want(403, w.call("POST", "/photoshub_upload_media/k", tok, strings.NewReader("x"), "X-Entity-Length", "1"))
	}
	me := w.want(200, w.call("GET", "/me?fields=id,alias", game, nil))
	if me.str("id") != w.a.OculusID {
		t.Fatalf("%s", me.raw)
	}
	s := w.want(200, w.call("POST", "/auth/create_session_for_app", w.ta, form("new_app_id", w.app.ID)))
	if s.str("uid") != w.a.OculusID || s.str("access_token") == "" {
		t.Fatalf("%s", s.raw)
	}
}

func TestMedia(t *testing.T) {
	w := newWorld(t)
	pic := picture(600, 300)
	m := w.want(201, w.call("POST", "/api/v1/me/media?name=a.png", w.ta, strings.NewReader(pic)))
	if m.j["width"] != 600.0 || m.str("mime_type") != "image/png" {
		t.Fatalf("%s", m.raw)
	}
	path := "/media/" + m.str("id")
	w.want(403, w.call("GET", path, "", nil))
	w.want(403, w.call("GET", path, w.tb, nil))
	if r := w.want(200, w.call("GET", path, w.ta, nil)); string(r.raw) != pic {
		t.Fatal("different bytes")
	}
	signed := strings.TrimPrefix(m.str("url"), "https://api.example.test")
	w.want(200, w.call("GET", signed, "", nil))
	w.want(403, w.call("GET", signed+"0", "", nil))
	th := w.want(200, w.call("GET", strings.TrimPrefix(m.str("thumbnail_url"), "https://api.example.test"), "", nil))
	c, f, err := image.DecodeConfig(bytes.NewReader(th.raw))
	if err != nil || f != "jpeg" || c.Width != 240 || c.Height != 120 {
		t.Fatal(c, f, err)
	}
	if r := w.want(200, w.call("GET", "/media/avatar/"+w.a.OculusID, "", nil)); r.h.Get("Content-Type") != "image/png" {
		t.Fatal(r.h)
	}

	html := w.want(201, w.call("POST", "/api/v1/me/media?name=x.png", w.ta, strings.NewReader("<html><script>alert(1)</script>")))
	r := w.want(200, w.call("GET", "/media/"+html.str("id"), w.ta, nil))
	if !strings.HasPrefix(r.h.Get("Content-Disposition"), "attachment") || !strings.Contains(r.h.Get("Content-Security-Policy"), "sandbox") {
		t.Fatal(r.h)
	}
	w.want(404, w.call("DELETE", "/api/v1/me/media/"+m.str("id"), w.tb, nil))
	w.want(200, w.call("DELETE", "/api/v1/me/media/"+m.str("id"), w.ta, nil))
	w.want(404, w.call("GET", signed, "", nil))

	body, typ := multi(t, "avatar_metadata", "", "{}", "avatar_image", "me.png", pic)
	av := w.want(200, w.call("POST", "/user_update_avatar_metadata", w.ta, body, "Content-Type", typ))
	w.want(200, w.call("GET", strings.TrimPrefix(av.str("uri"), "https://api.example.test"), "", nil))

	w.s.Cfg.UserQuotaBytes = 1
	w.want(507, w.call("POST", "/api/v1/me/media", w.ta, strings.NewReader(pic)))
}

func TestResumableUpload(t *testing.T) {
	w := newWorld(t)
	pic := picture(64, 64)
	total := fmt.Sprint(len(pic))
	const path = "/photoshub_upload_media/key1"
	at := func(token string) float64 {
		return w.want(200, w.call("GET", path, token, nil)).j["offset"].(float64)
	}
	if at(w.ta) != 0 {
		t.Fatal("not empty")
	}
	w.want(401, w.call("GET", path, "", nil))
	w.want(400, w.call("POST", path, w.ta, strings.NewReader(pic)))
	w.want(416, w.call("POST", path, w.ta, strings.NewReader(pic), "X-Entity-Length", total, "Offset", "10"))
	w.want(200, w.call("POST", path, w.ta, strings.NewReader(pic[:100]), "X-Entity-Length", total, "Offset", "0"))
	if at(w.ta) != 100 || at(w.tb) != 0 {
		t.Fatal("wrong offset")
	}
	w.want(400, w.call("POST", path, w.ta, strings.NewReader(pic+"extra"), "X-Entity-Length", total, "Offset", "0"))
	w.want(200, w.call("POST", path, w.ta, strings.NewReader(pic[:100]), "X-Entity-Length", total, "Offset", "0"))
	done := w.want(200, w.call("POST", path, w.ta, strings.NewReader(pic[100:]), "X-Entity-Length", total, "Offset", "100", "X-Entity-Name", "shot.png"))
	id := done.str("media_id")
	if id == "" || done.str("h") == "" {
		t.Fatalf("%s", done.raw)
	}
	if r := w.want(200, w.call("GET", "/media/"+id, w.ta, nil)); string(r.raw) != pic {
		t.Fatal("different bytes")
	}
	again := w.want(200, w.call("POST", path, w.ta, strings.NewReader(pic), "X-Entity-Length", total, "Offset", "0"))
	if again.str("media_id") != id || w.call("GET", path, w.ta, nil).j["duplicate"] != true {
		t.Fatalf("%s", again.raw)
	}
	w.want(200, w.call("POST", "/oc_vr_to_app_share", w.ta, nil, "media_id", id))
	w.want(404, w.call("POST", "/oc_vr_to_app_share", w.tb, nil, "media_id", id))
}

func TestCloudBackup(t *testing.T) {
	w := newWorld(t)
	up := func(user, token, pkg, content string) reply {
		body, typ := multi(t, "file", "b.bin", content)
		return w.call("POST", "/v2.0/"+user+"/user_cloud_backup?package="+pkg+"&backup_type=full&device_serial=SERIAL1&apk_version_code=3", token, body, "Content-Type", typ)
	}
	w.want(403, up(w.a.OculusID, w.tb, w.app.PackageName, "x"))
	w.want(400, up(w.a.OculusID, w.ta, "com.example.other", "x"))
	first := w.want(200, up(w.a.OculusID, w.ta, w.app.PackageName, "save 0")).str("id")
	last := ""
	for i := 1; i <= backupsKept; i++ {
		last = w.want(200, up(w.a.OculusID, w.ta, w.app.PackageName, fmt.Sprint("save ", i))).str("id")
	}
	w.want(404, w.call("GET", "/backups/download/"+first, w.ta, nil))
	w.want(404, w.call("GET", "/backups/download/"+last, w.tb, nil))
	w.want(401, w.call("GET", "/backups/download/"+last, "", nil))
	link, err := w.s.Graph.SignedURL(context.Background(), "/backups/download/"+last)
	must(t, err)
	if r := w.want(200, w.call("GET", strings.TrimPrefix(link, "https://api.example.test"), "", nil)); string(r.raw) != fmt.Sprint("save ", backupsKept) {
		t.Fatalf("%s", r.raw)
	}
}

func TestBugReport(t *testing.T) {
	w := newWorld(t)
	up := w.want(200, w.call("POST", "/oc_bug_reports/log", w.ta, strings.NewReader("big log"), "X-Entity-Length", "7", "Offset", "0"))
	send := func(token string) reply {
		body, typ := multi(t, "app_id", "", "5", "error_description", "", "it broke", "screenshot", "s.png", picture(4, 4), "logs", "", up.str("h"))
		return w.call("POST", "/report_bug", token, body, "Content-Type", typ)
	}
	w.want(401, send(""))
	if r := w.want(200, send(w.ta)); r.j["success"] != true {
		t.Fatalf("%s", r.raw)
	}
	w.want(401, w.call("GET", "/admin/v1/bug-reports", w.ta, nil))
	r := w.want(200, w.call("GET", "/admin/v1/bug-reports", "admin-secret", nil))
	rep := r.j["bug_reports"].([]any)[0].(map[string]any)
	files := rep["files"].([]any)
	if rep["fields"].(map[string]any)["error_description"] != "it broke" || len(files) != 2 {
		t.Fatalf("%s", r.raw)
	}
	for _, f := range files {
		if f := f.(map[string]any); f["field"] == "logs" {
			got := w.want(200, w.call("GET", strings.TrimPrefix(f["url"].(string), "https://api.example.test"), "admin-secret", nil))
			if string(got.raw) != "big log" {
				t.Fatalf("%s", got.raw)
			}
			return
		}
	}
	t.Fatal("uploaded log not linked")
}

func TestSocial(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	beat := func(token, status, app, rich string) reply {
		return w.want(200, w.call("POST", "/user_heartbeat?current_status="+status, token, form("app_id_override", app, "rich_presence_options", rich)))
	}
	if r := beat(w.ta, "ONLINE", w.app.ID, `{"api_name":"lobby","is_joinable":true,"lobby_session_id":"L1"}`); r.j["seconds_until_next_call_due"].(float64) <= 0 {
		t.Fatalf("%s", r.raw)
	}
	beat(w.tb, "ONLINE", w.app.ID, `{"api_name":"lobby","lobby_session_id":"L1"}`)
	p, err := w.s.Store.PresenceOf(ctx, w.a.ID)
	if err != nil || !p.Online() || p.AppID != w.app.ID || p.Destination != "lobby" || !p.Joinable {
		t.Fatalf("%+v %v", p, err)
	}
	met, err := w.s.Store.EdgeTargets(ctx, w.a.ID, store.EdgeMet)
	if err != nil || len(met) != 1 || met[0].ID != w.b.ID {
		t.Fatal("not recorded as met", met, err)
	}
	beat(w.ta, "OFFLINE", "", "")
	if p, _ = w.s.Store.PresenceOf(ctx, w.a.ID); p.Online() {
		t.Fatal("still online")
	}

	party := w.want(200, w.call("POST", "/api/v1/party/create", w.ta, nil))
	w.want(403, w.call("POST", "/api/v1/parties/"+party.str("id")+"/join", w.tb, nil))
	w.want(404, w.call("GET", "/api/v1/party/current", w.tb, nil))
	w.want(404, w.call("GET", "/api/v1/groups/"+party.str("group_id")+"/messages", w.tb, nil))
	w.want(201, w.call("POST", "/api/v1/groups/"+party.str("group_id")+"/messages", w.ta, map[string]any{"body": "hi"}))
	if r := w.want(200, w.call("GET", "/api/v1/groups/"+party.str("group_id")+"/messages", w.ta, nil)); len(r.j["messages"].([]any)) != 1 {
		t.Fatalf("%s", r.raw)
	}
	w.want(200, w.call("POST", "/api/v1/party/leave", w.ta, nil))

	w.want(201, w.call("POST", "/api/v1/me/remote-installs", w.ta, map[string]any{"device_id": w.dev.ID, "app_id": w.app.ID}))
	w.want(400, w.call("POST", "/api/v1/me/remote-installs", w.tb, map[string]any{"device_id": w.dev.ID, "app_id": w.app.ID}))
	w.want(201, w.call("POST", "/api/v1/me/remote-launches", w.ta, map[string]any{"app_id": w.app.ID}))
	w.want(201, w.call("POST", "/admin/v1/users/"+w.a.ID+"/notifications", "admin-secret", map[string]any{"title": "Hello"}))
	if r := w.want(200, w.call("GET", "/api/v1/me/notifications", w.ta, nil)); len(r.j["notifications"].([]any)) != 1 {
		t.Fatalf("%s", r.raw)
	}
}

func TestRemoteWipe(t *testing.T) {
	w := newWorld(t)
	path := "/api/v1/me/devices/" + w.dev.ID + "/remote-wipe"
	status := func() string { return w.want(200, w.call("GET", path, w.ta, nil)).str("remote_wipe_status") }
	good := map[string]any{"confirm_serial": "SERIAL1", "password": "correct horse battery"}
	w.want(404, w.call("POST", path, w.tb, good))
	w.want(400, w.call("POST", path, w.ta, map[string]any{"password": "correct horse battery"}))
	w.want(403, w.call("POST", path, w.ta, map[string]any{"confirm_serial": "SERIAL1", "password": "wrong"}))
	if status() != "NONE" {
		t.Fatal("wipe queued without confirmation")
	}
	w.want(200, w.call("POST", path, w.ta, good))
	if status() != "PENDING" {
		t.Fatal(status())
	}
	w.want(200, w.call("DELETE", path, w.ta, nil))
	if status() != "NONE" {
		t.Fatal(status())
	}
}

func TestLoginNonce(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	n := w.want(201, w.call("POST", "/api/v1/auth/nonce", "", nil))
	req := map[string]any{"nonce": n.str("nonce"), "poll_secret": n.str("poll_secret")}
	w.want(202, w.call("POST", "/api/v1/auth/nonce/exchange", "", req))
	rec, err := w.s.Store.RecordByID(ctx, "login_nonce", n.str("nonce"))
	must(t, err)
	rec.Status = "APPROVED"
	rec.Data["approved_by"] = w.a.ID
	_, err = w.s.Store.PutRecord(ctx, rec, time.Minute)
	must(t, err)
	w.want(404, w.call("POST", "/api/v1/auth/nonce/exchange", "", map[string]any{"nonce": n.str("nonce"), "poll_secret": "x"}))
	tok := w.want(200, w.call("POST", "/api/v1/auth/nonce/exchange", "", req)).str("access_token")
	w.want(200, w.call("GET", "/api/v1/me", tok, nil))
	w.want(404, w.call("POST", "/api/v1/auth/nonce/exchange", "", req))
}

func TestCast(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	link, err := w.s.Store.PutRecord(ctx, store.Record{Kind: "cast_link", UserID: w.a.ID, Data: map[string]any{"pin": "AB12"}}, time.Hour)
	must(t, err)
	_, err = w.s.Store.PutRecord(ctx, store.Record{Kind: "cast_handshake", UserID: w.a.ID, Data: map[string]any{"offer": "v=0"}}, time.Hour)
	must(t, err)
	base := "/cast/" + link.ID
	if r := w.want(200, w.call("GET", base, "", nil)); strings.Contains(string(r.raw), "{{") || !strings.Contains(r.h.Get("Content-Security-Policy"), "nonce-") {
		t.Fatal("page template not filled in")
	}
	w.want(403, w.call("POST", base+"/offer", "", map[string]any{"pin": "ZZZZ"}))
	o := w.want(200, w.call("POST", base+"/offer", "", map[string]any{"pin": "ab12"}))
	if o.str("offer") != "v=0" {
		t.Fatalf("%s", o.raw)
	}
	ans := map[string]any{"pin": "AB12", "handshake_id": o.str("handshake_id"), "answer": "v=0 answer"}
	w.want(200, w.call("POST", base+"/answer", "", ans))
	w.want(409, w.call("POST", base+"/answer", "", ans))
	h, err := w.s.Store.RecordByID(ctx, "cast_handshake", o.str("handshake_id"))
	if err != nil || h.Data["answer"] != "v=0 answer" {
		t.Fatal(h, err)
	}
	for i := 0; i < 12; i++ {
		w.call("POST", base+"/offer", "", map[string]any{"pin": "ZZZZ"})
	}
	w.want(429, w.call("POST", base+"/offer", "", map[string]any{"pin": "AB12"}))
}

func TestAdminSDK(t *testing.T) {
	w := newWorld(t)
	base := "/admin/v1/apps/" + w.app.ID + "/sdk/"
	for kind, body := range map[string]any{
		"achievements": map[string]any{"title": "First", "type": "COUNT", "target": 3},
		"leaderboards": map[string]any{},
		"products":     map[string]any{"name": "Sword", "type": "DURABLE"},
		"destinations": map[string]any{"display_name": "Arena"},
	} {
		w.want(401, w.call("PUT", base+kind+"/one", w.ta, body))
		w.want(200, w.call("PUT", base+kind+"/one", "admin-secret", body))
		if r := w.want(200, w.call("GET", base+kind, "admin-secret", nil)); len(r.j[kind].([]any)) != 1 {
			t.Fatalf("%s: %s", kind, r.raw)
		}
	}
	w.want(400, w.call("PUT", base+"achievements/two", "admin-secret", map[string]any{"type": "COUNT"}))
	g := w.want(201, w.call("POST", "/admin/v1/apps/"+w.app.ID+"/purchases", "admin-secret", map[string]any{"user_id": w.a.ID, "sku": "one"}))
	w.want(200, w.call("DELETE", "/admin/v1/purchases/"+g.str("id"), "admin-secret", nil))
	for kind := range map[string]bool{"achievements": true, "leaderboards": true, "products": true, "destinations": true} {
		w.want(200, w.call("DELETE", base+kind+"/one", "admin-secret", nil))
	}
}

func TestFallbackAndJanitor(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.want(404, w.call("GET", "/v3.1/1234567890/not_a_real_edge?secret=1", w.ta, nil))
	var n int
	must(t, w.s.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM unknown_graphql_operations WHERE operation_name='GET /{id}/not_a_real_edge' OR operation_name LIKE '%not_a_real_edge%'`).Scan(&n))
	if n != 1 {
		t.Fatal("unknown call recorded", n, "times")
	}
	if r := w.want(200, w.call("POST", "/vesta_get_user_info_with_ocid_based_auth", w.ta, nil)); r.j["is_registered"] != false {
		t.Fatalf("%s", r.raw)
	}
	w.want(501, w.call("POST", "/vesta_begin_register_with_fbid_based_auth", w.ta, nil))

	w.want(200, w.call("POST", "/xr_map_upload/m", w.ta, strings.NewReader("map"), "X-Entity-Length", "3", "Offset", "0"))
	_, err := w.s.Store.Pool.Exec(ctx, `UPDATE records SET expires_at=now()-interval '1 minute' WHERE kind='upload'`)
	must(t, err)
	w.s.clean(ctx)
	must(t, w.s.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM records WHERE kind='upload'`).Scan(&n))
	if n != 0 {
		t.Fatal("expired upload kept")
	}
	must(t, w.s.Store.Pool.QueryRow(ctx, `SELECT count(*) FROM records WHERE kind='blob_release'`).Scan(&n))
	if n != 1 {
		t.Fatal("file of the expired upload not queued for removal", n)
	}
}
