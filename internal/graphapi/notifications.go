package graphapi

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// Notifications in the headset. VrShell asks every 30 seconds for new ones
// and shows them on top of everything. Its converter (NetworkToAndroidNotif-
// Converter) reads most fields without looking whether they are there, and an
// exception ends the home screen. So every field below is always sent, long
// numbers as text, extra_data and deeplink_uri never empty, destination and
// notification_request never null.

const (
	shellNotificationFields = `id uuid ndid notification_type xnotif_type notification_seen_state send_time expiry_timestamp
		notification_request{id application{id package_name}}
		rendered_notification{title message category display_decision action_display_type actions{title} use_deeplink deeplink_uri extra_data destination{package launch_params}}`

	noticeLife  = 30 * 24 * time.Hour
	briefLife   = time.Hour        // what is only interesting right now
	popUpWindow = 10 * time.Minute // older ones only go in the list
	shellMax    = 20
	// How often a notification comes back after a start. If one ever crashes
	// the home screen, the headset recovers by itself.
	maxStarts = 5
)

// Kinds that the website and the phone app show in places of their own.
var briefKinds = map[string]bool{"CHAT": true, "FOLLOW_REQUEST": true, "PARTY_INVITE": true}

// Brief reports whether a kind of notification is only for the headset.
func Brief(kind string) bool { return briefKinds[kind] }

var (
	deeplinkRE  = regexp.MustCompile(`^(systemux|oculus|https)://[!-~]*$`)
	shellIDRE   = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
	defaultLink = "systemux://notifications"
)

func shellNotifications(x *exec, u *store.User) any {
	nodes := []Obj{}
	reply := func() any { return Obj{"edges": nodes} }
	recent := x.str("sentSecondsAgo") != ""
	if recent && x.str("includedInFeed") == "" {
		return reply() // silent ones carry data for apps; nothing here sends any
	}
	rs, err := x.s.Store.Records(x.ctx, "notification", u.ID, "", 100) // newest first
	x.fail(err)
	for _, r := range rs {
		// Records from before numeric ids can't be shown.
		if r.Status != "PENDING" || !shellIDRE.MatchString(r.ID) || len(nodes) == shellMax {
			continue
		}
		fresh := time.Since(r.CreatedAt) < popUpWindow
		if recent && (!fresh || r.Data["shown"] == true) || !recent && briefKinds[r.Subject] {
			continue
		}
		starts, _ := strconv.Atoi(scalar(r.Data["starts"]))
		if !recent {
			if starts++; starts > maxStarts {
				continue
			}
			r.Data["starts"] = starts
		}
		if r.Data["shown"] != true || !recent {
			r.Data["shown"] = true
			left := noticeLife
			if briefKinds[r.Subject] {
				left = briefLife
			}
			_, err := x.s.Store.PutRecord(x.ctx, r, max(left-time.Since(r.CreatedAt), time.Minute))
			x.fail(err)
		}
		nodes = append(nodes, Obj{"node": shellNotification(r, recent)})
	}
	return reply()
}

func shellNotification(r store.Record, popUp bool) Obj {
	link := scalar(r.Data["deeplink"])
	if !deeplinkRE.MatchString(link) {
		link = defaultLink
	}
	how := "FEED"
	if popUp {
		how = "FEED_AND_TOAST"
	}
	title := scalar(r.Data["title"])
	if title == "" {
		title = "Noculus"
	}
	at := func(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }
	return Obj{"id": r.ID, "uuid": r.ID, "ndid": r.ID, "notification_type": r.Subject, "xnotif_type": strings.ToLower(r.Subject), "notification_seen_state": "UNSEEN_AND_UNREAD",
		"send_time": at(r.CreatedAt), "expiry_timestamp": at(r.CreatedAt.Add(noticeLife)),
		"notification_request": Obj{"id": "0", "application": Obj{"id": "0", "package_name": "com.oculus.vrshell"}},
		"rendered_notification": Obj{"title": title, "message": scalar(r.Data["message"]), "category": "", "display_decision": how, "action_display_type": "", "actions": []Obj{},
			"use_deeplink": true, "deeplink_uri": link, "extra_data": "{}", "destination": Obj{"package": "", "launch_params": ""}}}
}

