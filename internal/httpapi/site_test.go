package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/quest-private/meta-backend/internal/store"
)

// testAPK is a zip with the smallest manifest that Android's tools could make.
func testAPK(t *testing.T, pkg, version string, code uint32, wide bool) []byte {
	le := binary.LittleEndian
	texts := []string{"versionCode", "versionName", "label", "package", "manifest", "application", pkg, version, "Test Game"}
	var data, offs []byte
	for _, s := range texts {
		offs = le.AppendUint32(offs, uint32(len(data)))
		if wide {
			u := utf16.Encode([]rune(s))
			data = le.AppendUint16(data, uint16(len(u)))
			for _, c := range append(u, 0) {
				data = le.AppendUint16(data, c)
			}
		} else {
			data = append(append(data, byte(len(s)), byte(len(s))), s+"\x00"...)
		}
	}
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	chunk := func(kind, head int, b []byte) []byte {
		out := le.AppendUint16(nil, uint16(kind))
		out = le.AppendUint16(out, uint16(head))
		return append(le.AppendUint32(out, uint32(len(b)+8)), b...)
	}
	u32s := func(v ...uint32) (b []byte) {
		for _, n := range v {
			b = le.AppendUint32(b, n)
		}
		return b
	}
	flags := uint32(1 << 8)
	if wide {
		flags = 0
	}
	const none = 0xffffffff
	start := func(tag uint32, attrs ...[3]uint32) []byte { // name, type, value
		b := u32s(1, none, none, tag)
		for _, n := range []int{20, 20, len(attrs), 0, 0, 0} {
			b = le.AppendUint16(b, uint16(n))
		}
		for _, a := range attrs {
			b = append(b, u32s(none, a[0], none, a[1]<<24|8, a[2])...)
		}
		return chunk(axStart, 16, b)
	}
	body := chunk(axStrings, 28, append(append(u32s(uint32(len(texts)), 0, flags, uint32(28+len(offs)), 0), offs...), data...))
	body = append(body, chunk(axResources, 8, u32s(attrVersionCode, attrVersionName, attrLabel))...)
	body = append(body, start(4, [3]uint32{0, typeInt, code}, [3]uint32{1, typeString, 7}, [3]uint32{3, typeString, 6})...)
	body = append(body, start(5, [3]uint32{2, typeString, 8})...)
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	f, err := z.Create("AndroidManifest.xml")
	must(t, err)
	_, err = f.Write(chunk(3, 8, body))
	must(t, err)
	must(t, z.Close())
	return out.Bytes()
}

func TestReadAPK(t *testing.T) {
	for _, wide := range []bool{false, true} {
		b := testAPK(t, "com.example.new", "1.2", 7, wide)
		got, err := readAPK(bytes.NewReader(b), int64(len(b)))
		if err != nil || got != (apkInfo{"com.example.new", "1.2", 7, "Test Game"}) {
			t.Fatalf("wide=%v: %+v %v", wide, got, err)
		}
	}
	// Broken manifests are refused and never crash the server.
	b := testAPK(t, "com.example.new", "1.2", 7, false)
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	must(t, err)
	f, err := z.Open("AndroidManifest.xml")
	must(t, err)
	var m bytes.Buffer
	_, err = m.ReadFrom(f)
	must(t, err)
	for i := range m.Bytes() {
		for _, v := range []byte{0, 1, 0x7f, 0xff} {
			c := bytes.Clone(m.Bytes())
			c[i] = v
			_, _ = readManifest(c)
			_, _ = readManifest(c[:i])
		}
	}
	// Optional: a folder of real APKs.
	files, _ := filepath.Glob(filepath.Join(os.Getenv("META_TEST_APKS"), "*", "*.apk"))
	for _, p := range files {
		f, err := os.Open(p)
		must(t, err)
		st, err := f.Stat()
		must(t, err)
		info, err := readAPK(f, st.Size())
		f.Close()
		t.Logf("%s: %+v %v", filepath.Base(p), info, err)
		if err != nil {
			t.Error(p, err)
		}
	}
}

