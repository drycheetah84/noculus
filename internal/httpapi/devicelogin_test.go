package httpapi

import (
	"bytes"
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quest-private/meta-backend/internal/pki"
)

func errCode(r reply) float64 {
	e, _ := r.j["error"].(map[string]any)
	c, _ := e["code"].(float64)
	return c
}

func TestDeviceCodeLogin(t *testing.T) {
	w := newWorld(t)
	dt, err := w.s.Auth.CreateDeviceSession(context.Background(), w.dev.ID, time.Hour)
	must(t, err)
	info := url.Values{"device_info": {`{"target_product":"quest","device_access_token":"` + dt + `","supports_uniform_identity":"true"}`}}
	start := w.call("POST", "/device/login", dt, info)
	code, secret := start.str("user_code"), start.str("device_code")
	if start.code != 200 || len(code) != 9 || secret == "" || start.str("verification_uri") != "https://api.example.test/device" {
		t.Fatalf("start: %d %s", start.code, start.raw)
	}
	poll := func(c string) reply {
		return w.call("POST", "/device/login_status", dt, url.Values{"device_code": {c}})
	}
	if r := poll(secret); r.code != 400 || errCode(r) != codeAuthPending {
		t.Fatalf("pending: %d %s", r.code, r.raw)
	}
	if r := poll(code); errCode(r) != codeExpired {
		t.Fatalf("the displayed code must not work for polling: %s", r.raw)
	}
	typed := strings.ToLower(strings.ReplaceAll(code, "-", " "))
	if r := w.call("POST", "/device", "", map[string]any{"user_code": typed, "action": "look"}); r.code != 200 || !strings.Contains(r.str("device"), "Quest 3") {
		t.Fatalf("look: %d %s", r.code, r.raw)
	}
	if r := w.call("POST", "/device", "", map[string]any{"user_code": code, "action": "approve", "login": "bobby", "password": "wrong"}); r.code == 200 {
		t.Fatal("wrong password approved a code")
	}
	if r := w.call("POST", "/device", "", map[string]any{"user_code": code, "action": "approve", "login": "bobby", "password": "correct horse battery"}); r.code != 200 {
		t.Fatalf("approve: %d %s", r.code, r.raw)
	}
	done := poll(secret)
	if done.code != 200 || done.str("frl_user_id") != w.b.OculusID {
		t.Fatalf("done: %d %s", done.code, done.raw)
	}
	p, err := w.s.Auth.Resolve(context.Background(), done.str("access_token"))
	must(t, err)
	if p.User == nil || p.User.ID != w.b.ID || p.DeviceID != w.dev.ID || p.Delegated() {
		t.Fatalf("principal: %+v", p)
	}
	if on, err := w.s.Store.UserOnDevice(context.Background(), w.dev.ID, w.b.ID); err != nil || !on {
		t.Fatal("user was not added to the headset")
	}
	if d, _ := w.s.Store.DeviceByID(context.Background(), w.dev.ID); d.UserID != w.a.ID {
		t.Fatal("a second account took the headset over")
	}
	if r := poll(secret); errCode(r) != codeExpired {
		t.Fatalf("code used twice: %s", r.raw)
	}

	// A new account made on the page.
	next := w.call("POST", "/device/login", "", url.Values{})
	reg := map[string]any{"user_code": next.str("user_code"), "action": "approve", "register": true, "email": "c@example.test", "username": "carol", "display_name": "Carol", "password": "correct horse battery"}
	if r := w.call("POST", "/device", "", reg); r.code != 200 {
		t.Fatalf("register: %d %s", r.code, r.raw)
	}
	if r := poll(next.str("device_code")); r.code != 200 {
		t.Fatalf("registered: %d %s", r.code, r.raw)
	}
	for i := 0; i < 12; i++ {
		r := w.call("POST", "/api/v1/auth/register", "", map[string]any{"email": fmt.Sprintf("n%d@example.test", i), "username": fmt.Sprintf("newbie%d", i), "password": "correct horse battery"})
		if want := map[bool]int{true: 201, false: 429}[i < 9]; r.code != want {
			t.Fatalf("account %d: %d %s", i, r.code, r.raw)
		}
	}
	w.s.Cfg.RegistrationOpen = false
	third := w.call("POST", "/device/login", "", url.Values{})
	reg["user_code"], reg["email"], reg["username"] = third.str("user_code"), "d@example.test", "david"
	if r := w.call("POST", "/device", "", reg); r.code != 403 {
		t.Fatalf("closed registration: %d %s", r.code, r.raw)
	}

	for i := 0; i < 12; i++ {
		w.call("POST", "/device", "", map[string]any{"user_code": "BBBB-BBBB", "action": "look"})
	}
	if r := w.call("POST", "/device", "", map[string]any{"user_code": third.str("user_code"), "action": "look"}); r.code != 429 {
		t.Fatalf("guessing codes is not limited: %d", r.code)
	}
	page := w.call("GET", "/device?user_code=%3Cscript%3E", "", nil)
	if page.code != 200 || bytes.Contains(page.raw, []byte("{{")) || !strings.Contains(page.h.Get("Content-Security-Policy"), "script-src 'nonce-") {
		t.Fatalf("page: %d", page.code)
	}
}

