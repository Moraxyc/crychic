// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"crychic/internal/matrix"
)

type deactivateCall struct {
	erase bool
	auth  *matrix.UIAuth
}

const deactivateDialogSel = "role:dialog Deactivate Account"

func deactivateServer(calls *[]deactivateCall) func(*App) {
	return func(a *App) {
		a.deactivateAccountFn = func(_ context.Context, erase bool, auth *matrix.UIAuth) error {
			*calls = append(*calls, deactivateCall{erase, auth})
			switch {
			case auth == nil:
				return &matrix.UIARequiredError{Session: "S", PasswordFlow: true}
			case auth.Password != "pw":
				return &matrix.UIARequiredError{Session: "S", PasswordFlow: true, Rejected: true}
			}
			return nil
		}
	}
}

func TestAccountDeactivate(t *testing.T) {
	var calls []deactivateCall
	a, app := newAccountTestApp(t, deactivateServer(&calls))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })

	app.Press("id:account-deactivate")
	app.Settle()
	requireTexts(t, app, "Erase My Data")
	app.Press(deactivateDialogSel + " >> label:Erase My Data")

	confirm := "id:account-deactivate-confirm"
	app.Press(confirm)
	waitUntil(t, app, "password asked", func() bool { return app.Exists(deactivateDialogSel + " >> role:textbox") })
	app.Type(deactivateDialogSel+" >> role:textbox >> nth=0", "pw")
	app.Press(confirm)
	waitUntil(t, app, "deactivated", func() bool { return a.toastText.GetUntracked() == "Account deactivated" })

	if a.deactivateOpen.GetUntracked() || a.settingsOpen.GetUntracked() {
		t.Fatal("the dialog and settings should close")
	}
	last := calls[len(calls)-1]
	if !last.erase || last.auth == nil || last.auth.Password != "pw" {
		t.Fatalf("last call = %+v", last)
	}
	if calls[0].auth != nil {
		t.Fatal("the first attempt should carry no auth")
	}
}

func TestAccountDeactivateEraseRestartsAuth(t *testing.T) {
	var calls []deactivateCall
	a, app := newAccountTestApp(t, deactivateServer(&calls))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })

	app.Press("id:account-deactivate")
	app.Settle()
	app.Press("id:account-deactivate-confirm")
	waitUntil(t, app, "password asked", func() bool { return app.Exists(deactivateDialogSel + " >> role:textbox") })

	app.Press(deactivateDialogSel + " >> label:Erase My Data")
	app.Settle()
	if app.Exists(deactivateDialogSel + " >> role:textbox") {
		t.Fatal("changing what is erased should start authentication again")
	}
}

func TestAccountDeactivateHidden(t *testing.T) {
	a, app := newAccountTestApp(t, managedAt(&matrix.AccountManagement{URI: "https://auth.example.org/account"}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	if app.Exists("id:account-deactivate") {
		t.Fatal("OAuth 2.0 servers deactivate the account on their account page")
	}
	if slices.Contains(app.Texts(), "Permanently close this account") {
		t.Fatal("the deactivation row should be hidden")
	}
}