type browser struct {
	w      *world
	cookie *http.Cookie
}

func (b *browser) do(method, path string, body any, set ...string) (int, map[string]any) {
	b.w.t.Helper()
	var raw []byte
	switch v := body.(type) {
	case nil:
	case []byte:
		raw = v
	default:
		raw, _ = json.Marshal(v)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	r.Header.Set(webHeader, "1")
	if b.cookie != nil {
		r.AddCookie(b.cookie)
	}
	for i := 0; i+1 < len(set); i += 2 {
		if set[i+1] == "" {
			r.Header.Del(set[i])
		} else {
			r.Header.Set(set[i], set[i+1])
		}
	}
	rec := httptest.NewRecorder()
	b.w.h.ServeHTTP(rec, r)
	for _, c := range rec.Result().Cookies() {
		if c.Name == webCookie {
			b.cookie = c
		}
	}
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (b *browser) want(code int, method, path string, body any, set ...string) map[string]any {
	b.w.t.Helper()
	got, out := b.do(method, path, body, set...)
	if got != code {
		b.w.t.Fatalf("%s %s: %d instead of %d: %v", method, path, got, code, out)
	}
	return out
}

func (w *world) signedIn(name string) *browser {
	b := &browser{w: w}
	b.want(200, "POST", "/web/session", map[string]any{"login": name, "password": "correct horse battery"})
	return b
}

func TestSiteSession(t *testing.T) {
	w := newWorld(t)
	b := &browser{w: w}
	b.want(401, "GET", "/web/library", nil)
	b.want(401, "POST", "/web/session", map[string]any{"login": "alice", "password": "wrong password"})
	b.want(403, "POST", "/web/session", map[string]any{"login": "alice", "password": "correct horse battery"}, webHeader, "")
	b = w.signedIn("alice")
	if c := b.cookie; !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie: %+v", c)
	}
	if u := b.want(200, "GET", "/web/me", nil)["user"].(map[string]any); u["username"] != "alice" {
		t.Fatal(u)
	}
	// A request that another website causes carries the cookie, not the header.
	b.want(401, "GET", "/web/library", nil, webHeader, "")
	b.want(401, "POST", "/api/v1/me/remote-installs", map[string]any{}, webHeader, "")
	b.want(201, "POST", "/api/v1/me/remote-installs", map[string]any{"device_id": w.dev.ID, "app_id": w.app.ID})
	h := b.want(200, "GET", "/web/headsets", nil)["headsets"].([]any)[0].(map[string]any)
	if op := h["operations"].([]any)[0].(map[string]any); op["app"] != "Example Game" || h["serial_end"] != "IAL1" {
		t.Fatal(h)
	}
	old := *b.cookie
	b.want(200, "DELETE", "/web/session", nil)
	b.cookie = &old
	b.want(401, "GET", "/web/library", nil)
	n := &browser{w: w}
	n.want(200, "POST", "/web/account", map[string]any{"email": "c@example.test", "username": "carol", "display_name": "Carol", "password": "correct horse battery"})
	n.want(200, "GET", "/web/library", nil)
}

func TestSiteStoreAndAdmin(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	bob := w.signedIn("bobby")
	if a := bob.want(200, "GET", "/web/apps/"+w.app.ID, nil); a["state"] != "ask" || a["download"] != nil {
		t.Fatal(a)
	}
	bob.want(403, "POST", "/web/apps/"+w.app.ID+"/claim", nil)

	// Administration needs an administrator signed in to the website.
	bob.want(403, "GET", "/web/admin/apps", nil)
	bob.want(403, "POST", "/web/admin", map[string]any{"token": "guess"})
	bob.want(403, "GET", "/web/admin/apps", nil)
	al := w.signedIn("alice")
	al.want(200, "POST", "/web/admin", map[string]any{"token": "admin-secret"})
	al.want(200, "GET", "/web/admin/apps", nil)
	(&browser{w: w}).want(401, "GET", "/web/admin/apps", nil, "Authorization", "Bearer "+w.ta) // her API token
	(&browser{w: w, cookie: &http.Cookie{Name: webCookie, Value: w.ta}}).want(401, "GET", "/web/admin/apps", nil)
	al.want(401, "GET", "/web/admin/apps", nil, webHeader, "")

	// A new app starts hidden.
	al.want(400, "POST", "/web/dev/apk", []byte("not an apk"))
	id, _ := al.want(200, "POST", "/web/dev/apk", testAPK(t, "com.example.new", "1.0", 5, false))["id"].(string)
	bob.want(404, "GET", "/web/apps/"+id, nil)
	bob.want(404, "POST", "/web/apps/"+id+"/claim", nil)
	bob.want(409, "POST", "/web/dev/apk", testAPK(t, "com.example.new", "9.0", 9, false)) // it's hers
	al.want(200, "PATCH", "/web/dev/apps/"+id, map[string]any{"free": true})
	al.want(200, "POST", "/web/admin/review/"+id, map[string]any{"approve": true})
	bob.want(200, "POST", "/web/apps/"+id+"/claim", nil)
	if a := bob.want(200, "GET", "/web/apps/"+id, nil); a["state"] != "owned" || a["name"] != "Test Game" || a["download"] == nil {
		t.Fatal(a)
	}
	if l := bob.want(200, "GET", "/web/library", nil)["apps"].([]any); len(l) != 1 {
		t.Fatal(l)
	}
	// Ratings show on cards and app pages alike.
	for i, score := range []any{5, "2"} {
		data, _ := json.Marshal(map[string]any{"score": score, "title": "Fun"})
		if _, err := w.s.Store.Pool.Exec(ctx, `INSERT INTO records(id,kind,user_id,subject,status,data) SELECT 'review:test:'||?1,'app_review',id,?2,'',?3 FROM users ORDER BY id LIMIT 1 OFFSET ?4`, strconv.Itoa(i), id, string(data), i); err != nil {
			t.Fatal(err)
		}
	}
	if c := bob.want(200, "GET", "/web/library", nil)["apps"].([]any)[0].(map[string]any); c["ratings"] != 2.0 || c["rating"] != 3.5 {
		t.Fatal(c)
	}
	if a := bob.want(200, "GET", "/web/apps/"+id, nil); a["rating"] != 3.5 || fmt.Sprint(a["scores"]) != "[0 1 0 0 1]" {
		t.Fatal(a["rating"], a["scores"])
	}
	// Versions only go up, and an APK can't replace another app.
	al.want(409, "POST", "/web/dev/apk", testAPK(t, "com.example.new", "1.0", 5, false))
	al.want(409, "POST", "/web/dev/apps/"+w.app.ID+"/builds", testAPK(t, "com.example.new", "1.1", 6, false))
	al.want(200, "POST", "/web/dev/apps/"+id+"/builds?channel=LIVE", testAPK(t, "com.example.new", "1.1", 6, false))
	if a, err := w.s.Store.AppByID(ctx, id); err != nil || a.VersionCode != 6 || a.Version != "1.1" {
		t.Fatal(a, err)
	}

	// Handing out and taking back.
	bob.want(200, "POST", "/web/apps/"+w.app.ID+"/ask", nil)
	if l := al.want(200, "GET", "/web/dev/apps/"+w.app.ID+"/people", nil)["requests"]; names(l, "username") != "bobby" {
		t.Fatal(l)
	}
	p := "/web/dev/apps/" + w.app.ID + "/people/bobby"
	bob.want(404, "PUT", p, nil)
	al.want(200, "PUT", p, nil)
	if a := bob.want(200, "GET", "/web/apps/"+w.app.ID, nil); a["state"] != "owned" {
		t.Fatal(a)
	}
	al.want(200, "DELETE", p, nil)
	if a := bob.want(200, "GET", "/web/apps/"+w.app.ID, nil); a["state"] != "ask" {
		t.Fatal(a)
	}

	// Parts of the system aren't in the store.
	_, err := w.s.Store.CreateApp(ctx, store.App{PackageName: "com.example.system", DisplayName: "System", Published: true, Metadata: []byte(`{"system_update":true}`)})
	must(t, err)
	if l := bob.want(200, "GET", "/web/apps", nil)["apps"].([]any); len(l) != 2 {
		t.Fatal(l)
	}

	// Pictures
	var b bytes.Buffer
	must(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4))))
	al.want(400, "POST", "/web/dev/images", []byte("<svg onload=alert(1)>"))
	bob.want(403, "POST", "/web/dev/images", b.Bytes())
	u, _ := al.want(201, "POST", "/web/dev/images", b.Bytes())["url"].(string)
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, httptest.NewRequest("GET", strings.TrimPrefix(u, "https://api.example.test"), nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), b.Bytes()) {
		t.Fatal(rec.Code, rec.Header())
	}
}