func TestVideoEvidence(t *testing.T) {
	w := newWorld(t)
	start := w.call("POST", "/video_upload_start", "", url.Values{"access_token": {w.ta}, "file_name": {"a.mp4"}, "file_size": {"10"}, "mime_type": {"video/mp4"}, "chunk_size": {"2000000"}})
	id := start.str("upload_session_id")
	if start.code != 200 || id == "" || start.j["chunk_size"] != float64(2000000) {
		t.Fatalf("start: %d %s", start.code, start.raw)
	}
	send := func(token, offset, data string) reply {
		b, typ := multi(t, "access_token", "", token, "upload_session_id", "", id, "start_offset", "", offset, "chunk", "x.bin", data)
		return w.call("POST", "/video_upload_transfer", "", b, "Content-Type", typ)
	}
	submit := func(token string) reply {
		return w.call("POST", "/video_upload_submit", "", url.Values{"access_token": {token}, "upload_session_id": {id}, "target_object_id": {"55"}, "video_type": {"ABUSE_REPORT_VIDEO"}})
	}
	if r := send(w.tb, "0", "xxxxx"); r.code != 404 {
		t.Fatalf("foreign session: %d", r.code)
	}
	if r := send(w.ta, "0", "01234"); r.code != 200 {
		t.Fatalf("chunk: %d %s", r.code, r.raw)
	}
	if r := submit(w.ta); r.code != 400 {
		t.Fatalf("incomplete upload accepted: %d", r.code)
	}
	if r := send(w.ta, "5", "567890"); r.code != 400 {
		t.Fatalf("chunk past the end accepted: %d", r.code)
	}
	if r := send(w.ta, "5", "56789"); r.code != 200 {
		t.Fatalf("chunk 2: %d %s", r.code, r.raw)
	}
	r := submit(w.ta)
	if r.code != 200 || r.str("job_id") == "" {
		t.Fatalf("submit: %d %s", r.code, r.raw)
	}
	v, err := w.s.Store.RecordByID(context.Background(), "report_video", r.str("job_id"))
	must(t, err)
	f, n, err := w.s.Blob.Open(asStringAny(v.Data["path"]))
	must(t, err)
	defer f.Close()
	if b, _ := io.ReadAll(f); n != 10 || string(b) != "0123456789" || v.Subject != "55" {
		t.Fatalf("stored %q for %q", b, v.Subject)
	}
	b, typ := multi(t, "asset_type", "", "in_app_feedback_screenshot", "file", "x.png", "png")
	if r := w.call("POST", "/upload_image", w.ta, b, "Content-Type", typ); r.code != 200 || r.str("id") == "" {
		t.Fatalf("image: %d %s", r.code, r.raw)
	}
	if r := w.call("GET", "/ping?access_token="+w.ta, "", nil); r.code != 200 {
		t.Fatalf("ping: %d", r.code)
	}
	if r := w.call("GET", "/ping?access_token=OC%7C1645408385501963%7C", "", nil); r.code != 200 {
		t.Fatalf("ping of a headset without a session: %d", r.code)
	}
	if r := w.call("GET", "/ping?access_token=bad", "", nil); r.code != 401 {
		t.Fatalf("ping with a bad token: %d", r.code)
	}
}