// shellSeen keeps what the headset says about a notification that it showed.
func shellSeen(x *exec, u *store.User) any {
	in, _ := x.args["input_data"].(map[string]any)
	if in == nil {
		in = x.args
	}
	r, err := x.s.Store.RecordByID(x.ctx, "notification", scalar(in["notification"]))
	if errors.Is(err, store.ErrNotFound) || err == nil && r.UserID != u.ID {
		return Obj{"success": false} // replaced by a newer one, or gone
	}
	if x.ok(err) && r.Status == "PENDING" && scalar(in["seen_state"]) == "SEEN_AND_READ" {
		x.fail(x.s.Store.SetRecordStatus(x.ctx, "notification", r.ID, "READ"))
	}
	return success
}

// brief tells somebody's headset about something that they also see elsewhere.
// A newer one about the same thing replaces it.
func (s *Service) brief(ctx context.Context, to store.User, kind, about, title, message, deeplink string) {
	rs, err := s.Store.Records(ctx, "notification", to.ID, kind, 50)
	for _, r := range rs {
		if err == nil && scalar(r.Data["about"]) == about {
			_, err = s.Store.DeleteRecord(ctx, "notification", to.ID, r.ID)
		}
	}
	if err == nil {
		_, err = s.Store.PutRecord(ctx, store.Record{Kind: "notification", UserID: to.ID, Subject: kind, Status: "PENDING",
			Data: map[string]any{"title": clip(title, 200), "message": clip(message, 300), "deeplink": deeplink, "about": about}}, briefLife)
	}
	if err != nil { // the message or invitation itself went through
		s.Log.Error("notification not stored", "err", err)
	}
}

func (s *Service) nameOf(ctx context.Context, id string) string {
	u, err := s.Store.UserByID(ctx, id)
	if err != nil {
		return "Somebody"
	}
	return firstNonEmpty(u.DisplayName, u.Username)
}

// send adds a message to a chat and tells the others.
func (s *Service) send(ctx context.Context, g store.Group, from, body, sticker string) (int64, error) {
	return s.sendOnce(ctx, g, from, body, sticker, "")
}

// sendOnce tells a message from its repetition by the id that the client gave it.
func (s *Service) sendOnce(ctx context.Context, g store.Group, from, body, sticker, client string) (int64, error) {
	if !s.sent.allow(from, time.Now()) {
		return 0, UserError("You're writing too fast. Wait a moment.")
	}
	id, added, err := s.Store.AddMessageOnce(ctx, g.ID, from, body, sticker, client)
	if err != nil || !added {
		return id, err
	}
	us, err := s.Store.GroupUsers(ctx, g.ID, "admin", "member")
	if err != nil {
		s.Log.Error("nobody told about a message", "err", err)
		return id, nil
	}
	title, text := s.nameOf(ctx, from), body
	// The headset's own chat screen gets messages over a connection to Meta
	// (MQTT with their sync engine), so the website shows the conversation.
	link := "systemux://browser?uri=" + url.QueryEscape(s.PublicBaseURL+"/chats/"+g.ID)
	if strings.TrimSpace(text) == "" {
		text = s.inPlaceOfText(ctx, sticker)
	}
	if !g.IsDirect && g.Name != "" {
		title += " in " + g.Name
	}
	for _, t := range us {
		if t.ID != from {
			s.brief(ctx, t, "CHAT", g.ID, title, text, link)
		}
	}
	return id, nil
}

// inviteToParty also tells the person.
func (s *Service) inviteToParty(ctx context.Context, party string, to store.User, by string) error {
	if err := s.Store.InviteToParty(ctx, party, to.ID, by); err != nil {
		return err
	}
	s.brief(ctx, to, "PARTY_INVITE", party, s.nameOf(ctx, by), "Invites you to a party", "systemux://aui-people-blended")
	return nil
}
