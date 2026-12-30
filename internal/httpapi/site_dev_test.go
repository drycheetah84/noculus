package httpapi

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/quest-private/meta-backend/internal/store"
)

func names(l any, key string) string {
	out := []string{}
	for _, x := range l.([]any) {
		out = append(out, fmt.Sprint(x.(map[string]any)[key]))
	}
	return strings.Join(out, ",")
}

func TestDeveloperPortal(t *testing.T) {
	w := newWorld(t)
	al, bob := w.signedIn("alice"), w.signedIn("bobby")
	(&browser{w: w}).want(401, "GET", "/web/dev/apps", nil)
	for _, pkg := range []string{"game", "com.oculus.game", "com.oculus.vrshell", "android.x", "com.a b"} {
		bob.want(400, "POST", "/web/dev/apps", map[string]any{"name": "Game", "package": pkg})
	}
	id := bob.want(200, "POST", "/web/dev/apps", map[string]any{"name": "Game", "package": "com.bob.game"})["id"].(string)
	al.want(400, "POST", "/web/dev/apps", map[string]any{"name": "Mine", "package": "com.bob.game"})
	p := "/web/dev/apps/" + id
	al.want(404, "GET", p, nil) // not her app
	al.want(404, "POST", p+"/builds", testAPK(t, "com.bob.game", "1.0", 1, false))
	al.want(404, "GET", "/web/apps/"+id, nil)

	// Builds go to a channel, whose version only goes up.
	bob.want(409, "POST", p+"/builds?channel=ALPHA", testAPK(t, "com.other", "1.0", 1, false))
	b1 := bob.want(200, "POST", p+"/builds?channel=LIVE&notes=First", testAPK(t, "com.bob.game", "1.0", 1, false))["build"].(string)
	b2 := bob.want(200, "POST", p+"/builds?channel=ALPHA", testAPK(t, "com.bob.game", "2.0", 2, false))["build"].(string)
	bob.want(409, "POST", p+"/builds", testAPK(t, "com.bob.game", "2.1", 2, false))
	bob.want(409, "PATCH", p+"/channels/ALPHA", map[string]any{"build": b1})
	bob.want(404, "PATCH", p+"/channels/NOPE", map[string]any{"build": b1})
	bob.want(409, "DELETE", p+"/builds/"+b1, nil)
	bob.want(200, "POST", p+"/builds/"+b2+"/files?name=main.2.com.bob.game.obb", []byte("data"))
	bob.want(409, "POST", p+"/builds/"+b2+"/files?name=main.2.com.bob.game.obb", []byte("data"))
	bob.want(400, "POST", p+"/builds/"+b2+"/files?name=..%2Fx", []byte("data"))
	a := bob.want(200, "GET", p, nil)
	if names(a["channels"], "name") != "LIVE,RC,BETA,ALPHA" || names(a["builds"], "version") != "2.0,1.0" || a["role"] != "owner" {
		t.Fatal(a)
	}

	// The page: only known fields, and pictures of this server.
	bob.want(400, "PATCH", p, map[string]any{"system_update": true})
	bob.want(400, "PATCH", p, map[string]any{"published": true})
	bob.want(400, "PATCH", p, map[string]any{"icon": "https://elsewhere.test/a.png"})
	bob.want(400, "PATCH", p, map[string]any{"website_url": "javascript:alert(1)"})
	bob.want(400, "POST", p+"/submit", nil)
	var pic bytes.Buffer
	must(t, png.Encode(&pic, image.NewGray(image.Rect(0, 0, 4, 4))))
	al.want(403, "POST", "/web/dev/images", pic.Bytes())
	u := bob.want(201, "POST", "/web/dev/images", pic.Bytes())["url"]
	bob.want(200, "PATCH", p, map[string]any{"description": "A game", "short_description": "Game", "icon": u, "hero": u, "screenshots": []any{u}, "free": true})
	bob.want(200, "POST", p+"/submit", nil)

	// Only an administrator lets it into the Store.
	bob.want(403, "GET", "/web/admin/review", nil)
	bob.want(403, "POST", "/web/admin/review/"+id, map[string]any{"approve": true})
	al.want(200, "POST", "/web/admin", map[string]any{"token": "admin-secret"})
	if l := al.want(200, "GET", "/web/admin/review", nil)["apps"]; names(l, "name") != "Game" {
		t.Fatal(l)
	}
	al.want(400, "POST", "/web/admin/review/"+id, map[string]any{"approve": false})
	al.want(200, "POST", "/web/admin/review/"+id, map[string]any{"approve": false, "note": "Icon is gray"})
	if a := bob.want(200, "GET", p, nil); a["review"] != "rejected" || a["review_note"] != "Icon is gray" {
		t.Fatal(a)
	}
	if n := bob.want(200, "GET", "/web/notifications", nil); n["new"] != 1.0 {
		t.Fatal(n)
	}
	bob.want(200, "POST", p+"/submit", nil)
	al.want(200, "POST", "/web/admin/review/"+id, map[string]any{"approve": true})
	if a := al.want(200, "GET", "/web/apps/"+id, nil); a["state"] != "get" || a["version"] != "1.0" {
		t.Fatal(a)
	}
	bob.want(400, "DELETE", p, nil)

	// Definitions of the Platform SDK
	bob.want(200, "PUT", p+"/sdk/achievements/WIN", map[string]any{"title": "Win"})
	if l := bob.want(200, "GET", p+"/sdk/achievements", nil)["achievements"]; names(l, "api_name") != "WIN" {
		t.Fatal(l)
	}

	// Replies to reviews
	al.want(403, "PUT", "/web/apps/"+id+"/review", map[string]any{"stars": 4})
	al.want(200, "POST", "/web/apps/"+id+"/claim", nil)
	al.want(400, "PUT", "/web/apps/"+id+"/review", map[string]any{"stars": 6})
	al.want(200, "PUT", "/web/apps/"+id+"/review", map[string]any{"stars": 4, "title": "Good", "text": "Fun"})
	r := bob.want(200, "GET", p+"/reviews", nil)["reviews"].([]any)[0].(map[string]any)
	bob.want(200, "PUT", p+"/reviews/"+r["id"].(string)+"/reply", map[string]any{"text": "Thanks"})
	if a := al.want(200, "GET", "/web/apps/"+id, nil); names(a["reviews"], "reply") != "Thanks" || a["my_review"].(map[string]any)["score"] != 4.0 {
		t.Fatal(a)
	}
	al.want(200, "DELETE", "/web/apps/"+id+"/review", nil)
	if s := bob.want(200, "GET", p+"/stats", nil)["stats"].(map[string]any); s["owners"] != 2.0 || len(s["daily_players"].([]any)) != 30 {
		t.Fatal(s)
	}
}

