// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
)

// accountPage lists what can be done with the account itself. Each group
// decides on its own whether it applies, from where the account is managed
// and what the server allows.
func (s *settingsState) accountPage(cx *core.Scope) core.Node {
	a := s.app
	acc := a.account
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			core.Show{
				When: func() bool { return acc.loading.Get() && a.accountVia() == nil },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter},
						Children: []core.Node{
							nsui.Spinner{Size: 22, LineWidth: 2.5, Tint: func() core.Color { return a.palette().Blue }},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return acc.err.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: acc.err.Get,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Red}
						},
					}
				},
			},
			a.accountPageGroup(cx),
			a.passwordGroup(cx),
		},
	}
}
