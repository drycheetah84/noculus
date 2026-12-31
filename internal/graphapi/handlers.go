package graphapi

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/store"
)

func (s *Service) registerHandlers() {
	h := map[string]HandlerFunc{
		// Horizon account control (hard-coded doc ids)
		"OcPingSession":                   hOcPingSession,
		"OcUplevelProfileTokenToFrlToken": hOcUplevelToken,
		"OcGetAppId":                      hOcGetAppId,
		"MtCreateProfileToken":            hMtCreateProfileToken,
		"SetDeviceOwner":                  hSetDeviceOwner,
		// OSUpdater
		"OTAClientEventCheckpoint": hOTAClientEventCheckpoint,
		// Identity / Horizon
		// OCMS store / entitlements / library
		"GetQ4bConsentedApps":         hQ4bConsentedApps,
		// Consent / trust (RLTrustService)
		// Identity/age-gate/integrity gates (permissive defaults)
		// Q4B / ITAP managed store (hardware + facebook schemas)
		"ManagedApps":                 hQ4bManagedApps,
		"ManagedAppImages":            hQ4bManagedAppImages,
		"DefaultAppsConfig":           hQ4bDefaultAppsNuxConfig,
		"AssignOptionalApp":           hQ4bAssignOptionalApp,
		"CompanyApps":                 hQ4bCompanyApps,
		"CreateItapApp":               hQ4bCreateItapApp,
		"UpdateItapApp":               hQ4bUpdateItapApp,
		"ItapDeviceConfigQuery":       hQ4bItapDeviceConfig,
		"GetDefaultAppsConfig":        hQ4bGetDefaultAppsConfig,
		"GetAppInstallStatus":         hQ4bGetAppInstallStatus,
		"OculusACSConfigQuery":        hQ4bOculusACSConfig,
		"OculusACSIssueQuery":         hQ4bOculusACSIssue,
		"OculusWpsAnonymousLocalIndexQuery":   hQ4bWPSAnonymous,
		"OculusWpsAnonymousNoLocalIndexQuery": hQ4bWPSAnonymous,
		"LowBatteryNotification":      hQ4bLowBatteryNotification,
		"InsufficientNegotiatedPowerNotificationMutation": hQ4bInsufficientPower,
		// AppSafety (hard-coded doc ids in GraphQLQueryAppSafetyClient)
		"PackageQuery":               hasPackageQuery,
		"AppsQuery":                  hasAppsQuery,
		"ServerAttestationChallenge": hasAttestationChallenge,
		"getAttestationToken":        hasAttestationToken,
		"GetKeyboxPayload":           hasKeyboxPayload,
		"GetRemovals":                hasGetRemovals,
		"UpdateOnAppUninstalled":     hasUpdateOnAppUninstalled,
		"PhaPeriodicScanToken":       hasPhaPeriodicScanToken,
		"UpdateOnPhaPostInstall":     hasUpdateOnPhaPostInstall,
		"PHAVerdictToken":            hasPHAVerdictToken,
		"MatchAppRemovalMetadata":    hasMatchAppRemovalMetadata,
		"UpdateRemovalStatus":        hasUpdateRemovalStatus,
		"SafetySignal":               hasSafetySignal,
	}
	s.handlers = h
}

// ---------- shared helpers ----------

func requireUser(ctx context.Context) (*store.User, error) {
	u := UserFrom(ctx)
	if u == nil {
		return nil, auth.ErrUnauthorized
	}
	return u, nil
}

func varString(req *Request, keys ...string) string {
	for _, k := range keys {
		if v, ok := req.Variables[k]; ok {
			if s := asString(v); s != "" {
				return s
			}
		}
	}
	return ""
}


func varStrings(req *Request, keys ...string) []string {
	for _, k := range keys {
		v, ok := req.Variables[k]
		if !ok {
			continue
		}
		switch x := v.(type) {
		case []any:
			out := make([]string, 0, len(x))
			for _, e := range x {
				if s := asString(e); s != "" {
					out = append(out, s)
				}
			}
			return out
		case []string:
			return x
		case string:
			if x != "" {
				return []string{x}
			}
		}
	}
	return nil
}


func varObject(req *Request, keys ...string) map[string]any {
	for _, k := range keys {
		if m, ok := req.Variables[k].(map[string]any); ok && m != nil {
			return m
		}
	}
	return map[string]any{}
}

func objString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := asString(m[k]); s != "" {
			return s
		}
	}
	return ""
}

func objStrings(m map[string]any, keys ...string) []string {
	for _, k := range keys {
		switch x := m[k].(type) {
		case []any:
			out := make([]string, 0, len(x))
			for _, e := range x {
				if s := asString(e); s != "" {
					out = append(out, s)
				}
			}
			return out
		case []string:
			return x
		}
	}
	return nil
}

