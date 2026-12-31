package httpapi

import (
	"encoding/json"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

func (s *Server) deviceServiceRoutes(mux *http.ServeMux) {
	// Accounts
	mux.HandleFunc("GET /pwd_key_fetch", s.handlePasswordKey)
	mux.HandleFunc("POST /accounts_login", s.handleAccountsLogin)
	mux.HandleFunc("POST /change_pin", s.handleChangePIN)
	mux.HandleFunc("POST /verify_pin", s.handleVerifyPIN)
	for _, p := range []string{"/resend_delta_pin", "/login_checkpoint_verify", "/two_factor_methods", "/two_factor_send_code", "/two_factor_verify_code"} {
		mux.HandleFunc("GET "+p, handleNoSecondFactor)
		mux.HandleFunc("POST "+p, handleNoSecondFactor)
	}
	mux.HandleFunc("POST /auth/create_session_for_app", s.handleSessionForApp)
	mux.HandleFunc("POST /api/v1/auth/nonce", s.handleNonceCreate)
	mux.HandleFunc("POST /api/v1/auth/nonce/exchange", s.handleNonceExchange)

	// First sign-in of a headset
	mux.HandleFunc("POST /device/login", s.handleDeviceCode)
	mux.HandleFunc("POST /device/retrieve_secondary_user_verification_code", s.handleDeviceCode)
	mux.HandleFunc("POST /device/login_status", s.handleDeviceCodeStatus)
	mux.HandleFunc("POST /device/relogin_notification", handleNoMail)
	mux.HandleFunc("POST /device/send_email", handleNoMail)
	mux.HandleFunc("GET /device", s.handleDevicePage)
	mux.HandleFunc("POST /device", s.handleDeviceApprove)
	mux.HandleFunc("POST /account_migration_status_query", s.handleMigrationStatus)
	for _, m := range []string{"GET", "POST"} {
		mux.HandleFunc(m+" /user_checks", s.handleUserCheck)
		mux.HandleFunc(m+" /user_checks_by_alias", s.handleUserCheck)
	}
	mux.HandleFunc("POST /simile_url_library_query", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"urls": map[string]any{}}) // web pages of Meta's own sites
	})
	for _, p := range []string{"native_sso_tokens_query", "native_sso_blobs_decrypt", "native_sso_blobs_decrypt_for_frl_oc_tokens"} {
		mux.HandleFunc("POST /auth/"+p, handleNoWorkSSO)
	}
	mux.HandleFunc("POST /api/v1/me/headset-codes", s.handleHeadsetCode)
	mux.HandleFunc("POST /api/v1/me/headset-tokens", s.handleHeadsetTokens)
	mux.HandleFunc("GET /api/v1/me/headset-codes/{code}", s.handleHeadsetCodeStatus)
	mux.HandleFunc("POST /api/v1/me/headset-codes/{code}", s.handleHeadsetCodeStatus)

	// VrShell's avatar renderer: Meta's 3D assets aren't available here.
	mux.HandleFunc("GET /user/{id}/avatar/deliverables", func(w http.ResponseWriter, r *http.Request) {
		writeAPIError(w, http.StatusNotFound, "no avatar assets on this server", "NotFound", 404)
	})

	// Files
	mux.HandleFunc("GET /media/", s.handleMedia)
	mux.HandleFunc("GET /media/chat/{id}/{key}", s.handleChatFile)
	mux.HandleFunc("GET /api/v1/me/media", s.handleMediaList)
	mux.HandleFunc("POST /api/v1/me/media", s.handleMediaUpload)
	mux.HandleFunc("DELETE /api/v1/me/media/{id}", s.handleMediaDelete)
	mux.HandleFunc("POST /user_update_avatar_metadata", s.handleAvatarMetadata)
	mux.HandleFunc("POST /oc_vr_to_app_share", s.handleShareToApp)
	mux.HandleFunc("POST /report_bug", s.handleReportBug)
	mux.HandleFunc("POST /video_upload_start", s.handleVideoStart)
	mux.HandleFunc("POST /video_upload_transfer", s.handleVideoTransfer)
	mux.HandleFunc("POST /video_upload_submit", s.handleVideoSubmit)
	mux.HandleFunc("POST /upload_image", s.handleUploadImage)
	mux.HandleFunc("POST /mobile/generic_android_crash_logs", s.handleCrashLog)
	mux.HandleFunc("POST /mobile/generic_android_crash_logs/{app}", s.handleCrashLog)
	mux.HandleFunc("POST /mobile/generic_android_crash_logs/{app}/{$}", s.handleCrashLog)
	mux.HandleFunc("POST /mobile/reliability_event_log_upload/{$}", s.handleCrashLog)
	mux.HandleFunc("GET /binaries/download/{$}", func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("id", r.URL.Query().Get("id"))
		s.handleBinaryDownload(w, r)
	})
	for ns := range uploadNamespaces {
		mux.HandleFunc("GET /"+ns+"/{key}", s.handleResumable)
		mux.HandleFunc("POST /"+ns+"/{key}", s.handleResumable)
	}

	// Presence, parties, messages, remote control (for companion clients)
	mux.HandleFunc("PUT /api/v1/me/presence", s.handlePresence)
	mux.HandleFunc("DELETE /api/v1/me/presence", s.handlePresence)
	mux.HandleFunc("GET /api/v1/party/{op}", s.handleParty)
	mux.HandleFunc("POST /api/v1/party/{op}", s.handleParty)
	mux.HandleFunc("POST /api/v1/parties/{id}/join", s.handlePartyJoin)
	mux.HandleFunc("GET /api/v1/groups/{id}/messages", s.handleMessages)
	mux.HandleFunc("POST /api/v1/groups/{id}/messages", s.handleMessages)
	mux.HandleFunc("GET /api/v1/me/devices", s.handleDevices)
	mux.HandleFunc("POST /api/v1/me/remote-installs", s.handleRemoteInstall)
	mux.HandleFunc("POST /api/v1/me/remote-launches", s.handleRemoteLaunch)
	mux.HandleFunc("GET /api/v1/me/notifications", s.handleNotifications)
	for _, m := range []string{"GET", "POST", "DELETE"} {
		mux.HandleFunc(m+" /api/v1/me/devices/{id}/remote-wipe", s.handleRemoteWipe)
	}

	// Casting to a browser
	mux.HandleFunc("GET /cast/{id}", s.handleCastPage)
	mux.HandleFunc("POST /cast/{id}/offer", s.handleCastOffer)
	mux.HandleFunc("POST /cast/{id}/answer", s.handleCastAnswer)

	// Services that need Meta's own infrastructure
	for _, p := range vestaCalls {
		for _, id := range []string{"ocid", "fbid"} {
			for _, m := range []string{"GET", "POST"} {
				mux.HandleFunc(m+" /vesta_"+p+"_with_"+id+"_based_auth", s.handleVesta)
			}
		}
	}
	mux.HandleFunc("POST /rl_push_notification_subscribe", s.handleBrowserPush)
	mux.HandleFunc("GET /get_accounts_center_cookie", s.handleNoCookie)
	mux.HandleFunc("POST /get_accounts_center_cookie", s.handleNoCookie)

	// There is no push service to register with; headsets poll.
	mux.HandleFunc("POST /push_token_register", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"success": true})
	})
	// Meta replaces the code of its React Native apps between system updates.
	// An empty answer says that there is nothing newer.
	s.bridgeRoutes(mux)
	s.gatewayRoutes(mux)
	mux.HandleFunc("POST /messaging/lightspeed/request", s.chatSync)
	mux.HandleFunc("POST /messaging/lightspeed/unauthenticated_request", s.chatSync)
	mux.HandleFunc("GET /react_native_update", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{})
	})
	mux.HandleFunc("/", s.handleFallback)
}