// Test channels decide which build somebody gets, on the website and in the
// headset alike.
func TestTestChannels(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	bob, al := w.signedIn("bobby"), w.signedIn("alice")
	id := bob.want(200, "POST", "/web/dev/apps", map[string]any{"name": "Game", "package": "com.bob.game"})["id"].(string)
	p := "/web/dev/apps/" + id
	bob.want(200, "POST", p+"/builds?channel=LIVE", testAPK(t, "com.bob.game", "1.0", 1, false))
	b2 := bob.want(200, "POST", p+"/builds?channel=BETA", testAPK(t, "com.bob.game", "2.0", 2, false))["build"].(string)
	version := func(b *browser) any {
		t.Helper()
		return b.want(200, "GET", "/web/apps/"+id, nil)["version"]
	}
	live := func(user string) string {
		t.Helper()
		es, err := w.s.Store.ListEntitlements(ctx, user)
		must(t, err)
		for _, e := range es {
			if e.AppID == id {
				return e.App.Version
			}
		}
		return ""
	}
	bob.want(400, "PUT", p+"/channels/BETA/testers/nobody", nil)
	al.want(404, "PUT", "/web/apps/"+id+"/channel", map[string]any{"channel": "BETA"}) // not invited
	bob.want(200, "PUT", p+"/channels/BETA/testers/alice", nil)
	if l := al.want(200, "GET", "/web/notifications", nil)["tests"]; names(l, "channel") != "BETA" || live(w.a.ID) != "" {
		t.Fatal(l) // nothing happens before she agrees
	}
	al.want(200, "PUT", "/web/apps/"+id+"/channel", map[string]any{"channel": "BETA"})
	if version(al) != "2.0" || live(w.a.ID) != "2.0" || version(bob) != "1.0" {
		t.Fatal(version(al), live(w.a.ID), version(bob))
	}
	al.want(200, "PUT", "/web/apps/"+id+"/channel", map[string]any{"channel": "LIVE"})
	if version(al) != "1.0" {
		t.Fatal(version(al))
	}
	al.want(200, "PUT", "/web/apps/"+id+"/channel", map[string]any{"channel": "BETA"})
	// Taken off the channel, she loses the app she only had for testing.
	bob.want(200, "DELETE", p+"/channels/BETA/testers/alice", nil)
	al.want(404, "GET", "/web/apps/"+id, nil)
	// A public channel is open to everybody who knows the page.
	bob.want(200, "PATCH", p+"/channels/BETA", map[string]any{"public": true})
	if a := al.want(200, "GET", "/web/apps/"+id, nil); a["state"] != "test" || a["download"] != nil {
		t.Fatal(a)
	}
	al.want(200, "PUT", "/web/apps/"+id+"/channel", map[string]any{"channel": "BETA"})
	if live(w.a.ID) != "2.0" {
		t.Fatal(live(w.a.ID))
	}
	// Channels of one's own
	bob.want(200, "POST", p+"/channels", map[string]any{"name": "friends"})
	bob.want(409, "POST", p+"/channels", map[string]any{"name": "FRIENDS"})
	bob.want(200, "PATCH", p+"/channels/FRIENDS", map[string]any{"build": b2})
	bob.want(200, "DELETE", p+"/channels/FRIENDS", nil)
	bob.want(400, "DELETE", p+"/channels/BETA", nil)

	// Team roles
	bob.want(400, "PUT", p+"/team/bobby", map[string]any{"role": "developer"}) // the only owner
	bob.want(200, "PUT", p+"/team/alice", map[string]any{"role": "developer"})
	al.want(400, "POST", p+"/builds?channel=LIVE", testAPK(t, "com.bob.game", "3.0", 3, false))
	al.want(200, "POST", p+"/builds?channel=ALPHA", testAPK(t, "com.bob.game", "3.0", 3, false))
	al.want(400, "PUT", p+"/team/alice", map[string]any{"role": "owner"})
	al.want(400, "DELETE", p, nil)
	al.want(200, "DELETE", p+"/team/alice", nil)
	al.want(404, "GET", p, nil)
	bob.want(200, "DELETE", p, nil)
	bob.want(404, "GET", p, nil)

	// A system app stays with the administrators.
	sys, err := w.s.Store.CreateApp(ctx, store.App{PackageName: "com.sys", DisplayName: "S", Metadata: []byte(`{"system_update":true}`)})
	must(t, err)
	must(t, w.s.Store.SetTeamRole(ctx, sys.ID, w.b.ID, "owner"))
	bob.want(404, "GET", "/web/dev/apps/"+sys.ID, nil)
}

