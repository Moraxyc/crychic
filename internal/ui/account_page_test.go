// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"

	"maunium.net/go/mautrix/oauth"

	"crychic/internal/matrix"
)

func managedAt(mgmt *matrix.AccountManagement) func(*App) {
	return func(a *App) {
		a.accountManagementFn = func(context.Context) (*matrix.AccountManagement, error) { return mgmt, nil }
	}
}

func TestAccountPageOpensManagement(t *testing.T) {
	a, app := newAccountTestApp(t, managedAt(&matrix.AccountManagement{
		URI:     "https://auth.example.org/account",
		Actions: []oauth.AccountManagementAction{oauth.AccountManagementActionProfile, oauth.AccountManagementActionAccountDeactivate},
	}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	requireTexts(t, app, "Manage Account", "auth.example.org", "Deactivate Account")

	app.Press("id:account-manage")
	app.Press("id:account-deactivate-page")
	app.Settle()
	want := []string{
		"https://auth.example.org/account?action=org.matrix.profile",
		"https://auth.example.org/account?action=org.matrix.account_deactivate",
	}
	if !slices.Equal(app.OpenedURLs, want) {
		t.Fatalf("OpenedURLs = %v, want %v", app.OpenedURLs, want)
	}
}

func TestAccountPageWithoutDeactivateAction(t *testing.T) {
	a, app := newAccountTestApp(t, managedAt(&matrix.AccountManagement{URI: "https://auth.example.org/account"}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	if !app.Exists("id:account-manage") {
		t.Fatal("the account page should be offered")
	}
	if app.Exists("id:account-deactivate-page") {
		t.Fatal("deactivation should not be offered when the page does not list it")
	}
	app.Press("id:account-manage")
	app.Settle()
	if !slices.Equal(app.OpenedURLs, []string{"https://auth.example.org/account"}) {
		t.Fatalf("OpenedURLs = %v", app.OpenedURLs)
	}
}

func TestAccountPageWithoutURI(t *testing.T) {
	a, app := newAccountTestApp(t, managedAt(&matrix.AccountManagement{}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	requireTexts(t, app, "Account Managed by Your Server")
	if app.Exists("id:account-manage") {
		t.Fatal("there is no page to open")
	}
}

func TestAccountPageHiddenForClientServer(t *testing.T) {
	a, app := newAccountTestApp(t)
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	if app.Exists("id:account-manage") || slices.Contains(app.Texts(), "Account Managed by Your Server") {
		t.Fatal("accounts Crychic manages have no account page")
	}
}
