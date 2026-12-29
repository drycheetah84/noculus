package graphapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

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
		"UserAccountQuery":                              hUserAccountQuery,
		"CapabilitiesQuery":                             hCapabilitiesQuery,
		"UserAccountCapabilitesQuery":                   hCapabilitiesQuery,
		"UserAccountApplicationGroupingCapabilitesQuery": hCapabilitiesQuery,
		"FetchHorizonProfileIdentitySyncedQuery":        hUserAccountQuery,
		"IsSalsaQuery":                                  hIsSalsaQuery,
		// OCMS store / entitlements / library
		"ActiveEntitlements":          hActiveEntitlements,
		"ActivePcEntitlements":        hActiveEntitlements,
		"ExpiredEntitlements":         hEmptyEntitlements,
		"AppStoreItems":               hAppStoreItems,
		"AppsForPackageNames":         hAppsForPackageNames,
		"AppBinaryCombinedQuery":      hAppBinaryCombined,
		"AssetFilesListQuery":         hAssetFilesList,
		"AssetListAndBinaryIdQuery":   hAssetListAndBinaryID,
		"BinaryAndShaderAsset":        hAssetFilesList,
		"ShaderAssetFilesWithDate":    hAssetFilesList,
		"DefaultApps":                 hDefaultApps,
		"DefaultAppsList":             hDefaultApps,
		"UpdatedDefaultAppsConfig":    hDefaultAppsConfig,
		"DeviceManifest":              hDeviceManifest,
		"SyncDeviceManifest":          hSuccess,
		"GetUserCloudBackups":         hListCloudBackups,
		"FetchUserCloudBackup":        hFetchCloudBackup,
		"DeleteUserCloudBackup":       hDeleteCloudBackup,
		"RestoreCloudBackupToDevice":  hSuccess,
		"DeleteAssetFile":             hSuccess,
		"ReleaseChannelsQuery":        hReleaseChannels,
		"ReleaseChannelSettingsMutation": hSuccess,
		"GetQ4bConsentedApps":         hQ4bConsentedApps,
		"SetQ4BAppManagementConsent":  hSuccess,
		"GetAppTaxonomy":              hAppTaxonomy,
		"RemoteOperations":            hEmptyListField("remote_operations"),
		"UpdateRemoteOperations":      hSuccess,
		"GetPhotosHubSyncedMedia":     hEmptyListField("media"),
		"SavedHorizonWorlds":          hEmptyListField("horizon_worlds"),
		"SavedWorldsV2":               hEmptyListField("worlds"),
		"HorizonWorld":                hNilObject,
		"HorizonWorldDestination":     hNilObject,
		"AppStoreDurableIAPs":         hEmptyListField("iap_items"),
		"DurableIapEntitlement":       hNilObject,
		"EntitleTestUser":             hSuccess,
		"RevokeTestUserEntitlements":  hSuccess,
		"EntitlementSetHidden":        hSuccess,
		"EntitlementInstallData":      hEmptyListField("install_data"),
		"SupportedAppBinaries":        hSupportedBinaries,
		"BinaryInfo":                  hAppBinaryCombined,
		"UpdateApplicationInstallState": hSuccess,
		"OCGraphQLApplicationUpdateRankings": hEmptyListField("rankings"),
		"UserInstalledAppTimeSpent":   hSuccess,
		"UpdateManagedStoreConfig":    hSuccess,
		// Consent / trust (RLTrustService)
		"CheckBlockingConsentFlowsQuery":                  hConsentEmpty,
		"ConsentPlatformCustomActionQuery":                 hConsentEmpty,
		"ConsentPlatformEventMutation":                     hSuccess,
		"ConsentPlatformFetchConsentHandlersQuery":         hConsentEmpty,
		"ConsentPlatformFetchPromptsQuery":                 hConsentEmpty,
		"ConsentPlatformFlowStatusQuery":                   hConsentEmpty,
		"ConsentPlatformLaunchConsentFlowQuery":            hConsentEmpty,
		"ConsentPlatformNotificationActionMutation":        hSuccess,
		"ConsentPlatformNotificationEventMutation":         hSuccess,
		"ConsentPlatformPostPromptOutcomeMutation":         hSuccess,
		"ConsentPlatformPromptInteractionsServerMutation":  hSuccess,
		"ConsentPlatformTriggerHandlerEventMutation":       hSuccess,
		"ConsentPlatformTriggerHandlerEventQuery":          hConsentEmpty,
		"RLCPConsentMutation":                              hSuccess,
		"RLTSMunchLaunchConsentFlowQuery":                  hConsentEmpty,
		"UpdatedConsentDecisionsQuery":                     hConsentEmpty,
		// Identity/age-gate/integrity gates (permissive defaults)
		"IntegrityResourcesRestrictedLaunchQuery":           hIntegrityPermissive,
		"ProductIntegrityGatingResourcesRestrictedLaunchQuery": hIntegrityPermissive,
		"SocialSuspensionResourcesQuery":                    hIntegrityPermissive,
		"NeutralAgeGateQuery":                               hNeutralAgeGate,
		"SubmitNeutralAgeGateMutation":                      hSuccess,
		"UpdateNeutralAgeGateMutation":                      hSuccess,
		"UpdateDobReconciliationCompletedMutation":          hSuccess,
		"MvanAskForAccessMutation":                          hSuccess,
		"MvanLaunchRestrictionDataQuery":                    hMVANQuery,
		"MvanResourcesRestrictedLaunchQuery":                hMVANQuery,
		"MvanScreenTimeRestrictionLiveQuery":                hMVANQuery,
		"CreateFetaTeenInvitationMutation":                  hSuccess,
		"CreateParcoInvitationMutation":                     hSuccess,
		"CreateParcoScreenTimeBundleMutation":               hSuccess,
		"CreateParcoScreenTimeMutation":                     hSuccess,
		"FamilySendShareToSmartphoneNotification":           hSuccess,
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

