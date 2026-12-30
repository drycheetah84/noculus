package graphapi

import (
	"context"
	"time"

	"github.com/quest-private/meta-backend/internal/store"
)

// Q4B / ITAP managed-store ("Maui") handlers.
//
// Shapes below are derived from the generated response-model class hierarchy and
// the parsing code in:
//   - Q4bRemoteAppsFetcher (ManagedApps: xhw_q4b_get_managed_apps.apps.nodes)
//   - ItapGraphQlMethods (ItapDeviceConfigQuery, GetAppInstallStatusQuery,
//     GetDefaultAppsConfigQuery, CompanyApps)
//   - ItapParseUtilsKt (CompanyApps: itap_company.managed_apps.edges[].node)
//   - MauiCommandWithoutArgs (installed_apps entries)
//   - UpdateDefaultAppsCommand (default_apps_config entries: id, is_shown)
//
// Inline-fragment type hashes checked by the stock client:
//   - java "HWMOculusDevice".hashCode() == -1554565315
//   - java "HWMRemoteApp".hashCode()   == 25904253
// hence the explicit __typename fields.

const (
	typenameHWMOculusDevice = "HWMOculusDevice"
	typenameHWMRemoteApp    = "HWMRemoteApp"
	typenameDefaultConfig   = "DefaultAppsConfig"
	typenameManagedApp      = "HWMRemoteApp"
)

func (s *Service) q4bImages(a store.App) map[string]any {
	icon := a.IconURL
	hero := a.HeroURL
	if icon == "" {
		icon = hero
	}
	if hero == "" {
		hero = icon
	}
	return map[string]any{
		"cover_square_image":       imageObj(icon),
		"cover_landscape_image":    imageObj(hero),
		"medium_landscape_image":   imageObj(hero),
		"small_landscape_image":    imageObj(hero),
		"hero_image":               imageObj(hero),
		"thumbnail":                imageObj(icon),
		"icon_image":               imageObj(icon),
		"__typename":               "XHWHWMManagedStoreAppImages",
	}
}

func (s *Service) q4bMainBinary(a store.App, b *store.Binary) map[string]any {
	if b == nil {
		return nil
	}
	uri := s.publicBinaryURI(b.ID)
	return map[string]any{
		"id":                      b.ID,
		"package_name":            a.PackageName,
		"version_name":            b.Version,
		"version_code":            b.VersionCode,
		"last_updated":            b.CreatedAt.Unix(),
		"download_uri":            uri,
		"uri":                     uri,
		"checksum":                b.SHA256,
		"total_download_size":     b.Size,
		"size":                    b.Size,
		"headers":                 []any{},
		"assets_path_by_filename": "",
	}
}

func (s *Service) q4bManagedNode(a store.App, b *store.Binary, entitled bool) map[string]any {
	img := s.q4bImages(a)
	node := map[string]any{
		"__typename":        typenameManagedApp,
		"id":                a.ID,
		"name":              a.DisplayName,
		"package_name":      a.PackageName,
		"origin":            "Q4B_APP_STORE",
		"is_optional":       false,
		"show_user_consent": false,
		"force_retry":       false,
		"update_action":     "NONE",
		"interaction_modes": []any{},
		"is_viewer_entitled": entitled,
		"images":            img,
		"main_binary":       s.q4bMainBinary(a, b),
		"expansion_files":   map[string]any{"nodes": []any{}},
	}
	// Flatten common entitlement fields used by both Q4B and regular store clients.
	for k, v := range s.appItem(a, b, entitled) {
		if _, exists := node[k]; !exists {
			node[k] = v
		}
	}
	if b != nil {
		node["latest_supported_binary"] = s.binaryObj(*b)
	}
	return node
}

func (s *Service) q4bManagedNodes(ctx context.Context, userID string) ([]any, []any, error) {
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, nil, err
	}
	entSet := map[string]bool{}
	if userID != "" {
		if ents, err := s.Store.ListEntitlements(ctx, userID); err == nil {
			for _, e := range ents {
				entSet[e.AppID] = true
			}
		}
	}
	nodes := make([]any, 0, len(apps))
	available := make([]any, 0)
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
		nodes = append(nodes, s.q4bManagedNode(a, bin, entSet[a.ID]))
		if !entSet[a.ID] {
			available = append(available, s.q4bManagedNode(a, bin, false))
		}
	}
	return nodes, available, nil
}

