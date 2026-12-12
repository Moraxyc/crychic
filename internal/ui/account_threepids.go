// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// threePIDBackend is the server side of the email and phone groups.
// *matrix.Service implements it; tests replace it.
type threePIDBackend interface {
	ThreePIDs(ctx context.Context) ([]matrix.ThreePID, error)
	RequestEmailValidation(ctx context.Context, email string) (*matrix.ThreePIDValidation, error)
	RequestPhoneValidation(ctx context.Context, phone string) (*matrix.ThreePIDValidation, error)
	SubmitPhoneCode(ctx context.Context, v *matrix.ThreePIDValidation, code string) error
	AddThreePID(ctx context.Context, v *matrix.ThreePIDValidation, auth *matrix.UIAuth) error
	DeleteThreePID(ctx context.Context, p matrix.ThreePID) error
}

func (a *App) threePIDBackend() threePIDBackend {
	if a.threePIDAPI != nil {
		return a.threePIDAPI
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix
}

// threePIDState is the account's email addresses and phone numbers and the
// dialogs that change them.
type threePIDState struct {
	// list is nil until loaded; read it through App.threePIDs, which drops a
	// list loaded for another account.
	list    *core.Signal[*threePIDList]
	loading *core.Signal[bool]
	err     *core.Signal[string]
	// adding is the kind of address the add dialog is for, or "" when closed.
	adding *core.Signal[matrix.ThreePIDMedium]
	// removing is the address the remove dialog confirms, or nil.
	removing *core.Signal[*matrix.ThreePID]
}

type threePIDList struct {
	userID id.UserID
	items  []matrix.ThreePID
}

func newThreePIDState(cx *core.Scope) threePIDState {
	return threePIDState{
		list:     core.NewSignal[*threePIDList](cx, nil),
		loading:  core.NewSignal(cx, false),
		err:      core.NewSignal(cx, ""),
		adding:   core.NewSignal[matrix.ThreePIDMedium](cx, ""),
		removing: core.NewSignal[*matrix.ThreePID](cx, nil),
	}
}

// threePIDs returns the signed-in account's addresses, or nil until loaded.
func (a *App) threePIDs() []matrix.ThreePID {
	_ = a.rev.Get()
	l := a.threePID.list.Get()
	if l == nil || l.userID != a.ownUserID() {
		return nil
	}
	return l.items
}

func (a *App) threePIDsLoaded() bool {
	_ = a.rev.Get()
	l := a.threePID.list.Get()
	return l != nil && l.userID == a.ownUserID()
}

func (a *App) refreshThreePIDs(cx *core.Scope) {
	st := a.threePID
	backend := a.threePIDBackend()
	if st.loading.GetUntracked() || backend == nil {
		return
	}
	userID := a.ownUserID()
	st.loading.Set(true)
	st.err.Set("")
	go func() {
		items, err := backend.ThreePIDs(context.Background())
		cx.Post(func() {
			st.loading.Set(false)
			if err != nil {
				st.err.Set(formatMatrixError(locales.For(cx), err))
				return
			}
			st.list.Set(&threePIDList{userID: userID, items: items})
		})
	}()
}

// canChangeThreePIDs reports whether addresses can be added and removed:
// Crychic must manage the account and the server must allow changes.
func (a *App) canChangeThreePIDs() bool {
	_ = a.rev.Get()
	return a.accountVia().clientServer() && a.serverCapabilities().CanChangeThreePIDs
}

// threePIDDisplay is an address as the user would write it.
func threePIDDisplay(p matrix.ThreePID) string {
	if p.Medium == matrix.ThreePIDPhone && !strings.HasPrefix(p.Address, "+") {
		return "+" + p.Address
	}
	return p.Address
}

// threePIDGroups lists the account's email addresses and phone numbers. A
// server that does not allow changes still shows the addresses it has.
func (a *App) threePIDGroups(cx *core.Scope) core.Node {
	cx.Effect(func() {
		if a.accountVia().clientServer() && !a.threePIDsLoaded() {
			cx.Untrack(func() { a.refreshThreePIDs(cx) })
		}
	})
	return core.View{
		Style: core.Style{Gap: 18},
		Children: []core.Node{
			a.threePIDGroup(cx, matrix.ThreePIDEmail),
			a.threePIDGroup(cx, matrix.ThreePIDPhone),
			core.Show{
				When: func() bool { return a.accountVia().clientServer() && a.threePID.err.Get() != "" },
				Then: func(cx *core.Scope) core.Node { return a.inlineError(a.threePID.err) },
			},
		},
	}
}

func (a *App) threePIDGroup(cx *core.Scope, medium matrix.ThreePIDMedium) core.Node {
	title, addLabel, testID := locales.AccountGroupEmail, locales.AccountAddEmail, "account-add-email"
	if medium == matrix.ThreePIDPhone {
		title, addLabel, testID = locales.AccountGroupPhone, locales.AccountAddPhone, "account-add-phone"
	}
	items := func() []matrix.ThreePID {
		var out []matrix.ThreePID
		for _, p := range a.threePIDs() {
			if p.Medium == medium {
				out = append(out, p)
			}
		}
		return out
	}
	return core.Show{
		When: func() bool {
			return a.threePIDsLoaded() && a.accountVia().clientServer() && (a.canChangeThreePIDs() || len(items()) > 0)
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				list := items()
				canChange := a.canChangeThreePIDs()
				rows := make([]core.Node, 0, len(list)+1)
				for _, p := range list {
					rows = append(rows, a.threePIDRow(cx, p, canChange))
				}
				if canChange {
					rows = append(rows, withTestID(a.adwActionRowFunc(cx, func() string { return addLabel(cx) }, nil,
						a.adwChevronIcon(), func() { a.threePID.adding.Set(medium) }), testID))
				}
				return a.adwPreferencesGroupFunc(cx, func() string { return title(cx) }, nil, rows...)
			})
		},
	}
}

func (a *App) threePIDRow(cx *core.Scope, p matrix.ThreePID, canRemove bool) core.Node {
	var remove core.Node
	if canRemove {
		label := locales.AccountRemoveEmail
		if p.Medium == matrix.ThreePIDPhone {
			label = locales.AccountRemovePhone
		}
		remove = withTestID(a.adwIconButtonFunc(cx, lucide.Trash, func() string { return label(cx) }, nil, func() {
			a.threePID.removing.Set(&p)
		}), "account-remove-"+p.Address)
	}
	return a.adwActionRowFunc(cx, func() string { return threePIDDisplay(p) }, nil, remove, nil)
}
