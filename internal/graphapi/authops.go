package graphapi

import (
	"context"
	"errors"

	"github.com/quest-private/meta-backend/internal/auth"
)

// AuthOperations are the hard-coded doc ids used by Horizon's account-control
// layer (com.oculus.auth.control.net.OcMethodsKt / MtMethodsKt and
// com.oculus.auth.api.AuthMethods in Horizon.apk, firmware 53145330037100520).
// They are sent as POST /graphql?doc_id=<id> with a form field
// variables={"data":{...}} (or {"input":{...}}) and an Authorization header.
var AuthOperations = []OpMeta{
	{Name: "OcPingSession", ClientDocID: "5475470739195385", Schema: "oculus", SourceApps: []string{"Horizon"}},
	{Name: "OcUplevelProfileTokenToFrlToken", ClientDocID: "7425457234211071", Schema: "oculus", SourceApps: []string{"Horizon"}},
	{Name: "OcGetAppId", ClientDocID: "5770661926333638", Schema: "oculus", SourceApps: []string{"Horizon"}},
	{Name: "MtCreateProfileToken", ClientDocID: "6404102409618114", Schema: "oculus", SourceApps: []string{"Horizon"}},
	{Name: "SetDeviceOwner", ClientDocID: "8761145840604822", Schema: "oculus", SourceApps: []string{"Horizon"}},
}

// privateAppID is the application id reported for the private Horizon
// client. Catalog apps have their own ids; this one only needs to be non-empty.
const privateAppID = "1"

func requirePrincipalUser(ctx context.Context) (*auth.Principal, error) {
	p := PrincipalFrom(ctx)
	if p == nil || p.User == nil {
		return nil, auth.ErrUnauthorized
	}
	return p, nil
}

// hOcPingSession: variables data{is_primary_user, version_name, device_serial}.
// Response xoc_ping_session{was_session_terminated}.
func hOcPingSession(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requirePrincipalUser(ctx); err != nil {
		return nil, err
	}
	return map[string]any{"xoc_ping_session": map[string]any{"was_session_terminated": false}}, nil
}

func (s *Service) issue(ctx context.Context, p *auth.Principal, kind string) (string, error) {
	if s.Auth == nil {
		return "", errors.New("auth service unavailable")
	}
	// A device token only stands in for its owner when reading; it must not be
	// exchangeable for a transferable user token.
	if p.Kind == "device" {
		return "", auth.ErrUnauthorized
	}
	return s.Auth.IssueUserToken(ctx, p.User.ID, p.DeviceID, kind, 0)
}

// hOcUplevelToken: response
// xoc_uplevel_profile_token_to_frl_token{frl_account_id, frl_token, frl_user_id};
// the client rejects an empty frl_token.
func hOcUplevelToken(ctx context.Context, s *Service, req *Request) (any, error) {
	p, err := requirePrincipalUser(ctx)
	if err != nil {
		return nil, err
	}
	token, err := s.issue(ctx, p, "frl")
	if err != nil {
		return nil, err
	}
	return map[string]any{"xoc_uplevel_profile_token_to_frl_token": map[string]any{
		"frl_account_id": p.User.OculusID, "frl_token": token, "frl_user_id": p.User.OculusID,
	}}, nil
}

// hOcGetAppId: response viewer{app_id}; the client rejects an empty app_id.
func hOcGetAppId(ctx context.Context, s *Service, req *Request) (any, error) {
	if _, err := requirePrincipalUser(ctx); err != nil {
		return nil, err
	}
	return map[string]any{"viewer": map[string]any{"app_id": privateAppID}}, nil
}

// hMtCreateProfileToken: variables data{profile_id, app_id}. Response
// xfr_create_profile_token{profile_tokens:[{access_token}]}; the client
// requires exactly one entry with a non-empty access_token.
func hMtCreateProfileToken(ctx context.Context, s *Service, req *Request) (any, error) {
	p, err := requirePrincipalUser(ctx)
	if err != nil {
		return nil, err
	}
	token, err := s.issue(ctx, p, "profile")
	if err != nil {
		return nil, err
	}
	return map[string]any{"xfr_create_profile_token": map[string]any{
		"profile_tokens": []any{map[string]any{"access_token": token}},
	}}, nil
}

// hSetDeviceOwner: the client ignores the body (Callback<Void>). Ownership is
// recorded when the caller's token is bound to a device.
func hSetDeviceOwner(ctx context.Context, s *Service, req *Request) (any, error) {
	p, err := requirePrincipalUser(ctx)
	if err != nil {
		return nil, err
	}
	if p.DeviceID != "" && s.Store != nil {
		if err := s.Store.BindDeviceUser(ctx, p.DeviceID, p.User.ID); err != nil {
			return nil, err
		}
	}
	return map[string]any{"set_device_owner": map[string]any{"user": map[string]any{"id": p.User.OculusID}}}, nil
}