func hQ4bManagedApps(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	nodes, available, err := s.q4bManagedNodes(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"xhw_q4b_get_managed_apps": map[string]any{
			"apps":           map[string]any{"nodes": nodes},
			"available_apps": map[string]any{"nodes": available},
		},
	}, nil
}

func hQ4bManagedAppImages(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, err
	}
	nodes := make([]any, 0, len(apps))
	for _, a := range apps {
		nodes = append(nodes, map[string]any{
			"__typename": typenameManagedApp,
			"id":         a.ID,
			"images":     s.q4bImages(a),
		})
	}
	return map[string]any{
		"xhw_q4b_get_managed_apps": map[string]any{
			"apps": map[string]any{"nodes": nodes},
		},
	}, nil
}

func hQ4bDefaultAppsNuxConfig(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, err
	}
	entries := make([]any, 0, len(apps))
	for _, a := range apps {
		entries = append(entries, map[string]any{
			"__typename":   typenameDefaultConfig,
			"id":           a.ID,
			"is_shown":     true,
			"package_name": a.PackageName,
		})
	}
	cfg := map[string]any{
		"__typename":        "DefaultAppsNuxConfig",
		"default_apps":      entries,
		"managed_default_apps": entries,
		"nodes":             entries,
		"version":           1,
	}
	return map[string]any{
		"default_apps_nux_config": cfg,
		"default_apps_config":     cfg,
	}, nil
}

func (s *Service) defaultAppsConfigEntries(ctx context.Context) ([]any, error) {
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, err
	}
	entries := make([]any, 0, len(apps))
	for _, a := range apps {
		entries = append(entries, map[string]any{
			"__typename":   typenameDefaultConfig,
			"id":           a.ID,
			"is_shown":     true,
			"package_name": a.PackageName,
		})
	}
	return entries, nil
}

func (s *Service) deviceConfig(ctx context.Context) (map[string]any, error) {
	entries, err := s.defaultAppsConfigEntries(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"__typename":          "DeviceConfig",
		"id":                  "private-default-device-config",
		"default_apps_config": entries,
	}, nil
}

func (s *Service) hwmDeviceObject(ctx context.Context) (map[string]any, error) {
	dc, err := s.deviceConfig(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"__typename": typenameHWMOculusDevice,
		"management_info": map[string]any{
			"__typename":    "ManagementInfo",
			"device_config": dc,
		},
	}, nil
}

func hQ4bItapDeviceConfig(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	dev, err := s.hwmDeviceObject(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"itap_company": map[string]any{
			"__typename": "ItapCompany",
			"itap_device": dev,
		},
	}, nil
}

func hQ4bGetDefaultAppsConfig(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	dev, err := s.hwmDeviceObject(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"me": map[string]any{
			"__typename": "Viewer",
			"hwm_device": dev,
		},
	}, nil
}

func hQ4bGetAppInstallStatus(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, err
	}
	installed := make([]any, 0, len(apps))
	for _, a := range apps {
		version := a.Version
		status := "NOT_INSTALLED"
		if a.LatestBinaryID != "" {
			status = "INSTALLED"
		}
		installed = append(installed, map[string]any{
			"__typename":        "InstalledApp",
			"id":                a.ID,
			"package_name":      a.PackageName,
			"installed_version": version,
			"status":            status,
			"error_description": nil,
			"app": map[string]any{
				"__typename":   "App",
				"id":           a.ID,
				"name":         a.DisplayName,
				"package_name": a.PackageName,
			},
		})
	}
	return map[string]any{
		"itap_company": map[string]any{
			"__typename": "ItapCompany",
			"itap_device": map[string]any{
				"__typename":     typenameHWMOculusDevice,
				"installed_apps": installed,
			},
		},
	}, nil
}

func hQ4bCompanyApps(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	apps, err := s.Store.ListApps(ctx, true)
	if err != nil {
		return nil, err
	}
	edges := make([]any, 0, len(apps))
	for _, a := range apps {
		node := map[string]any{
			"__typename":   typenameHWMRemoteApp,
			"id":           a.ID,
			"name":         a.DisplayName,
			"package_name": a.PackageName,
		}
		if a.LatestBinaryID != "" {
			node["application_binary"] = map[string]any{
				"__typename":   "XHWHWMManagedStoreApp",
				"id":           a.LatestBinaryID,
				"package_name": a.PackageName,
				"version_name": a.Version,
				"version_code": a.VersionCode,
			}
		}
		edges = append(edges, map[string]any{"node": node, "cursor": ""})
	}
	return map[string]any{
		"itap_company": map[string]any{
			"__typename": "ItapCompany",
			"managed_apps": map[string]any{
				"edges":     edges,
				"page_info": graphqlPageInfo(),
			},
		},
	}, nil
}