// A signed-out headset scans the code of a signed-in phone. The phone's user
// must type the number that the headset shows before the headset gets a token.
func TestHeadsetScansPhoneCode(t *testing.T) {
	w := newWorld(t)
	dt, err := w.s.Auth.CreateDeviceSession(context.Background(), w.dev.ID, time.Hour)
	must(t, err)
	const (
		detailDoc = "24641819458831105"
		acceptDoc = "25811896535163700"
		verifyDoc = "26015258061408237"
	)
	start := func() (string, map[string]any) {
		r := w.call("POST", "/api/v1/me/headset-codes", w.tb, map[string]any{})
		if r.code/100 != 2 || r.str("code") == "" || r.str("frl_account_id") != w.b.OculusID {
			t.Fatalf("code: %d %s", r.code, r.raw)
		}
		return r.str("code"), map[string]any{"frl_account_id": w.b.OculusID, "code": r.str("code")}
	}
	gql := func(token, doc, field string, in map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"input": in})
		r := w.call("POST", "/graphql", token, url.Values{"doc_id": {doc}, "variables": {string(b)}})
		d, _ := r.j["data"].(map[string]any)
		o, _ := d[field].(map[string]any)
		if o == nil {
			t.Fatalf("%s: %d %s", field, r.code, r.raw)
		}
		return o
	}
	detail := func(in map[string]any) map[string]any {
		return gql(dt, detailDoc, "oculus_device_fetch_login_nonce_detail", in)
	}
	accept := func(in map[string]any) map[string]any {
		return gql(dt, acceptDoc, "hw_device_accept_login_nonce", in)
	}
	verify := func(token string, in map[string]any) map[string]any {
		return gql(token, verifyDoc, "hw_device_verify_login_nonce", in)
	}

	code, in := start()
	if d := detail(in); d["status"] != "CREATED" {
		t.Fatalf("detail: %v", d)
	}
	if v := verify(dt, in); v["token"] != nil {
		t.Fatal("token before the headset claimed the code")
	}
	a := accept(in)
	confirm, _ := a["code"].(string)
	if a["nonce_status"] != "ACCEPTED" || len(confirm) != 6 {
		t.Fatalf("accept: %v", a)
	}
	if again := accept(in); again["nonce_status"] == "ACCEPTED" {
		t.Fatal("two headsets claimed one code")
	}
	if v := verify(dt, in); v["token"] != nil {
		t.Fatal("token before the phone confirmed")
	}
	if r := w.call("POST", "/api/v1/me/headset-codes/"+code, w.ta, map[string]any{"confirmation_code": confirm}); r.code == 200 {
		t.Fatal("another user confirmed the code")
	}
	if r := w.call("POST", "/api/v1/me/headset-codes/"+code, w.tb, map[string]any{"confirmation_code": confirm}); r.code != 200 {
		t.Fatalf("confirm: %d %s", r.code, r.raw)
	}
	if d := detail(in); d["status"] != "ACCEPTED" {
		t.Fatalf("detail: %v", d)
	}
	if v := verify("", in); v["token"] != nil {
		t.Fatal("a different client got the token")
	}
	tok, _ := verify(dt, in)["token"].(string)
	p, err := w.s.Auth.Resolve(context.Background(), tok)
	must(t, err)
	if p.User == nil || p.User.ID != w.b.ID || p.DeviceID != w.dev.ID {
		t.Fatalf("principal: %+v", p)
	}
	if v := verify(dt, in); v["token"] != nil {
		t.Fatal("code used twice")
	}

	// A wrong number ends the attempt.
	code, in = start()
	accept(in)
	if r := w.call("POST", "/api/v1/me/headset-codes/"+code, w.tb, map[string]any{"confirmation_code": "x"}); r.code == 200 {
		t.Fatal("wrong number accepted")
	}
	if v := verify(dt, in); v["token"] != nil {
		t.Fatal("token after a wrong number")
	}
}

