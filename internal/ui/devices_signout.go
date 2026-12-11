// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

// deviceSignOutDialog confirms signing devices out through the client-server
// API, asking for the password or a browser step when the server wants one.
func (a *App) deviceSignOutDialog(cx *core.Scope) core.Node {
	d := a.ownDevices
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	uia := a.newUIAPrompt(cx)

	reset := func() {
		errText.Set("")
		uia.reset()
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		d.signOut.Set(nil)
		reset()
	}
	confirm := func() {
		deviceIDs := d.signOutIDs()
		if busy.Get() || len(deviceIDs) == 0 {
			return
		}
		auth, ok := uia.answer()
		if !ok {
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			err := a.deleteOwnDevices(context.Background(), deviceIDs, auth)
			cx.Post(func() {
				busy.Set(false)
				if handled, msg := uia.handle(cx, err); handled {
					errText.Set(msg)
					return
				}
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				d.signOut.Set(nil)
				reset()
				if d.detailsID.GetUntracked() != "" {
					d.detailsID.Set("")
				}
				a.showToast(locales.DeviceSignedOut(cx, len(deviceIDs)))
				a.refreshOwnDevices(cx)
			})
		}()
	}

	prompt := func() string {
		deviceIDs := d.signOutIDs()
		if len(deviceIDs) == 1 {
			if dev, ok := d.ownDevice(deviceIDs[0]); ok {
				return locales.DeviceSignOutConfirmOne(cx, dev.DisplayName)
			}
		}
		return locales.DeviceSignOutConfirmMany(cx, len(deviceIDs))
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return len(d.signOutIDs()) > 0 },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.DeviceSignOutTitle(cx) },
		Width:     400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: prompt,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, Color: a.palette().Text}
						},
					},
					uia.view(cx, confirm),
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButton(cx, func() string {
				switch {
				case busy.Get():
					return locales.DeviceSigningOut(cx)
				case uia.useBrowser():
					return locales.DeviceSignOutContinue(cx)
				default:
					return locales.DeviceSignOut(cx)
				}
			}, adwButtonDestructive, confirm), "device-sign-out-confirm"),
		},
	})
}
