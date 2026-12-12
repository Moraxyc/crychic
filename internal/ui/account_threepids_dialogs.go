// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// addThreePIDDialog adds an email address or phone number in two steps:
// the server sends a link or a code to the address, then the confirmed
// address is added, asking for the password or a browser step when the
// server wants it.
func (a *App) addThreePIDDialog(cx *core.Scope) core.Node {
	st := a.threePID
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	address := core.NewSignal(cx, "")
	code := core.NewSignal(cx, "")
	// validation is the confirmation the server started; nil on the first step.
	validation := core.NewSignal[*matrix.ThreePIDValidation](cx, nil)
	// sentTo is the address the link or code went to.
	sentTo := core.NewSignal(cx, "")
	// codeAccepted keeps a phone code from being sent twice when adding the
	// number then needs authentication.
	codeAccepted := core.NewSignal(cx, false)
	uia := newUIAPrompt(cx)

	phone := func() bool { return st.adding.Get() == matrix.ThreePIDPhone }

	reset := func() {
		errText.Set("")
		address.Set("")
		code.Set("")
		validation.Set(nil)
		sentTo.Set("")
		codeAccepted.Set(false)
		uia.reset()
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		st.adding.Set("")
		reset()
	}
	run := func(work func() error, done func(err error)) {
		busy.Set(true)
		errText.Set("")
		go func() {
			err := work()
			cx.Post(func() {
				busy.Set(false)
				done(err)
			})
		}()
	}

	send := func(backend threePIDBackend) {
		addr := strings.TrimSpace(address.Get())
		if addr == "" {
			return
		}
		isPhone := phone()
		var v *matrix.ThreePIDValidation
		run(func() (err error) {
			if isPhone {
				v, err = backend.RequestPhoneValidation(context.Background(), addr)
			} else {
				v, err = backend.RequestEmailValidation(context.Background(), addr)
			}
			return err
		}, func(err error) {
			if err != nil {
				errText.Set(formatMatrixError(locales.For(cx), err))
				return
			}
			validation.Set(v)
			sentTo.Set(addr)
		})
	}

	add := func(backend threePIDBackend, v *matrix.ThreePIDValidation) {
		auth, ok := uia.auth()
		if !ok {
			return
		}
		isPhone := phone()
		needCode := isPhone && !codeAccepted.Get()
		otp := strings.TrimSpace(code.Get())
		if needCode && otp == "" {
			return
		}
		run(func() error {
			if needCode {
				if err := backend.SubmitPhoneCode(context.Background(), v, otp); err != nil {
					return err
				}
				cx.Post(func() { codeAccepted.Set(true) })
			}
			return backend.AddThreePID(context.Background(), v, auth)
		}, func(err error) {
			switch {
			case uia.handle(cx, err, errText):
			case err != nil:
				errText.Set(formatMatrixError(locales.For(cx), err))
			default:
				st.adding.Set("")
				reset()
				if isPhone {
					a.showToast(locales.AccountPhoneAdded(cx))
				} else {
					a.showToast(locales.AccountEmailAdded(cx))
				}
				a.refreshThreePIDs(cx)
			}
		})
	}

	confirm := func() {
		backend := a.threePIDBackend()
		if busy.Get() || backend == nil {
			return
		}
		if v := validation.Get(); v != nil {
			add(backend, v)
		} else {
			send(backend)
		}
	}

	sent := func() bool { return validation.Get() != nil }

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return st.adding.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if phone() {
				return locales.AccountAddPhone(cx)
			}
			return locales.AccountAddEmail(cx)
		},
		Width: 400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Show{
						When: func() bool { return !sent() },
						Then: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx,
								a.adwEntryRowFunc(cx,
									func() string {
										if phone() {
											return locales.AccountPhoneNumber(cx)
										}
										return locales.AccountEmailAddress(cx)
									},
									func() string {
										if phone() {
											return locales.AccountPhoneHint(cx)
										}
										return ""
									},
									address, false, confirm),
							)
						},
					},
					core.Show{
						When: sent,
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string {
									if phone() {
										return locales.AccountCodeSent(cx, sentTo.Get())
									}
									return locales.AccountEmailSent(cx, sentTo.Get())
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: a.palette().Subtext1}
								},
							}
						},
					},
					core.Show{
						When: func() bool { return sent() && phone() && !codeAccepted.Get() },
						Then: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx,
								a.adwEntryRowFunc(cx, func() string { return locales.AccountCode(cx) }, nil, code, false, confirm))
						},
					},
					a.uiaPromptView(cx, uia, nil, confirm),
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButton(cx, func() string {
				switch {
				case busy.Get() && !sent():
					return locales.AccountSending(cx)
				case busy.Get():
					return locales.AccountAdding(cx)
				case !sent() && phone():
					return locales.AccountSendCode(cx)
				case !sent():
					return locales.AccountSendLink(cx)
				case phone():
					return locales.AccountAdd(cx)
				default:
					return locales.CommonContinue(cx)
				}
			}, adwButtonSuggested, confirm), "account-add-threepid-confirm"),
		},
	})
}

// removeThreePIDDialog confirms removing an address from the account.
func (a *App) removeThreePIDDialog(cx *core.Scope) core.Node {
	st := a.threePID
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	closeDialog := func() {
		if busy.Get() {
			return
		}
		st.removing.Set(nil)
		errText.Set("")
	}
	confirm := func() {
		p := st.removing.Get()
		backend := a.threePIDBackend()
		if busy.Get() || p == nil || backend == nil {
			return
		}
		target := *p
		busy.Set(true)
		errText.Set("")
		go func() {
			err := backend.DeleteThreePID(context.Background(), target)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				st.removing.Set(nil)
				a.showToast(locales.AccountRemoved(cx, threePIDDisplay(target)))
				a.refreshThreePIDs(cx)
			})
		}()
	}
	display := func() string {
		if p := st.removing.Get(); p != nil {
			return threePIDDisplay(*p)
		}
		return ""
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return st.removing.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if p := st.removing.Get(); p != nil && p.Medium == matrix.ThreePIDPhone {
				return locales.AccountRemovePhone(cx)
			}
			return locales.AccountRemoveEmail(cx)
		},
		Width: 400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.AccountRemoveConfirm(cx, display()) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext1}
						},
					},
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.AccountRemoving(cx)
				}
				return locales.AccountRemove(cx)
			}, adwButtonDestructive, confirm), "account-remove-threepid-confirm"),
		},
	})
}
