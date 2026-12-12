// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

func (a *App) changePassword(ctx context.Context, newPassword string, logoutDevices bool, auth *matrix.UIAuth) error {
	if a.changePasswordFn != nil {
		return a.changePasswordFn(ctx, newPassword, logoutDevices, auth)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	return a.matrix.ChangePassword(ctx, newPassword, logoutDevices, auth)
}

// canChangePassword reports whether the Account tab offers the password
// dialog: the server must let Crychic manage the account and allow changes.
func (a *App) canChangePassword() bool {
	_ = a.rev.Get()
	return a.accountVia().clientServer() && a.serverCapabilities().CanChangePassword
}

// passwordGroup is the Account tab's password row, which opens the dialog.
func (a *App) passwordGroup(cx *core.Scope) core.Node {
	return core.Show{
		When: a.canChangePassword,
		Then: func(cx *core.Scope) core.Node {
			return a.adwPreferencesGroupFunc(cx, func() string { return locales.AccountGroupPassword(cx) }, nil,
				withTestID(a.adwActionRowFunc(cx,
					func() string { return locales.AccountChangePassword(cx) }, nil,
					a.adwChevronIcon(), func() { a.changePasswordOpen.Set(true) }), "account-change-password"))
		},
	}
}

// changePasswordDialog sets a new password, asking for the current one or a
// browser step when the server wants it.
func (a *App) changePasswordDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	newPassword := core.NewSignal(cx, "")
	confirmPassword := core.NewSignal(cx, "")
	logoutDevices := core.NewSignal(cx, true)
	uia := newUIAPrompt(cx)

	// Servers may keep the request from the first attempt for the whole
	// authentication session, so a changed request starts a new one.
	cx.Effect(func() {
		_, _, _ = newPassword.Get(), confirmPassword.Get(), logoutDevices.Get()
		cx.Untrack(uia.reset)
	})

	reset := func() {
		errText.Set("")
		newPassword.Set("")
		confirmPassword.Set("")
		logoutDevices.Set(true)
		uia.reset()
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.changePasswordOpen.Set(false)
		reset()
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		next := newPassword.Get()
		switch {
		case next == "":
			return
		case next != confirmPassword.Get():
			errText.Set(locales.AccountPasswordMismatch(cx))
			return
		}
		auth, ok := uia.auth()
		if !ok {
			return
		}
		logout := logoutDevices.Get()
		busy.Set(true)
		errText.Set("")
		go func() {
			err := a.changePassword(context.Background(), next, logout, auth)
			cx.Post(func() {
				busy.Set(false)
				var weak *matrix.WeakPasswordError
				switch {
				case uia.handle(cx, err, errText):
				case errors.As(err, &weak):
					uia.reset()
					if weak.Reason == "" {
						errText.Set(locales.AccountPasswordWeak(cx))
					} else {
						errText.Set(locales.AccountPasswordWeakReason(cx, weak.Reason))
					}
				case err != nil:
					errText.Set(formatMatrixError(locales.For(cx), err))
				default:
					a.changePasswordOpen.Set(false)
					reset()
					a.showToast(locales.AccountPasswordChanged(cx))
					if logout && a.ownDevices.list.GetUntracked() != nil {
						a.refreshOwnDevices(cx)
					}
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.changePasswordOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.AccountChangePassword(cx) },
		Width:     400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.AccountNewPassword(cx) }, nil, newPassword, true, confirm),
						a.adwEntryRowFunc(cx, func() string { return locales.AccountConfirmPassword(cx) }, nil, confirmPassword, true, confirm),
					),
					a.adwBoxedList(cx,
						a.adwSwitchRowFunc(cx, func() string { return locales.AccountSignOutOtherDevices(cx) }, nil,
							logoutDevices.Get, busy.Get, logoutDevices.Set),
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
					return locales.AccountChangingPassword(cx)
				case uia.usesBrowser():
					return locales.CommonContinue(cx)
				default:
					return locales.AccountChangePassword(cx)
				}
			}, adwButtonSuggested, confirm), "account-change-password-confirm"),
		},
	})
}
