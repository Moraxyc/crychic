// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// recoveryAction is the open recovery dialog: a new recovery key for the
// secrets this device holds, or an encryption reset.
type recoveryAction int

const (
	recoveryActionNone recoveryAction = iota
	recoveryActionChange
	recoveryActionReset
)

func (a *App) hasRecoveryKey() bool {
	var has bool
	a.store.WithRLock(func(st *state.Store) { has = st.Account.HasSSSS })
	return has
}

// recoveryGroup is the Recovery group of the Security settings.
func (s *settingsState) recoveryGroup(cx *core.Scope, chevron func() core.Node) core.Node {
	hasKey := core.NewMemo(cx, func() bool {
		_ = s.app.rev.Get()
		return s.app.hasRecoveryKey()
	})
	return s.app.adwPreferencesGroupFunc(cx,
		func() string { return locales.SettingsSecurityGroupRecovery(cx) },
		func() string { return locales.SettingsSecurityRecoveryDesc(cx) },
		s.app.adwActionRowFunc(cx, func() string {
			if hasKey.Get() {
				return locales.SettingsSecurityChangeRecoveryKey(cx)
			}
			return locales.SettingsSecuritySetUpRecoveryKey(cx)
		}, nil, chevron(), func() {
			s.app.recoveryAction.Set(recoveryActionChange)
		}),
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityResetEncryption(cx) }, nil, chevron(), func() {
			s.app.recoveryAction.Set(recoveryActionReset)
		}),
	)
}

// recoveryDialog hosts the recovery setup panel for the action picked in
// Security settings. The panel stays put while it applies a plan, so the
// account is never left half changed by a dismissed dialog.
func (a *App) recoveryDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	closeDialog := func() {
		if busy.Get() {
			return
		}
		errMsg.Set("")
		a.recoveryAction.Set(recoveryActionNone)
	}
	finish := func(toast string) {
		closeDialog()
		a.showToast(toast)
	}
	panel := func(cx *core.Scope, intro recoveryIntro, newPlan func() (*recoveryPlan, error), done func()) core.Node {
		return a.recoverySetupPanel(cx, recoverySetupSpec{
			Intro:       intro,
			NewPlan:     newPlan,
			HeadingSize: 18,
			ErrMsg:      errMsg,
			Busy:        busy,
			CancelLabel: func() string { return locales.CommonCancel(cx) },
			OnCancel:    closeDialog,
			OnDone:      done,
		})
	}
	resetIntro := func(cx *core.Scope, desc func() string) recoveryIntro {
		return recoveryIntro{
			Title:       func() string { return locales.RecoveryResetTitle(cx) },
			Description: desc,
			Action:      func() string { return locales.RecoveryResetAction(cx) },
			Destructive: true,
		}
	}
	resetPanel := func(cx *core.Scope, desc func() string) core.Node {
		return panel(cx, resetIntro(cx, desc), a.resetEncryptionPlan, func() { finish(locales.RecoveryResetToast(cx)) })
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.recoveryAction.Get() != recoveryActionNone },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			switch a.recoveryAction.Get() {
			case recoveryActionReset:
				return locales.SettingsSecurityResetEncryption(cx)
			case recoveryActionChange:
				if a.hasRecoveryKey() {
					return locales.SettingsSecurityChangeRecoveryKey(cx)
				}
				return locales.SettingsSecuritySetUpRecoveryKey(cx)
			}
			return ""
		},
		Width: 440,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 20, Right: 20, Top: 16, Bottom: 20}, Gap: 12},
				Children: []core.Node{
					// The panel is built once per opening. It reads the account
					// untracked, so finishing the change does not rebuild it.
					core.Dynamic(func(cx *core.Scope) core.Node {
						switch a.recoveryAction.Get() {
						case recoveryActionReset:
							return resetPanel(cx, func() string { return locales.RecoveryResetDesc(cx) })
						case recoveryActionChange:
							if !a.canChangeRecoveryKey() {
								return resetPanel(cx, func() string { return locales.RecoveryNeedsResetDesc(cx) })
							}
							if a.hasRecoveryKey() {
								return panel(cx, recoveryIntro{
									Title:       func() string { return locales.RecoveryChangeTitle(cx) },
									Description: func() string { return locales.RecoveryChangeDesc(cx) },
									Action:      func() string { return locales.RecoveryChangeAction(cx) },
								}, a.changeRecoveryKeyPlan, func() { finish(locales.RecoveryChangedToast(cx)) })
							}
							return panel(cx, recoveryIntro{
								Title:       func() string { return locales.RecoverySetUpTitle(cx) },
								Description: func() string { return locales.RecoverySetUpDesc(cx) },
								Action:      func() string { return locales.RecoverySetUpAction(cx) },
							}, a.changeRecoveryKeyPlan, func() { finish(locales.RecoverySetUpToast(cx)) })
						}
						return core.View{}
					}),
					a.inlineError(errMsg),
				},
			},
		},
	})
}
