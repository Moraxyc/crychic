// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/url"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/oauth"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// accountPageMgmt returns where the server manages the account when it does
// so on its own page (MSC4191), or nil when Crychic manages it.
func (a *App) accountPageMgmt() *matrix.AccountManagement {
	if via := a.accountVia(); via != nil {
		return via.mgmt
	}
	return nil
}

// accountPageGroup links to the server's account page, where servers that
// sign in through the browser change the password, email addresses and phone
// numbers and deactivate the account. A server that names no page leaves
// nothing to open, which the tab says instead of staying empty.
func (a *App) accountPageGroup(cx *core.Scope) core.Node {
	open := func(action oauth.AccountManagementAction) {
		if mgmt := a.accountPageMgmt(); mgmt != nil {
			if u := mgmt.URL(action, nil); u != "" {
				cx.OpenURL(u, nil)
			}
		}
	}
	return core.View{
		Children: []core.Node{
			core.Show{
				When: func() bool {
					mgmt := a.accountPageMgmt()
					return mgmt != nil && mgmt.URI == ""
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwStatusPageFunc(cx, lucide.UserCog,
						func() string { return locales.AccountManagedByServer(cx) },
						func() string { return locales.AccountManagedByServerDesc(cx) })
				},
			},
			core.Show{
				When: func() bool {
					mgmt := a.accountPageMgmt()
					return mgmt != nil && mgmt.URI != ""
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwPreferencesGroupFunc(cx, nil, nil,
						withTestID(a.adwMonoActionRowFunc(cx,
							func() string { return locales.SettingsServerManageAccount(cx) },
							func() string {
								if mgmt := a.accountPageMgmt(); mgmt != nil {
									if u, err := url.Parse(mgmt.URI); err == nil && u.Host != "" {
										return u.Host
									}
									return mgmt.URI
								}
								return ""
							},
							a.adwExternalLinkIcon(),
							func() { open(oauth.AccountManagementActionProfile) }), "account-manage"),
						core.Show{
							When: func() bool {
								mgmt := a.accountPageMgmt()
								return mgmt != nil && mgmt.Supports(oauth.AccountManagementActionAccountDeactivate)
							},
							Then: func(cx *core.Scope) core.Node {
								return withTestID(a.adwActionRowFunc(cx,
									func() string { return locales.AccountDeactivate(cx) }, nil,
									a.adwExternalLinkIcon(),
									func() { open(oauth.AccountManagementActionAccountDeactivate) }), "account-deactivate-page")
							},
						})
				},
			},
		},
	}
}