func (s *Service) itapMutationResponse(ctx context.Context, root string, req *Request) map[string]any {
	input := varObject(req, "input")
	appID := objString(input, "remote_app_id")
	pkg := objString(input, "app_package_name")
	name := objString(input, "app_name")
	binID := ""
	if appID != "" {
		if a, err := s.Store.AppByID(ctx, appID); err == nil {
			binID = a.LatestBinaryID
			if pkg == "" {
				pkg = a.PackageName
			}
			if name == "" {
				name = a.DisplayName
			}
		}
	}
	binObj := map[string]any{
		"__typename":   "XHWHWMManagedStoreApp",
		"id":           binID,
		"package_name": pkg,
	}
	remote := map[string]any{
		"__typename":         typenameHWMRemoteApp,
		"id":                 appID,
		"name":               name,
		"package_name":       pkg,
		"application_binary": binObj,
	}
	return map[string]any{
		root: map[string]any{
			"__typename": "LibraryApp",
			"remote_app": remote,
			"success":    true,
		},
	}
}

func hQ4bCreateItapApp(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	return s.itapMutationResponse(ctx, "create_library_app", req), nil
}

func hQ4bUpdateItapApp(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	return s.itapMutationResponse(ctx, "update_library_app", req), nil
}

func hQ4bAssignOptionalApp(ctx context.Context, s *Service, req *Request) (any, error) {
	u, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	input := varObject(req, "input")
	ids := objStrings(input, "managed_app_ids", "app_ids")
	for _, appID := range ids {
		if _, err := s.Store.AppByID(ctx, appID); err != nil {
			continue
		}
		_ = s.Store.GrantEntitlement(ctx, u.ID, appID, "q4b_assign_optional")
	}
	nodes, _, err := s.q4bManagedNodes(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"xhw_q4b_assign_managed_app": map[string]any{
			"__typename":     "XhwQ4bAssignManagedApp",
			"available_apps": map[string]any{"nodes": nodes},
		},
	}, nil
}

// --- ACS / WPS / battery notifications (OCMS ancillary operations) ---

func hQ4bOculusACSConfig(ctx context.Context, s *Service, req *Request) (any, error) {
	cfg := map[string]any{
		"__typename":       "AcsConfig",
		"enabled":          false,
		"acs_enabled":      false,
		"issuer":           "",
		"audience":         "",
		"nonce_ttl_seconds": 0,
	}
	return map[string]any{"acs_config": cfg, "acs_configs": []any{cfg}}, nil
}

func hQ4bOculusACSIssue(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{
		"oculus_acs_issue": map[string]any{
			"__typename": "OculusAcsIssue",
			"evaluation": map[string]any{
				"__typename": "Evaluation",
				"is_valid":   false,
				"verdict":    "UNKNOWN",
			},
			"proof": map[string]any{
				"__typename": "Proof",
				"challenge":  "",
				"signature":  "",
			},
		},
	}, nil
}

func hQ4bWPSAnonymous(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{
		"wps_anonymous_local_index": map[string]any{
			"__typename":      "WpsAnonymousLocalIndex",
			"device_location": map[string]any{"__typename": "DeviceLocation", "latitude": nil, "longitude": nil, "accuracy": nil},
		},
	}, nil
}

func hQ4bLowBatteryNotification(ctx context.Context, s *Service, req *Request) (any, error) {
	viewer := map[string]any{"__typename": "Viewer", "user": map[string]any{"__typename": "User", "id": ""}}
	if u := UserFrom(ctx); u != nil {
		viewer["id"] = u.OculusID
		viewer["user"] = map[string]any{"__typename": "User", "id": u.OculusID}
	}
	return map[string]any{
		"low_battery_notification": map[string]any{"__typename": "LowBatteryNotification", "viewer": viewer},
	}, nil
}

func hQ4bInsufficientPower(ctx context.Context, s *Service, req *Request) (any, error) {
	return map[string]any{
		"xoc_insufficient_negotiated_power_notification": map[string]any{
			"__typename": "XocInsufficientNegotiatedPowerNotification",
			"success":    true,
		},
	}, nil
}

var _ = time.Now