func varBool(req *Request, keys ...string) (bool, bool) {
	for _, k := range keys {
		v, ok := req.Variables[k]
		if !ok {
			continue
		}
		switch x := v.(type) {
		case bool:
			return x, true
		case string:
			if b, err := strconv.ParseBool(x); err == nil {
				return b, true
			}
		}
	}
	return false, false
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

func varID(req *Request, keys ...string) string {
	return varString(req, keys...)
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

func edgeList(nodes []any) []any {
	edges := make([]any, 0, len(nodes))
	for _, n := range nodes {
		edges = append(edges, map[string]any{"node": n, "cursor": ""})
	}
	return edges
}

// ---------- Identity handlers ----------

func (s *Service) viewerObject(u *store.User) map[string]any {
	return map[string]any{
		"id": u.OculusID, "oculus_id": u.OculusID, "username": u.Username, "display_name": u.DisplayName,
		"alias": u.Username, "is_active": !u.Disabled, "is_admin": u.IsAdmin, "is_developer": true,
		"profile_photo": imageObj(""), "profile_photo_2": imageObj(""),
		"user": map[string]any{
			"id": u.OculusID, "display_name": u.DisplayName, "username": u.Username, "alias": u.Username,
			"is_active": !u.Disabled, "profile_photo": imageObj(""),
		},
	}
}

func hUserAccountQuery(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	v := s.viewerObject(u)
	return map[string]any{"viewer": v, "me": v, "user": v["user"]}, nil
}

func hCapabilitiesQuery(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	flags, err := s.Store.FeatureFlags(ctx)
	if err != nil {
		return nil, err
	}
	caps := map[string]any{}
	for k, raw := range flags {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			caps[k] = v
		}
	}
	viewer := map[string]any{"id": u.OculusID, "capabilities": caps}
	return map[string]any{"viewer": viewer, "capabilities": caps, "user": viewer}, nil
}

func hIsSalsaQuery(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"viewer": map[string]any{"id": u.OculusID, "is_salsa": false}}, nil
}

// ---------- Store / entitlements ----------

