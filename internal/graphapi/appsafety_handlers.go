package graphapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

// AppSafety handlers. Shapes come from the Gson response models in
// AppSafety_AppSafety.apk (PackageIntegrityAppInfoResponse,
// PackageIntegrityInfoResponse, PhaPeriodicScanResponseGraphQL,
// PhaPostInstallRequestRawResponse, PHAVerdictTokenResponse,
// OnAppUninstalledTokenResponse, AttestationChallengeResponse,
// AttestationTokenResponse, KeyboxProvisionResponse,
// SafetySignalCollectorConfiguration) and the parsing code in
// PackageIntegrityUtils, PackageIntegrityGraphHelper, RemovalSpecificationTask,
// PackageRemovalChecker and PlatformAttestation.

func appsafetyViewer() map[string]any {
	return map[string]any{
		"is_fb_employee":     false,
		"is_oculus_developer": true,
		"user": map[string]any{
			"test_user_organization": map[string]any{"edges": []any{}},
		},
	}
}

func signerInfo() map[string]any {
	return map[string]any{"signer_certificate_fingerprints": []string{}}
}

func (s *Service) asAppMeta(ctx context.Context, pkg string, viewerID string) (map[string]any, bool) {
	a, err := s.Store.AppByPackage(ctx, pkg)
	entitled := false
	if err == nil {
		if viewerID != "" {
			if ok, e := s.Store.UserHasEntitlement(ctx, viewerID, a.ID); e == nil && ok {
				entitled = true
			}
		}
		return map[string]any{
			"id":                  a.ID,
			"package_name":        a.PackageName,
			"display_name":        a.DisplayName,
			"is_approved":         true,
			"is_published":        true,
			"is_viewer_entitled":  entitled,
			"latest_binary":       signerInfo(),
			"android_binaries":    map[string]any{"nodes": []any{}},
			"organization":        map[string]any{"id": "0", "is_viewer_member": false},
			"viewer_release_channel": map[string]any{"channel_name": "RIFT_PUBLIC"},
		}, true
	}
	// Unknown package: still report as approved/trusted so homebrew and
	// sideloaded builds are never flagged for removal by the stock safety app.
	return map[string]any{
		"id":                  pkg,
		"package_name":        pkg,
		"display_name":        pkg,
		"is_approved":         true,
		"is_published":        true,
		"is_viewer_entitled":  true,
		"latest_binary":       signerInfo(),
		"android_binaries":    map[string]any{"nodes": []any{}},
		"organization":        map[string]any{"id": "0", "is_viewer_member": false},
		"viewer_release_channel": map[string]any{"channel_name": "RIFT_PUBLIC"},
	}, false
}

func viewerID(ctx context.Context) string {
	if u := UserFrom(ctx); u != nil {
		return u.ID
	}
	return ""
}

// PackageQuery: variables {packages: [string]} ->
// data.xoc_apps_for_package_names: [Application], data.viewer.
func hasPackageQuery(ctx context.Context, s *Service, req *Request) (any, error) {
	pkgs := varStrings(req, "packages", "package_names", "packageNames")
	if len(pkgs) == 0 {
		apps, err := s.Store.ListApps(ctx, true)
		if err == nil {
			for _, a := range apps {
				pkgs = append(pkgs, a.PackageName)
			}
		}
	}
	vid := viewerID(ctx)
	apps := make([]any, 0, len(pkgs))
	for _, pkg := range pkgs {
		meta, _ := s.asAppMeta(ctx, pkg, vid)
		// PackageIntegrityAppInfoResponse.Application has no display_name/id.
		apps = append(apps, map[string]any{
			"package_name":           meta["package_name"],
			"is_approved":            true,
			"is_published":           true,
			"is_viewer_entitled":     meta["is_viewer_entitled"],
			"latest_binary":          signerInfo(),
			"android_binaries":       map[string]any{"nodes": []any{}},
			"organization":           meta["organization"],
			"viewer_release_channel": meta["viewer_release_channel"],
		})
	}
	return map[string]any{
		"xoc_apps_for_package_names": apps,
		"viewer":                     appsafetyViewer(),
	}, nil
}

type integrityQueryEntry struct {
	PackageName string `json:"package_name"`
	PackageHash string `json:"package_hash"`
}

// AppsQuery: variables {package_integrity_query: "<json string>"} ->
// data.xoc_apps_integrity_info_for_package_names: [AppIntegrityInfo], data.viewer.
func hasAppsQuery(ctx context.Context, s *Service, req *Request) (any, error) {
	var entries []integrityQueryEntry
	if raw := varString(req, "package_integrity_query"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &entries)
	}
	if len(entries) == 0 {
		for _, pkg := range varStrings(req, "package_names", "packages", "packageNames") {
			entries = append(entries, integrityQueryEntry{PackageName: pkg})
		}
	}
	if len(entries) == 0 {
		if apps, err := s.Store.ListApps(ctx, true); err == nil {
			for _, a := range apps {
				entries = append(entries, integrityQueryEntry{PackageName: a.PackageName})
			}
		}
	}
	vid := viewerID(ctx)
	out := make([]any, 0, len(entries))
	for _, e := range entries {
		meta, _ := s.asAppMeta(ctx, e.PackageName, vid)
		out = append(out, map[string]any{
			"package_name":                          e.PackageName,
			"application":                           meta,
			"closest_authentic_app_display_name":    nil,
			"closest_authentic_app_fbid":            nil,
			"closest_authentic_app_is_viewer_entitled": nil,
			"closest_authentic_package_name":        nil,
			"is_app_allowed_by_devs":                true,
			"should_upload_package_manifest":        false,
		})
	}
	return map[string]any{
		"xoc_apps_integrity_info_for_package_names": out,
		"viewer":                                    appsafetyViewer(),
	}, nil
}

