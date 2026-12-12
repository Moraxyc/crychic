// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// newAccountTestApp opens the Account tab of a server managed through the
// client-server API. setup installs hooks before the tab loads.
func newAccountTestApp(t *testing.T, setup ...func(*App)) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@alice:example.org", SyncStatus: "ok"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.accountManagementFn = func(context.Context) (*matrix.AccountManagement, error) { return nil, nil }
	a.serverCapsFn = func() matrix.ServerCapabilities {
		return matrix.ServerCapabilities{Loaded: true, CanChangePassword: true, CanChangeThreePIDs: true}
	}
	for _, fn := range setup {
		fn(a)
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.openSettingsTab("account")
	app.Settle()
	return a, app
}

const changePasswordDialog = "role:dialog Change Password"

func typeNewPassword(app *nsgotest.App, next, confirm string) {
	app.Type(changePasswordDialog+" >> role:textbox >> nth=0", next)
	app.Type(changePasswordDialog+" >> role:textbox >> nth=1", confirm)
}

type changePasswordCall struct {
	next   string
	logout bool
	auth   *matrix.UIAuth
}

func TestAccountChangePassword(t *testing.T) {
	var calls []changePasswordCall
	a, app := newAccountTestApp(t, func(a *App) {
		a.changePasswordFn = func(_ context.Context, next string, logout bool, auth *matrix.UIAuth) error {
			calls = append(calls, changePasswordCall{next, logout, auth})
			switch {
			case auth == nil:
				return &matrix.UIARequiredError{Session: "S", PasswordFlow: true}
			case auth.Password != "old":
				return &matrix.UIARequiredError{Session: "S", PasswordFlow: true, Rejected: true}
			}
			return nil
		}
	})
	app.Press("id:account-change-password")
	app.Settle()
	typeNewPassword(app, "n3w", "n3w")

	confirm := "id:account-change-password-confirm"
	app.Press(confirm)
	waitUntil(t, app, "current password asked", func() bool { return slices.Contains(app.Texts(), "Current Password") })

	app.Type(changePasswordDialog+" >> role:textbox >> nth=2", "bad")
	app.Press(confirm)
	waitUntil(t, app, "rejected", func() bool { return slices.Contains(app.Texts(), "Authentication failed") })

	app.Type(changePasswordDialog+" >> role:textbox >> nth=2", "old")
	app.Press(confirm)
	waitUntil(t, app, "changed", func() bool { return !a.changePasswordOpen.Get() })
	if len(calls) != 3 {
		t.Fatalf("calls = %+v", calls)
	}
	last := calls[2]
	if last.next != "n3w" || !last.logout || last.auth.Session != "S" || last.auth.Password != "old" {
		t.Fatalf("last call = %+v (auth %+v)", last, last.auth)
	}
	if got := a.toastText.Get(); got != "Password changed" {
		t.Fatalf("toast = %q", got)
	}
}

func TestAccountChangePasswordKeepsOtherDevices(t *testing.T) {
	var gotLogout *bool
	_, app := newAccountTestApp(t, func(a *App) {
		a.changePasswordFn = func(_ context.Context, _ string, logout bool, _ *matrix.UIAuth) error {
			gotLogout = &logout
			return nil
		}
	})
	app.Press("id:account-change-password")
	app.Settle()
	typeNewPassword(app, "n3w", "n3w")
	app.Press(changePasswordDialog + " >> label:Sign Out Other Devices")
	app.Press("id:account-change-password-confirm")
	waitUntil(t, app, "changed", func() bool { return gotLogout != nil })
	if *gotLogout {
		t.Fatal("other devices should stay signed in when the switch is off")
	}
}

func TestAccountChangePasswordMismatch(t *testing.T) {
	_, app := newAccountTestApp(t, func(a *App) {
		a.changePasswordFn = func(context.Context, string, bool, *matrix.UIAuth) error {
			t.Fatal("mismatched passwords must not be sent")
			return nil
		}
	})
	app.Press("id:account-change-password")
	app.Settle()
	typeNewPassword(app, "one", "two")
	app.Press("id:account-change-password-confirm")
	app.Settle()
	requireTexts(t, app, "Passwords do not match")
}

func TestAccountChangePasswordWeak(t *testing.T) {
	_, app := newAccountTestApp(t, func(a *App) {
		a.changePasswordFn = func(context.Context, string, bool, *matrix.UIAuth) error {
			return &matrix.WeakPasswordError{Reason: "Use 10 characters or more"}
		}
	})
	app.Press("id:account-change-password")
	app.Settle()
	typeNewPassword(app, "short", "short")
	app.Press("id:account-change-password-confirm")
	waitUntil(t, app, "weak", func() bool {
		return slices.Contains(app.Texts(), "Password is too weak: Use 10 characters or more")
	})
}

// A new password restarts authentication, since servers may keep the
// request from the first attempt for the whole session.
func TestAccountChangePasswordEditRestartsAuth(t *testing.T) {
	var auths []*matrix.UIAuth
	_, app := newAccountTestApp(t, func(a *App) {
		a.changePasswordFn = func(_ context.Context, _ string, _ bool, auth *matrix.UIAuth) error {
			auths = append(auths, auth)
			return &matrix.UIARequiredError{Session: "S", PasswordFlow: true}
		}
	})
	app.Press("id:account-change-password")
	app.Settle()
	typeNewPassword(app, "n3w", "n3w")
	app.Press("id:account-change-password-confirm")
	waitUntil(t, app, "current password asked", func() bool { return slices.Contains(app.Texts(), "Current Password") })

	typeNewPassword(app, "other", "other")
	app.Settle()
	if slices.Contains(app.Texts(), "Current Password") {
		t.Fatal("editing the new password should restart authentication")
	}
	app.Press("id:account-change-password-confirm")
	waitUntil(t, app, "second attempt", func() bool { return len(auths) == 2 })
	if auths[1] != nil {
		t.Fatalf("second attempt auth = %+v, want none", auths[1])
	}
}

func TestAccountChangePasswordHidden(t *testing.T) {
	t.Run("disabled by the server", func(t *testing.T) {
		_, app := newAccountTestApp(t, func(a *App) {
			a.serverCapsFn = func() matrix.ServerCapabilities { return matrix.ServerCapabilities{Loaded: true} }
		})
		if app.Exists("id:account-change-password") {
			t.Fatal("password changes should be hidden when the server disables them")
		}
	})
	t.Run("account page", func(t *testing.T) {
		a, app := newAccountTestApp(t, func(a *App) {
			a.accountManagementFn = func(context.Context) (*matrix.AccountManagement, error) {
				return &matrix.AccountManagement{URI: "https://auth.example.org/account"}, nil
			}
		})
		waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
		if app.Exists("id:account-change-password") {
			t.Fatal("OAuth 2.0 servers change the password on their account page")
		}
	})
}