func (s *Service) entitlementEdge(e store.Entitlement) map[string]any {
	item := s.appItem(e.App, e.Binary, true)
	node := map[string]any{
		"id": e.AppID, "item": item, "granted_at": e.GrantedAt.Unix(), "last_used": 0,
		"active": true, "is_active": true, "source": e.Source, "app_id": e.AppID,
		"signed_token": "",
	}
	if e.LastUsedAt != nil {
		node["last_used"] = e.LastUsedAt.Unix()
	}
	// EntitlementFullAttributes fields are flattened onto the same node by the stock client.
	for k, v := range item {
		if _, exists := node[k]; !exists {
			node[k] = v
		}
	}
	return map[string]any{"node": node, "cursor": ""}
}

func hActiveEntitlements(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	ents, err := s.Store.ListEntitlements(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	edges := make([]any, 0, len(ents))
	for _, e := range ents {
		edges = append(edges, s.entitlementEdge(e))
	}
	aae := map[string]any{"edges": edges, "page_info": graphqlPageInfo(), "count": len(edges)}
	return map[string]any{"entitlements": map[string]any{"active_android_entitlements": aae}}, nil
}

func hEmptyEntitlements(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{"entitlements": map[string]any{"active_android_entitlements": map[string]any{"edges": []any{}, "page_info": graphqlPageInfo()}}}, nil
}

func hAppStoreItems(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, err
	}
	entSet := map[string]bool{}
	if ents, err := s.Store.ListEntitlements(ctx, u.ID); err == nil {
		for _, e := range ents {
			entSet[e.AppID] = true
		}
	}
	items := make([]any, 0, len(apps))
	for _, a := range apps {
		var bin *store.Binary
		if a.LatestBinaryID != "" {
			if b, err := s.Store.BinaryByID(ctx, a.LatestBinaryID); err == nil {
				bin = &b
			}
		}
		items = append(items, s.appItem(a, bin, entSet[a.ID]))
	}
	edges := edgeList(items)
	page := map[string]any{"edges": edges, "page_info": graphqlPageInfo()}
	return map[string]any{"app_store_items": page, "store_items": page, "items": items, "applications": items}, nil
}

func hAppsForPackageNames(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	pkgs := varStrings(req, "package_names", "packageNames", "packages", "package_name")
	items := []any{}
	for _, p := range pkgs {
		a, err := s.Store.AppByPackage(ctx, p)
		if err != nil {
			continue
		}
		ent, _ := s.Store.UserHasEntitlement(ctx, u.ID, a.ID)
		var bin *store.Binary
		if a.LatestBinaryID != "" {
			if b, err := s.Store.BinaryByID(ctx, a.LatestBinaryID); err == nil {
				bin = &b
			}
		}
		items = append(items, s.appItem(a, bin, ent))
	}
	return map[string]any{"apps": items, "applications": items, "nodes": items, "package_apps": items}, nil
}

func (s *Service) findAppFromRequest(ctx context.Context, req *Request) (store.App, error) {
	if id := varID(req, "app_id", "appId", "application_id", "id"); id != "" {
		if a, err := s.Store.AppByID(ctx, id); err == nil {
			return a, nil
		}
	}
	if pkg := varString(req, "package_name", "packageName", "package"); pkg != "" {
		return s.Store.AppByPackage(ctx, pkg)
	}
	return store.App{}, store.ErrNotFound
}

func hAppBinaryCombined(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.findAppFromRequest(ctx, req)
	if err != nil {
		return map[string]any{"application": nil, "app": nil}, nil
	}
	ent, _ := s.Store.UserHasEntitlement(ctx, u.ID, a.ID)
	var bin *store.Binary
	if a.LatestBinaryID != "" {
		if b, err := s.Store.BinaryByID(ctx, a.LatestBinaryID); err == nil {
			bin = &b
		}
	}
	item := s.appItem(a, bin, ent)
	return map[string]any{"application": item, "app": item, "node": item, "item": item}, nil
}