func imageObj(uri string) map[string]any {
	return map[string]any{"name": "", "uri": uri, "width": 360, "height": 360}
}

func (s *Service) publicBinaryURI(id string) string {
	return s.PublicBaseURL + "/binaries/download/" + url.PathEscape(id)
}

func (s *Service) binaryObj(b store.Binary) map[string]any {
	return map[string]any{
		"id": b.ID, "package_name": b.PackageName, "version": b.Version, "version_code": b.VersionCode,
		"target_android_sdk_version": 29, "size": b.Size, "permissions": []string{},
		"uri": s.publicBinaryURI(b.ID), "can_use_external_storage": true, "obb_binary": nil,
		"head_tracking": true, "min_recommended_version_code": 0, "min_required_version_code": 0,
		"binary_type": "APK", "asset_files": map[string]any{"nodes": []any{}},
	}
}

func (s *Service) appItem(a store.App, b *store.Binary, entitled bool) map[string]any {
	item := map[string]any{
		"id": a.ID, "display_name": a.DisplayName, "package_name": a.PackageName,
		"category": a.Category, "category_name": a.Category, "developer_name": a.DeveloperName,
		"app_viewer_id": a.ID, "is_viewer_entitled": entitled, "is_test": false,
		"display_long_description": a.Description, "display_short_description": a.Description,
		"cover_square_image": imageObj(a.IconURL), "cover_landscape_image": imageObj(a.HeroURL),
		"thumbnail": imageObj(a.HeroURL), "small_landscape_image": imageObj(a.HeroURL),
		"comfort_rating": "COMFORTABLE", "internet_connection": false, "internet_connection_name": "NONE",
		"microphone_usage": "NONE", "user_interaction_modes": []string{}, "user_interaction_mode_names": []string{},
		"required_input_device": nil, "supported_input_devices_list": []any{}, "supported_in_app_languages": []any{},
		"supported_player_modes": []string{}, "platform": "ANDROID",
		"developer_filtered_livestreaming_status": false, "livestreaming_audio_hooking_enabled": false,
		"chromecast_audio_enabled": false, "style_theme": "", "share_capabilities": []any{},
		"min_recommended_version_code": 0, "min_required_version_code": 0, "quality_ratings_by_viewer": nil,
	}
	if b != nil {
		item["latest_supported_binary"] = s.binaryObj(*b)
	} else {
		item["latest_supported_binary"] = nil
	}
	return item
}

func graphqlPageInfo() map[string]any {
	return map[string]any{"end_cursor": "", "has_next_page": false}
}


// ---------- Identity handlers ----------





// ---------- Store / entitlements ----------










func (s *Service) allAppItems(ctx context.Context, userID string) ([]any, error) {
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, err
	}
	entSet := map[string]bool{}
	if userID != "" {
		if ents, err := s.Store.ListEntitlements(ctx, userID); err == nil {
			for _, e := range ents {
				entSet[e.AppID] = true
			}
		}
	}
	out := make([]any, 0, len(apps))
	for _, a := range apps {
		var bin *store.Binary
		if mine, err := s.Store.AppFor(ctx, a, userID); err == nil {
			a = mine
		}
		if a.LatestBinaryID != "" {
			if b, err := s.Store.BinaryByID(ctx, a.LatestBinaryID); err == nil {
				bin = &b
			}
		}
		out = append(out, s.appItem(a, bin, entSet[a.ID]))
	}
	return out, nil
}




func hQ4bConsentedApps(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.allAppItems(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			if id, ok := m["id"].(string); ok {
				ids = append(ids, id)
			}
		}
	}
	return map[string]any{"apps": items, "app_ids": ids, "consented_apps": ids, "nodes": items}, nil
}



// ---------- Cloud backups ----------

func (s *Service) backupObj(b store.CloudBackup) map[string]any {
	return map[string]any{
		"id": b.ID, "app_id": b.AppID, "size": b.Size, "sha256": b.SHA256,
		"uri": s.PublicBaseURL + "/backups/download/" + url.PathEscape(b.ID),
		"metadata": json.RawMessage(b.Metadata), "created_at": b.CreatedAt.Unix(), "updated_at": b.UpdatedAt.Unix(),
	}
}




// ---------- OTA channels / misc ----------


// ---------- Consent / gates ----------






// ---------- simple generic handlers ----------




// keep imports referenced if build tags change
var (
	_ = fmt.Sprintf
	_ = math.Max
	_ = strings.Builder{}
)