// The phone app hands these sessions to a headset over Bluetooth.
func TestHeadsetTokens(t *testing.T) {
	w := newWorld(t)
	if r := w.call("POST", "/api/v1/me/headset-tokens", "", map[string]any{}); r.code != 401 {
		t.Fatalf("anonymous: %d", r.code)
	}
	r := w.call("POST", "/api/v1/me/headset-tokens", w.ta, map[string]any{})
	meta, horizon := r.str("meta_access_token"), r.str("horizon_access_token")
	if r.code != 201 || r.str("user_id") != w.a.OculusID || meta == "" || horizon == "" || meta == horizon || meta == w.ta {
		t.Fatalf("tokens: %d %s", r.code, r.raw)
	}
	for _, tok := range []string{meta, horizon} {
		p, err := w.s.Auth.Resolve(context.Background(), tok)
		must(t, err)
		if p.User == nil || p.User.ID != w.a.ID || p.DeviceID != "" {
			t.Fatalf("principal: %+v", p)
		}
	}
	// Signing the phone out leaves the headset signed in.
	w.call("POST", "/api/v1/auth/logout", w.ta, map[string]any{})
	if r := w.call("GET", "/api/v1/me", meta, nil); r.code != 200 {
		t.Fatalf("headset session after the phone signed out: %d", r.code)
	}
	// A token held by a headset can't make more tokens.
	dt, err := w.s.Auth.CreateDeviceSession(context.Background(), w.dev.ID, time.Hour)
	must(t, err)
	if r := w.call("POST", "/api/v1/me/headset-tokens", dt, map[string]any{}); r.code/100 == 2 {
		t.Fatal("a device session got user tokens")
	}
}