func hAssetFilesList(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	a, err := s.findAppFromRequest(ctx, req)
	if err != nil {
		return map[string]any{"asset_files": []any{}, "assets": []any{}}, nil
	}
	_ = s.Store.TouchEntitlement(ctx, u.ID, a.ID)
	var assets []store.AppAsset
	if a.LatestBinaryID != "" {
		assets, _ = s.Store.AssetsByBinary(ctx, a.LatestBinaryID)
	}
	nodes := make([]any, 0, len(assets))
	for _, as := range assets {
		nodes = append(nodes, map[string]any{
			"id": as.ID, "filename": as.Filename, "size": as.Size, "sha256": as.SHA256, "kind": as.Kind,
			"uri": s.PublicBaseURL + "/assets/download/" + url.PathEscape(as.SHA256),
		})
	}
	return map[string]any{"asset_files": nodes, "assets": nodes, "nodes": nodes, "edges": edgeList(nodes)}, nil
}

func hAssetListAndBinaryID(ctx context.Context, s *Service, req *Request) (any, error) {
	return hAssetFilesList(ctx, s, req)
}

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
		if a.LatestBinaryID != "" {
			if b, err := s.Store.BinaryByID(ctx, a.LatestBinaryID); err == nil {
				bin = &b
			}
		}
		out = append(out, s.appItem(a, bin, entSet[a.ID]))
	}
	return out, nil
}

func hDefaultApps(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.allAppItems(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"apps": items, "applications": items, "default_apps": items, "nodes": items, "edges": edgeList(items)}, nil
}