// Vesta keeps end-to-end encryption keys in Meta's hardware security modules.
// Clients only accept answers signed by those, so nobody else can provide it.
var vestaCalls = []string{"init", "begin_register", "finish_register", "begin_login", "finish_login", "get_user_info", "get_success_restore_history", "delete_account"}

func (s *Server) handleVesta(w http.ResponseWriter, r *http.Request) {
	if s.authed(w, r, false) == nil {
		return
	}
	if strings.HasPrefix(r.URL.Path, "/vesta_get_user_info") {
		writeJSON(w, http.StatusOK, map[string]any{"is_registered": false})
		return
	}
	writeAPIError(w, http.StatusNotImplemented, "key backup needs Meta's hardware security modules", "NotImplemented", 2)
}

func (s *Server) handleNoCookie(w http.ResponseWriter, r *http.Request) {
	writeAPIError(w, http.StatusNotImplemented, "Accounts Center is a Meta website and is not provided", "NotImplemented", 2)
}

// handleBrowserPush remembers the browser's push subscription.
func (s *Server) handleBrowserPush(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	_ = r.ParseForm()
	p := s.authed(w, r, false)
	if p == nil {
		return
	}
	d := map[string]any{}
	for k, v := range r.PostForm {
		if k != "access_token" && len(d) < 30 {
			d[clip(k, 100)] = clip(strings.Join(v, ","), 4096)
		}
	}
	if _, err := s.Store.PutRecord(r.Context(), store.Record{ID: "webpush:" + p.User.ID + ":" + p.DeviceID, Kind: "browser_push", UserID: p.User.ID, Subject: p.DeviceID, Data: d}, 0); err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// ---------- everything else ----------

var (
	versionRE = regexp.MustCompile(`^/v[0-9]{1,2}\.[0-9]/`)
	digitsRE  = regexp.MustCompile(`[0-9]{5,}|[0-9a-fA-F-]{24,}`)
)

// normalize removes the Graph API version prefix some clients use.
func normalize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m := versionRE.FindString(r.URL.Path); m != "" {
			r2 := *r
			u := *r.URL
			u.Path, u.RawPath = u.Path[len(m)-1:], ""
			r2.URL = &u
			r = &r2
		}
		next.ServeHTTP(w, r)
	})
}

