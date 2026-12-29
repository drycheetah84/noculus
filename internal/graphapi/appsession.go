package graphapi

import (
	"context"
	_ "embed"
	"errors"
	"strings"

	"github.com/quest-private/meta-backend/internal/auth"
	"github.com/quest-private/meta-backend/internal/store"
)

// systemPackages are Meta's packages preinstalled by firmware
// 53145330037100520. Android refuses to install a differently signed package
// under those names, so a token requested for one goes to the system itself.
//
//go:embed system_packages.txt
var systemPackageList string

var systemPackages = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range strings.Fields(systemPackageList) {
		m[p] = true
	}
	return m
}()

// IssueAppSession signs an application in as the token's user. System apps
// (gallery upload, backup, settings) act for the user; any other app gets a
// delegated token that only reaches what the Platform SDK offers.
func (s *Service) IssueAppSession(ctx context.Context, appID, pkg string, deviceScoped bool) (token, kind string, err error) {
	p := PrincipalFrom(ctx)
	if p == nil || p.User == nil || p.Delegated() {
		return "", "", auth.ErrUnauthorized
	}
	id, err := s.AppIdentity(ctx, appID, pkg)
	if err != nil {
		return "", "", err
	}
	device := ""
	if deviceScoped {
		device = p.DeviceID
	}
	switch system := systemPackages[pkg]; {
	case system && deviceScoped:
		kind = "device_scoped"
	case system:
		kind = "system_app"
	case deviceScoped:
		kind = "app_device"
	default:
		kind = "app"
	}
	token, err = s.Auth.IssueAppToken(ctx, p.User.ID, device, kind, id, 0)
	return token, kind, err
}

// AppIdentity maps what a client calls its app to this catalog, "" if absent.
// A named package wins: the id may be Meta's own.
func (s *Service) AppIdentity(ctx context.Context, appID, pkg string) (string, error) {
	a, err := store.App{}, store.ErrNotFound
	if pkg != "" {
		a, err = s.Store.AppByPackage(ctx, pkg)
	}
	if errors.Is(err, store.ErrNotFound) && appID != "" {
		a, err = s.Store.AppByID(ctx, appID)
	}
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	return a.ID, err
}