func hDefaultAppsConfig(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.allAppItems(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{"apps": items, "packages": items, "version": 1}
	return map[string]any{"default_apps_config": cfg, "config": cfg, "apps": items}, nil
}

func hDeviceManifest(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	items, err := s.allAppItems(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	m := map[string]any{"version": 1, "apps": items, "packages": items, "updated_at": time.Now().Unix()}
	return map[string]any{"device_manifest": m, "manifest": m, "apps": items}, nil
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

func hAppTaxonomy(ctx context.Context, s *Service, req *Request) (any, error) {
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	cats := []string{}
	for _, a := range apps {
		if !seen[a.Category] {
			seen[a.Category] = true
			cats = append(cats, a.Category)
		}
	}
	return map[string]any{"categories": cats, "taxonomy": cats}, nil
}

func hSupportedBinaries(ctx context.Context, s *Service, req *Request) (any, error) {
	return hAssetFilesList(ctx, s, req)
}

// ---------- Cloud backups ----------

func (s *Service) backupObj(b store.CloudBackup) map[string]any {
	return map[string]any{
		"id": b.ID, "app_id": b.AppID, "size": b.Size, "sha256": b.SHA256,
		"uri": s.PublicBaseURL + "/backups/download/" + url.PathEscape(b.ID),
		"metadata": json.RawMessage(b.Metadata), "created_at": b.CreatedAt.Unix(), "updated_at": b.UpdatedAt.Unix(),
	}
}

func hListCloudBackups(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	bs, err := s.Store.ListBackups(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	nodes := make([]any, 0, len(bs))
	for _, b := range bs {
		nodes = append(nodes, s.backupObj(b))
	}
	conn := map[string]any{"nodes": nodes, "edges": edgeList(nodes), "page_info": graphqlPageInfo()}
	return map[string]any{"backups": nodes, "cloud_backups": conn, "viewer": map[string]any{"cloud_backups": conn}}, nil
}

func hFetchCloudBackup(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	id := varID(req, "backup_id", "backupId", "id")
	if id == "" {
		return map[string]any{"backup": nil, "cloud_backup": nil}, nil
	}
	b, err := s.Store.BackupByID(ctx, u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		return map[string]any{"backup": nil, "cloud_backup": nil}, nil
	}
	if err != nil {
		return nil, err
	}
	obj := s.backupObj(b)
	return map[string]any{"backup": obj, "cloud_backup": obj}, nil
}

func hDeleteCloudBackup(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	id := varID(req, "backup_id", "backupId", "id")
	if id != "" {
		_ = s.Store.DeleteBackup(ctx, u.ID, id)
	}
	return map[string]any{"success": true, "deleted": true}, nil
}

// ---------- OTA channels / misc ----------

func hReleaseChannels(ctx context.Context, s *Service, req *Request) (any, error) {
	chs, err := s.Store.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	nodes := make([]any, 0, len(chs))
	for _, c := range chs {
		nodes = append(nodes, map[string]any{"name": c.Name, "description": c.Description, "id": c.Name})
	}
	return map[string]any{"release_channels": nodes, "release_channels_info": map[string]any{"nodes": nodes, "edges": edgeList(nodes)}, "nodes": nodes}, nil
}

// ---------- Consent / gates ----------

func hConsentEmpty(ctx context.Context, s *Service, req *Request) (any, error) {
	consent := map[string]any{
		"prompts": []any{}, "handlers": []any{}, "flows": []any{}, "decisions": []any{},
		"blocking_consent_flows": []any{}, "has_blocking_flow": false, "status": "NONE",
	}
	return map[string]any{
		"consent_platform": consent,
		"viewer":           map[string]any{"blocking_consent_flows": []any{}, "consent_decisions": []any{}},
		"updated_consent_decisions": []any{},
		"success": true,
	}, nil
}

func hIntegrityPermissive(ctx context.Context, s *Service, req *Request) (any, error) {
	viewer := map[string]any{
		"id": "", "is_restricted": false, "restricted": false,
		"resources": map[string]any{"nodes": []any{}, "edges": []any{}},
		"resources_restricted_launch": map[string]any{"is_restricted": false, "restricted": false, "reason": ""},
		"product_integrity_gating": map[string]any{"is_restricted": false, "restricted": false},
		"social_suspension": map[string]any{"is_suspended": false, "suspended": false},
	}
	if u := UserFrom(ctx); u != nil {
		viewer["id"] = u.OculusID
	}
	return map[string]any{"viewer": viewer, "is_restricted": false, "restricted": false}, nil
}

func hNeutralAgeGate(ctx context.Context, s *Service, req *Request) (any, error) {
	gate := map[string]any{"status": "NOT_REQUIRED", "required": false, "is_required": false}
	return map[string]any{"viewer": map[string]any{"neutral_age_gate": gate, "neutral_age_gate_status": "NOT_REQUIRED"}, "neutral_age_gate": gate}, nil
}

func hMVANQuery(ctx context.Context, s *Service, req *Request) (any, error) {
	viewer := map[string]any{
		"mvan_launch_restrictions": []any{}, "mvan_resources_restricted_launch": []any{},
		"mvan_screen_time_restriction": map[string]any{"is_restricted": false, "restricted": false, "remaining_time": -1},
		"requires_parental_approval": false,
	}
	if u := UserFrom(ctx); u != nil {
		viewer["id"] = u.OculusID
	}
	return map[string]any{"viewer": viewer, "launch_restriction_data": map[string]any{}, "restricted": false}, nil
}

func hParfaitConfig(ctx context.Context, s *Service, req *Request) (any, error) {
	flags, err := s.Store.FeatureFlags(ctx)
	if err != nil {
		return nil, err
	}
	cfg := map[string]any{}
	for k, raw := range flags {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			cfg[k] = v
		}
	}
	return map[string]any{"config": cfg, "parfait_config": cfg, "configs": cfg}, nil
}

// ---------- simple generic handlers ----------

func hSuccess(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{"success": true}, nil
}

func hNilObject(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{"node": nil, "item": nil, "success": true}, nil
}

func hEmptyListField(key string) HandlerFunc {
	return func(ctx context.Context, s *Service, req *Request) (any, error) {
		return map[string]any{key: []any{}, "nodes": []any{}, "edges": []any{}, "success": true}, nil
	}
}

// keep imports referenced if build tags change
var (
	_ = fmt.Sprintf
	_ = math.Max
	_ = strings.Builder{}
)