func TestChunkedUpload(t *testing.T) {
	w := newWorld(t)
	bob, al := w.signedIn("bobby"), w.signedIn("alice")
	apk := testAPK(t, "com.bob.game", "1.0", 1, false)
	id := bob.want(200, "POST", "/web/dev/apps", map[string]any{"name": "Game", "package": "com.bob.game"})["id"].(string)
	up := bob.want(200, "POST", "/web/uploads", map[string]any{"size": len(apk)})["id"].(string)
	put := "/web/uploads/" + up + "?offset="
	bob.want(200, "PUT", put+"0", apk[:100])
	bob.want(400, "PUT", put+"200", apk[200:])
	bob.want(400, "POST", "/web/dev/apps/"+id+"/builds?upload="+up, nil)
	al.want(404, "PUT", put+"100", apk[100:])
	if r := bob.want(200, "PUT", put+"50", apk[50:]); r["offset"] != float64(len(apk)) {
		t.Fatal(r)
	}
	bob.want(200, "POST", "/web/dev/apps/"+id+"/builds?upload="+up, nil)
	bob.want(404, "POST", "/web/dev/apps/"+id+"/builds?upload="+up, nil)

	var pic bytes.Buffer
	must(t, png.Encode(&pic, image.NewGray(image.Rect(0, 0, 4, 4))))
	m := bob.want(200, "POST", "/web/photos?name=a.png", pic.Bytes())
	if l := bob.want(200, "GET", "/web/photos", nil)["files"]; names(l, "name") != "a.png" {
		t.Fatal(l)
	}
	if u := bob.want(200, "POST", "/web/photos/share", map[string]any{"ids": []any{m["id"]}})["url"].(string); !strings.Contains(u, "/media/link/") {
		t.Fatal(u)
	}
	al.want(404, "POST", "/web/photos/share", map[string]any{"ids": []any{m["id"]}})
	al.want(400, "PATCH", "/web/settings", map[string]any{"photo": m["id"]})
	bob.want(200, "PATCH", "/web/settings", map[string]any{"photo": m["id"]})
}
