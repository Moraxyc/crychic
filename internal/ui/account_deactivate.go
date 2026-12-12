// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

func (a *App) deactivateAccount(ctx context.Context, erase bool, auth *matrix.UIAuth) error {
	if a.deactivateAccountFn != nil {
		return a.deactivateAccountFn(ctx, erase, auth)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	return a.matrix.DeactivateAccount(ctx, erase, auth)
}

// deactivateGroup is the Account tab's row that opens the deactivation
// dialog, for accounts Crychic manages. Servers with an account page offer
// deactivation there instead.
func (a *App) deactivateGroup(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.accountVia().clientServer() },
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx, nil, nil,
				withTestID(a.adwActionRowFunc(cx,
					func() string { return locales.AccountDeactivate(cx) },
					func() string { return locales.AccountDeactivateDesc(cx) },
					a.adwChevronIcon(), func() { a.deactivateOpen.Set(true) }), "account-deactivate"))
		},
	}
}

// deactivateDialog closes the account for good after the user confirms,
// asking for the password or a browser step when the server wants it.
func (a *App) deactivateDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	erase := core.NewSignal(cx, false)
	uia := newUIAPrompt(cx)

	// Servers may keep the request from the first attempt for the whole
	// authentication session, so a changed request starts a new one.
	cx.Effect(func() {
		_ = erase.Get()
		cx.Untrack(uia.reset)
	})

	reset := func() {
		errText.Set("")
		erase.Set(false)
		uia.reset()
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.deactivateOpen.Set(false)
		reset()
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		auth, ok := uia.auth()
		if !ok {
			return
		}
		eraseData := erase.Get()
		busy.Set(true)
		errText.Set("")
		go func() {
			err := a.deactivateAccount(context.Background(), eraseData, auth)
			cx.Post(func() {
				busy.Set(false)
				switch {
				case uia.handle(cx, err, errText):
				case err != nil:
					errText.Set(formatMatrixError(locales.For(cx), err))
				default:
					a.deactivateOpen.Set(false)
					reset()
					a.settingsOpen.Set(false)
					a.showToast(locales.AccountDeactivated(cx))
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.deactivateOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.AccountDeactivate(cx) },
		Width:     400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.AccountDeactivateWarning(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext1}
						},
					},
					a.adwBoxedList(cx,
						a.adwSwitchRowFunc(cx,
							func() string { return locales.AccountDeactivateErase(cx) },
							func() string { return locales.AccountDeactivateEraseDesc(cx) },
							erase.Get, busy.Get, erase.Set),
					),
					a.uiaPromptView(cx, uia, func() string { return locales.AccountCurrentPassword(cx) }, confirm),
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButton(cx, func() string {
				switch {
				case busy.Get():
					return locales.AccountDeactivating(cx)
				case uia.usesBrowser():
					return locales.CommonContinue(cx)
				default:
					return locales.AccountDeactivateConfirm(cx)
				}
			}, adwButtonDestructive, confirm), "account-deactivate-confirm"),
		},
	})
}