const maxUnknownPaths = 1000

// handleFallback serves paths that begin with an object id, which the mux
// cannot express, and records calls this server does not know.
func (s *Server) handleFallback(w http.ResponseWriter, r *http.Request) {
	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(segs) == 2 && segs[1] == "user_cloud_backup" && r.Method == http.MethodPost {
		s.handleBackupUpload(w, r, segs[0])
		return
	}
	if s.Graph.ServeSDK(w, r) {
		return
	}
	// A link copied from a message may end in punctuation.
	if to := path.Clean(strings.TrimRight(r.URL.Path, "/.,*)")); r.Method == http.MethodGet && strings.HasPrefix(to, "/") && to != "/" && to != r.URL.Path && strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Redirect(w, r, to, http.StatusFound)
		return
	}
	name := r.Method + " " + clip(digitsRE.ReplaceAllString(r.URL.Path, "{id}"), 200)
	s.mu.Lock()
	fresh := !s.unknownPaths[name] && len(s.unknownPaths) < maxUnknownPaths
	if fresh {
		s.unknownPaths[name] = true
	}
	s.mu.Unlock()
	if fresh && r.URL.Path != "/" && r.URL.Path != "/favicon.ico" {
		keys := []string{}
		for k := range r.URL.Query() {
			if len(keys) < 50 {
				keys = append(keys, clip(k, 100))
			}
		}
		b, _ := json.Marshal(map[string]any{"host": clip(r.Host, 200), "parameters": keys, "content_type": clip(r.Header.Get("Content-Type"), 200)})
		if err := s.Store.InsertUnknownOperation(r.Context(), "", name, "rest:"+clip(r.UserAgent(), 160), b); err != nil {
			s.Log.Error("unknown call not recorded", "err", err)
		}
	}
	writeAPIError(w, http.StatusNotFound, "unknown path", "GraphMethodException", 803)
}

// longTransfer reports whether a request may take longer than an API call.
func longTransfer(path string) bool {
	first, rest, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	_, resumable := uploadNamespaces[first]
	switch first {
	case "media", "binaries", "assets", "backups", "ota", "report_bug", "video_upload_transfer", "video_upload_submit", "oculus_package_parts":
		return true
	}
	return resumable || strings.HasSuffix(rest, "user_cloud_backup") || path == "/api/v1/me/media" || path == "/web/admin/apk" || strings.HasPrefix(path, "/admin/v1/ota/releases") ||
		(strings.HasPrefix(path, "/admin/v1/apps/") && strings.HasSuffix(path, "/binaries"))
}

const longTimeout = 6 * time.Hour