func TestSitePages(t *testing.T) {
	w := newWorld(t)
	for _, page := range []string{"/images", "/device"} {
		body := string(w.call("GET", page, "", nil).raw)
		at := strings.Index(body, "/site/"+siteVersion()+"/style.css")
		if at < 0 || strings.Contains(body, `"/site/style.css`) {
			t.Errorf("%s has files without a version", page)
		}
	}
	if r := w.call("GET", "/site/"+siteVersion()+"/app.js", "", nil); r.code != 200 || !strings.Contains(r.h.Get("Cache-Control"), "immutable") {
		t.Error("versioned file", r.code, r.h)
	}
	if r := w.call("GET", "/site/000000000000/app.js", "", nil); r.code != 404 {
		t.Error("another version", r.code)
	}
	if r := w.call("GET", "/images.", "", nil, "Accept", "text/html"); r.code != 302 || r.h.Get("Location") != "/images" {
		t.Error("link with a full stop", r.code, r.h)
	}
	for path, want := range map[string]string{"/": "text/html", "/store/1": "text/html", "/library": "text/html", "/manage/review": "text/html", "/developer/1/builds": "text/html", "/people/alice": "text/html", "/site/core.js": "text/javascript", "/site/app.js": "text/javascript", "/site/style.css": "text/css", "/site/figtree.woff2": "font/woff2", "/site/eye.svg": "image/svg+xml"} {
		rec := httptest.NewRecorder()
		w.h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), want) || rec.Body.Len() == 0 {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Header().Get("Content-Type"))
		}
		if want == "text/html" && !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self';") {
			t.Errorf("%s has no content security policy", path)
		}
	}
	for _, path := range []string{"/site/index.html", "/site/..%2fsite.go", "/images/" + strings.Repeat("0", 64)} {
		rec := httptest.NewRecorder()
		w.h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 404 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

func TestLinkPreview(t *testing.T) {
	w := newWorld(t)
	page := func(path string) string {
		r := httptest.NewRecorder()
		w.h.ServeHTTP(r, httptest.NewRequest("GET", path, nil))
		return r.Body.String()
	}
	a, err := w.s.Store.CreateApp(t.Context(), store.App{PackageName: "com.example.quote", DisplayName: `Apes "&" <script>`, Description: "Run and climb.\nMore.", HeroURL: "https://api.example.test/images/a.png", IconURL: "https://api.example.test/images/b.png", Published: true})
	must(t, err)
	p := page("/store/" + a.ID)
	for _, want := range []string{`<meta property="og:title" content="Apes &#34;&amp;&#34; &lt;script&gt; on Noculus">`, `og:description" content="Run and climb."`, `og:image" content="https://api.example.test/images/a.png"`, "summary_large_image", `og:url" content="https://api.example.test/store/` + a.ID} {
		if !strings.Contains(p, want) {
			t.Errorf("%s is missing in %s", want, p)
		}
	}
	hidden, err := w.s.Store.CreateApp(t.Context(), store.App{PackageName: "com.example.hidden", DisplayName: "Secret project"})
	must(t, err)
	for _, path := range []string{"/store/" + hidden.ID, "/store/1", "/", "/people/alice"} {
		if p := page(path); strings.Contains(p, "Secret") || !strings.Contains(p, `og:title" content="Noculus"`) || strings.Contains(p, "og:title\" content=\"alice") {
			t.Error(path, p)
		}
	}
}
