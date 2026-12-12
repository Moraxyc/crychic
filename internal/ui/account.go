// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// accountState is where the account is managed, which every group of the
// Account settings tab depends on: servers with the OAuth 2.0 API manage it
// on their account page, others through the client-server API.
type accountState struct {
	// via is nil until checked; read it through App.accountVia, which drops
	// what was checked for another account.
	via     *core.Signal[*accountManagedVia]
	loading *core.Signal[bool]
	err     *core.Signal[string]
}

// accountManagedVia is where this account is managed. A nil mgmt means the
// client-server API; otherwise the account management page.
type accountManagedVia struct {
	userID id.UserID
	mgmt   *matrix.AccountManagement
}

// clientServer reports whether Crychic manages the account itself.
func (v *accountManagedVia) clientServer() bool {
	return v != nil && v.mgmt == nil
}

func newAccountState(cx *core.Scope) accountState {
	return accountState{
		via:     core.NewSignal[*accountManagedVia](cx, nil),
		loading: core.NewSignal(cx, false),
		err:     core.NewSignal(cx, ""),
	}
}

func (a *App) ownUserID() id.UserID {
	var userID id.UserID
	a.store.WithRLock(func(st *state.Store) { userID = st.Account.UserID })
	return userID
}

// accountVia returns where the signed-in account is managed, or nil until
// that has been checked.
func (a *App) accountVia() *accountManagedVia {
	_ = a.rev.Get()
	via := a.account.via.Get()
	if via == nil || via.userID != a.ownUserID() {
		return nil
	}
	return via
}

// refreshAccount checks where the account is managed.
func (a *App) refreshAccount(cx *core.Scope) {
	acc := a.account
	if acc.loading.GetUntracked() {
		return
	}
	userID := a.ownUserID()
	acc.loading.Set(true)
	acc.err.Set("")
	go func() {
		mgmt, err := a.accountManagement(context.Background())
		cx.Post(func() {
			acc.loading.Set(false)
			if err != nil {
				acc.err.Set(formatMatrixError(locales.For(cx), err))
				return
			}
			acc.via.Set(&accountManagedVia{userID: userID, mgmt: mgmt})
		})
	}()
}
