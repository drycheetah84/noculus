package graphapi

import (
	"strings"

	"github.com/quest-private/meta-backend/internal/store"
)

// Reports about people and content. All of them end up as "abuse_report"
// records, which the administrator reads (GET /admin/v1/...).

type reason struct{ code, label string }

var (
	peopleReasons = []reason{{"HARASSMENT_OR_BULLYING", "Harassment or bullying"}, {"HATE_SPEECH", "Hate speech"}, {"SEXUAL_CONTENT", "Sexual content"}, {"VIOLENCE", "Violence or threats"},
		{"CHILD_SAFETY", "A child may be in danger"}, {"IMPERSONATION", "Pretending to be someone else"}, {"SPAM", "Spam or scam"}, {"SOMETHING_ELSE", "Something else"}}
	contentReasons = []reason{{"FAKE_APP", "Fake or misleading"}, {"FRAUD_AND_SCAMS", "Fraud or scam"}, {"INAPPROPRIATE_CONTENT", "Inappropriate content"}, {"PRIVACY_CONCERNS", "Privacy concerns"},
		{"SPAM", "Spam"}, {"OTHER_CONTENT_VIOLATION", "Something else"}}
)

func reportReasons(entry string) []Obj {
	list := peopleReasons
	if e := strings.ToLower(entry); strings.Contains(e, "review") || strings.Contains(e, "app") && !strings.Contains(e, "user") || strings.Contains(e, "item") {
		list = contentReasons
	}
	out := []Obj{}
	for _, r := range list {
		out = append(out, Obj{"report_reason": r.code, "display_string": r.label, "video_evidence_mode": "OPTIONAL", "report_category_id": nil, "steps": nil,
			"generic_text": nil, "generic_url": nil, "generic_url_text": nil, "contextual_education": nil, "report_sub_reasons": []Obj{}})
	}
	return out
}

func (x *exec) reportTarget(id string) any {
	o, ok := x.node(id).(Obj)
	if !ok {
		return nil
	}
	pic, _ := o["icon_image"].(Obj)
	if p, ok := o["profile_photo"].(Obj); ok {
		pic = p
	}
	return Obj{"name": scalar(o["display_name"]), "thumbnail": pic["uri"]}
}

// report stores a report; reply gets the record's id.
func report(kind string, subject []string, reply func(x *exec, id string) any) rootFunc {
	return authed(func(x *exec, u *store.User) any {
		sub := clip(x.str(subject...), 200)
		if t := x.target(subject...); t != nil {
			sub = t.ID
		}
		reason := clip(x.str("report_reason", "reason"), 200)
		if sub == "" {
			return x.unresolved("reported object")
		}
		r, ok := x.put("abuse_report", u.ID, sub, "RECEIVED", map[string]any{"type": kind, "reason": reason, "subreason": clip(x.str("subreason"), 200),
			"details": clip(x.str("description", "additional_details", "content"), 5000), "session_id": clip(x.str("session_id", "flow_session_id"), 200),
			"entrypoint": clip(x.str("source", "entry_point"), 200), "content_type": clip(x.str("content_type"), 100), "thread": clip(x.str("thread_id", "thread"), 200)})
		if !ok {
			return nil
		}
		return reply(x, r.ID)
	})
}

func idReply(field string) func(x *exec, id string) any {
	return func(x *exec, id string) any { return Obj{field: id, "client_mutation_id": x.mutationID()} }
}

func reelReply(x *exec, id string) any {
	return Obj{"error_message": nil, "report_type": "REEL", "confirmation_title": "Report sent", "confirmation_subtitle": "The administrator of this server will look at it."}
}

var reportRoots = map[string]rootFunc{
	"challenge_abuse_report_create": report("challenge", []string{"challenge_id"}, idReply("report_id")),
	"content_feedback_report":       report("content", []string{"content_id"}, idReply("report_id")),
	"create_messenger_group_abuse_report": report("group", []string{"group_id", "thread_id", "reportee"}, func(x *exec, id string) any {
		return Obj{"client_mutation_id": x.mutationID(), "group_report": Obj{"id": id}, "chat_report": Obj{"id": id}}
	}),
	"fb_reel_abuse_report_create":      report("reel", []string{"reel_id", "content_id", "video_id", "media_id"}, reelReply),
	"ig_reel_abuse_report_create":      report("reel", []string{"reel_id", "content_id", "video_id", "media_id"}, reelReply),
	"oc_create_horizon_vr_post_report": report("post", []string{"horizon_vr_post_id", "post_id"}, func(x *exec, id string) any { return Obj{"error_message": nil} }),
	"vr_event_abuse_report_create": report("event", []string{"event_id"}, func(x *exec, id string) any {
		return Obj{"abuse_report": Obj{"__typename": "VREventAbuseReport", "id": id}}
	}),
	"xfb_create_srt_job_horizon_event_report": report("event", []string{"horizon_event_id"}, idReply("integrity_check_id")),
	"xfb_create_srt_job_horizon_user_conduct_report": report("user", []string{"reportee_id"}, func(x *exec, id string) any {
		return Obj{"horizon_integrity_checks_id": id, "is_report_limit": false}
	}),
	"xfb_create_srt_job_horizon_world_report": report("world", []string{"world_id"}, func(x *exec, id string) any {
		return Obj{"client_mutation_id": x.mutationID(), "return_status": "SUCCESS", "integrity_check_id": id}
	}),
	"xfb_horizon_digigoods_listing_reactive_report": report("listing", []string{"listing_id"}, func(x *exec, id string) any {
		return Obj{"success": true, "integrity_check_id": id, "error_message": nil}
	}),
	"xoc_builder_profile_report": report("developer", []string{"builder_profile_id"}, func(x *exec, id string) any {
		return Obj{"report_id": id, "reported_content_id": x.str("builder_profile_id")}
	}),
	"xoc_create_app_flag_report_app_flag_report": report("app", []string{"application"}, func(x *exec, id string) any { return Obj{"app_flag_report": Obj{"id": id}} }),
	"xoc_quality_rating_moderation_request_create": report("review", []string{"reviewID", "review_id"}, func(x *exec, id string) any {
		r, err := x.s.Store.RecordByID(x.ctx, "app_review", x.str("reviewID", "review_id"))
		if !x.ok(err) {
			return nil
		}
		return Obj{"quality_rating_moderation_request": Obj{"id": id, "quality_rating": x.reviewObj(r)}}
	}),
	// Reports are readable by the server's administrator, so the headset's
	// message evidence is not encrypted to a key of Meta's.
	"nonfs_ple_key_exchange": noService,
}