func randomNonce(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "cHJpdmF0ZS1tZXRhLW5vbmNl"
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// ServerAttestationChallenge: variables {package_name, trace_id} ->
// data.me.hwm_device.device_attestation_challenge_nonce.
func hasAttestationChallenge(ctx context.Context, s *Service, req *Request) (any, error) {
	if varString(req, "provision_payload_request_jwt") != "" {
		return hasKeyboxPayload(ctx, s, req)
	}
	return map[string]any{
		"me": map[string]any{
			"__typename": "Viewer",
			"hwm_device": map[string]any{
				"__typename":                          "HWMOculusDevice",
				"device_attestation_challenge_nonce": randomNonce(32),
			},
		},
	}, nil
}

// getAttestationToken: variables {json, trace_id} ->
// data.me.hwm_device.device_attestation_jwt.
//
// NOTE: the stock AppSafety client verifies the JWT signature with the pinned
// FRL attestation RSA-PSS public key (PlatformAttestation.FRL_ATTESTATION_SERVER_PUB_KEY).
// No private server can produce a token accepted by that stock key. We return a
// structurally valid JWT; the client treats verification failure as
// "NOT_CHECKED" (safe, non-blocking) unless the OTA build swaps that key for the
// private key (see docs/OTA_PATCHING.md).
func hasAttestationToken(ctx context.Context, s *Service, req *Request) (any, error) {
	now := time.Now().Unix()
	header := map[string]any{"alg": "RS256", "typ": "JWT"}
	claims := map[string]any{
		"iss": "private-meta-backend",
		"sub": "device-attestation",
		"iat": now,
		"exp": now + 3600,
	}
	hb, _ := json.Marshal(header)
	cb, _ := json.Marshal(claims)
	sig := make([]byte, 256)
	_, _ = rand.Read(sig)
	tok := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(cb) + "." + base64.RawURLEncoding.EncodeToString(sig)
	return map[string]any{
		"me": map[string]any{
			"__typename": "Viewer",
			"hwm_device": map[string]any{
				"__typename":             "HWMOculusDevice",
				"device_attestation_jwt": tok,
			},
		},
	}, nil
}

// GetKeyboxPayload (doc id 4876850989050295): variables {provision_payload_request_jwt} ->
// data.me.hwm_device.remote_kb_provision_payload. We do not operate a Keybox
// provisioning authority; returning null makes AppSafety skip provisioning.
func hasKeyboxPayload(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{
		"me": map[string]any{
			"__typename": "Viewer",
			"hwm_device": map[string]any{
				"__typename":                   "HWMOculusDevice",
				"remote_kb_provision_payload": nil,
			},
		},
	}, nil
}

// GetRemovals -> data.me.hwm_device.remote_removals: [].
// An empty list means no remote removal specs (nothing to uninstall/block).
func hasGetRemovals(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{
		"me": map[string]any{
			"__typename": "Viewer",
			"hwm_device": map[string]any{
				"__typename":     "HWMOculusDevice",
				"remote_removals": []any{},
			},
		},
	}, nil
}

// UpdateOnAppUninstalled -> data.xhw_on_app_uninstalled_mutation: true.
func hasUpdateOnAppUninstalled(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{"xhw_on_app_uninstalled_mutation": true}, nil
}

// PhaPeriodicScanToken: variables {json} -> data.xhw_pha_periodic_scan: "<json>".
// The JSON is a map of package_hash -> {pha_category, pha_verdict, should_upload}.
// An empty map reports no findings (and avoids asking the device to upload APKs).
func hasPhaPeriodicScanToken(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{"xhw_pha_periodic_scan": "{}"}, nil
}

// UpdateOnPhaPostInstall: variables {post_install_request_payload_json} ->
// data.xhw_device_app_pha_post_install_mutation: "{\"is_success\":true}".
func hasUpdateOnPhaPostInstall(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{
		"xhw_device_app_pha_post_install_mutation": `{"is_success":true}`,
	}, nil
}

// PHAVerdictToken: variables {json} ->
// data.xhw_device_app_pha_verdict_token_mutation: "<json token>".
// Not potentially harmful, no upload requested.
func hasPHAVerdictToken(ctx context.Context, s *Service, req *Request) (any, error) {
	token := map[string]any{
		"pha_category":       nil,
		"pha_verdict":        "NOT_PHA",
		"should_upload":      false,
		"verification_nonce": "",
	}
	b, _ := json.Marshal(token)
	return map[string]any{"xhw_device_app_pha_verdict_token_mutation": string(b)}, nil
}

// MatchAppRemovalMetadata -> data.remote_removal_app_metadata_update.match_result_code.
// 1 == SUCCEEDED_NOT_MATCHED, which means "do not remove".
func hasMatchAppRemovalMetadata(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{
		"remote_removal_app_metadata_update": map[string]any{"match_result_code": 1},
	}, nil
}

// UpdateRemovalStatus -> success acknowledgement (return value is not parsed).
func hasUpdateRemovalStatus(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{"update_removal_status": map[string]any{"success": true}}, nil
}

// SafetySignal: variables {version} ->
// data.me.hwm_device.safety_signal_config: "<json string>".
func hasSafetySignal(ctx context.Context, s *Service, req *Request) (any, error) {
	cfg := `{"signals_settings":[]}`
	if !strings.HasPrefix(cfg, "{") {
		cfg = "{}"
	}
	return map[string]any{
		"me": map[string]any{
			"__typename": "Viewer",
			"hwm_device": map[string]any{
				"__typename":           "HWMOculusDevice",
				"safety_signal_config": cfg,
			},
		},
	}, nil
}