func TestProvisioningAndHeadsetLogin(t *testing.T) {
	w := newWorld(t)
	authority, err := pki.LoadOrCreate(t.TempDir())
	must(t, err)
	w.s.PKI = authority
	w.s.Cfg.DeviceSessionTTL = time.Hour
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	must(t, err)
	pub := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	sign := func(text string) []byte {
		sum := sha256.Sum256([]byte(text))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		must(t, err)
		return sig
	}
	unsigned := func(claims map[string]any) string {
		b, _ := json.Marshal(claims)
		return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + base64.RawURLEncoding.EncodeToString(b) + "."
	}
	claimsOf := func(jwt string) map[string]any {
		t.Helper()
		d, err := pki.DecodeJWT(jwt)
		must(t, err)
		return d.Claims
	}
	register := func(token, serial string) reply {
		t.Helper()
		r := w.call("POST", "/remote_provisioning_registration_request", "", map[string]any{
			"registration_challenge_request_pkg": unsigned(map[string]any{"serial": serial, "product": "eureka", "registration_nonce": "n"}),
		})
		challenge, _ := claimsOf(r.str("registration_challenge_pkg"))["registration_challenge"].(string)
		return w.call("POST", "/remote_provisioning_register", "", map[string]any{
			"access_token": token,
			"registration_pkg": unsigned(map[string]any{
				"serial": serial, "product": "eureka", "challenge": challenge, "challenge_sig": base64.RawURLEncoding.EncodeToString(sign(challenge)),
				"device_identity_pubkey": pub, "pairing_identity_pubkey": pub, // no DRK or DI3 evidence, like an unlocked headset
			}),
		})
	}
	ctx := context.Background()
	appToken, err := w.s.Auth.IssueAppToken(ctx, w.a.ID, "", "app", w.app.ID, time.Hour)
	must(t, err)
	for _, tok := range []string{"", "made up", appToken} {
		if r := register(tok, "S1"); r.code != 401 {
			t.Fatalf("register with token %q: %d %s", tok, r.code, r.raw)
		}
	}
	r := register(w.ta, "S1")
	c := claimsOf(r.str("device_identity_cert_pkg"))
	certPEM, _ := c["device_identity_cert"].(string)
	if _, pairing := c["pairing_identity_cert"]; certPEM == "" || pairing {
		t.Fatalf("register: %d %v", r.code, c)
	}
	if r := register(w.tb, "S1"); r.code != 403 {
		t.Fatalf("another user registered the headset: %d", r.code)
	}
	if r := register(w.ta, "S1"); r.code != 200 {
		t.Fatalf("the owner registers again: %d %s", r.code, r.raw)
	}

	login := func(certPEM, token, entID string) reply {
		t.Helper()
		// The headset sends base64 in lines of 76, without BEGIN and END.
		blk, _ := pem.Decode([]byte(certPEM))
		text := base64.StdEncoding.EncodeToString(blk.Bytes)
		certPEM = ""
		for ; len(text) > 76; text = text[76:] {
			certPEM += text[:76] + "\n"
		}
		certPEM += text + "\n"
		ch := w.call("POST", "/login_request", "", map[string]any{"device_certificate": certPEM}).str("challenge")
		mac := hmac.New(sha256.New, []byte("DEVICE_AUTH")) // as the headset signs it
		mac.Write([]byte(ch))
		return w.call("POST", "/login", "", map[string]any{
			"access_token": token, "device_certificate": certPEM, "challenge": ch, "existing_device_ent_id": entID,
			"signed_challenge": base64.StdEncoding.EncodeToString(sign(string(mac.Sum(nil)))),
		})
	}
	// Signed in with B's session and the id of A's other headset, it stays A's S1.
	r = login(certPEM, w.tb, w.dev.DeviceEntID)
	if r.code != 200 {
		t.Fatalf("headset sign-in: %d %s", r.code, r.raw)
	}
	p, err := w.s.Auth.Resolve(ctx, r.str("access_token"))
	must(t, err)
	d, err := w.s.Store.DeviceByID(ctx, p.DeviceID)
	must(t, err)
	if d.Serial != "S1" || d.UserID != w.a.ID {
		t.Fatalf("signed in as %+v", d)
	}
	// The headset can renew its own certificate but not another one's.
	if r := register(r.str("access_token"), "S1"); r.code != 200 {
		t.Fatalf("renewal: %d %s", r.code, r.raw)
	}
	if r := register(r.str("access_token"), "SERIAL1"); r.code != 401 {
		t.Fatalf("certificate for another headset: %d", r.code)
	}

	// A certificate that somebody made for a known serial number.
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "S1"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	forged, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	must(t, err)
	if r := login(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: forged})), "", ""); r.code != 401 {
		t.Fatalf("forged certificate: %d %s", r.code, r.raw)
	}
}

func TestClientAddressBehindProxy(t *testing.T) {
	s := newWorld(t).s
	s.Cfg.ClientIPHeader = "CF-Connecting-IP"
	for _, c := range [][3]string{
		{"127.0.0.1:5", "203.0.113.7", "203.0.113.7"},
		{"127.0.0.1:5", "nonsense", "127.0.0.1"},
		{"198.51.100.1:5", "203.0.113.7", "198.51.100.1"},
	} {
		var got string
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c[0]
		r.Header.Set("CF-Connecting-IP", c[1])
		s.middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = clientIP(r) })).ServeHTTP(httptest.NewRecorder(), r)
		if got != c[2] {
			t.Errorf("%v: %s", c, got)
		}
	}
}
