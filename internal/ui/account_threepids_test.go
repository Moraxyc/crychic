// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync"
	"testing"

	"crychic/internal/matrix"
)

// fakeThreePIDs is a server that holds addresses and confirms any request
// whose secret it handed out. Phone codes are "123456"; the password is "pw".
type fakeThreePIDs struct {
	mu        sync.Mutex
	items     []matrix.ThreePID
	pending   map[string]matrix.ThreePID
	validated map[string]bool
	calls     []string
	addAuth   []*matrix.UIAuth
}

func newFakeThreePIDs(items ...matrix.ThreePID) *fakeThreePIDs {
	return &fakeThreePIDs{items: items, pending: map[string]matrix.ThreePID{}, validated: map[string]bool{}}
}

func (f *fakeThreePIDs) record(call string) {
	f.calls = append(f.calls, call)
}

func (f *fakeThreePIDs) ThreePIDs(context.Context) ([]matrix.ThreePID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("list")
	return slices.Clone(f.items), nil
}

func (f *fakeThreePIDs) RequestEmailValidation(_ context.Context, email string) (*matrix.ThreePIDValidation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("email:" + email)
	if email == "taken@example.org" {
		return nil, matrix.ErrThreePIDInUse
	}
	f.pending["E"] = matrix.ThreePID{Medium: matrix.ThreePIDEmail, Address: email}
	return &matrix.ThreePIDValidation{ClientSecret: "E", SID: "1"}, nil
}

func (f *fakeThreePIDs) RequestPhoneValidation(_ context.Context, phone string) (*matrix.ThreePIDValidation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("phone:" + phone)
	f.pending["P"] = matrix.ThreePID{Medium: matrix.ThreePIDPhone, Address: "447700900000"}
	return &matrix.ThreePIDValidation{ClientSecret: "P", SID: "2", SubmitURL: "https://id.example.org/submit"}, nil
}

func (f *fakeThreePIDs) SubmitPhoneCode(_ context.Context, v *matrix.ThreePIDValidation, code string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("code:" + code)
	if code != "123456" {
		return matrix.ErrThreePIDCodeInvalid
	}
	f.validated[v.ClientSecret] = true
	return nil
}

func (f *fakeThreePIDs) confirmEmail() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.validated["E"] = true
}

func (f *fakeThreePIDs) AddThreePID(_ context.Context, v *matrix.ThreePIDValidation, auth *matrix.UIAuth) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("add")
	f.addAuth = append(f.addAuth, auth)
	switch {
	case auth == nil:
		return &matrix.UIARequiredError{Session: "S", PasswordFlow: true}
	case auth.Password != "pw":
		return &matrix.UIARequiredError{Session: "S", PasswordFlow: true, Rejected: true}
	case !f.validated[v.ClientSecret]:
		return matrix.ErrThreePIDNotValidated
	}
	f.items = append(f.items, f.pending[v.ClientSecret])
	return nil
}

func (f *fakeThreePIDs) DeleteThreePID(_ context.Context, p matrix.ThreePID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("delete:" + p.Address)
	f.items = slices.DeleteFunc(f.items, func(q matrix.ThreePID) bool { return q == p })
	return nil
}

func withThreePIDs(f *fakeThreePIDs) func(*App) {
	return func(a *App) { a.threePIDAPI = f }
}

const addThreePIDConfirm = "id:account-add-threepid-confirm"

func TestAccountThreePIDsListed(t *testing.T) {
	f := newFakeThreePIDs(
		matrix.ThreePID{Medium: matrix.ThreePIDEmail, Address: "alice@example.org"},
		matrix.ThreePID{Medium: matrix.ThreePIDPhone, Address: "447700900000"},
	)
	a, app := newAccountTestApp(t, withThreePIDs(f))
	waitUntil(t, app, "addresses loaded", a.threePIDsLoaded)
	requireTexts(t, app, "Email Addresses", "alice@example.org", "Phone Numbers", "+447700900000", "Add Email Address", "Add Phone Number")
}

func TestAccountAddEmail(t *testing.T) {
	f := newFakeThreePIDs()
	a, app := newAccountTestApp(t, withThreePIDs(f))
	waitUntil(t, app, "addresses loaded", a.threePIDsLoaded)

	app.Press("id:account-add-email")
	app.Settle()
	app.Type("role:dialog Add Email Address >> role:textbox >> nth=0", "taken@example.org")
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "in use", func() bool { return slices.Contains(app.Texts(), "This address is already used by another account") })

	app.Clear("role:dialog Add Email Address >> role:textbox >> nth=0")
	app.Type("role:dialog Add Email Address >> role:textbox >> nth=0", "new@example.org")
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "link sent", func() bool {
		return slices.Contains(app.Texts(), "Open the link sent to new@example.org, then continue.")
	})

	// Continuing asks for the password, then reports the address as not
	// confirmed until the link is opened.
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "password asked", func() bool { return app.Exists("role:dialog Add Email Address >> role:textbox") })
	app.Type("role:dialog Add Email Address >> role:textbox >> nth=0", "pw")
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "not confirmed", func() bool { return slices.Contains(app.Texts(), "This address has not been confirmed yet") })

	f.confirmEmail()
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "added", func() bool { return a.toastText.GetUntracked() == "Email address added" })
	waitUntil(t, app, "listed", func() bool { return slices.Contains(app.Texts(), "new@example.org") })
	if last := f.addAuth[len(f.addAuth)-1]; last == nil || last.Password != "pw" || last.Session != "S" {
		t.Fatalf("retry auth = %+v", last)
	}
}

func TestAccountAddPhone(t *testing.T) {
	f := newFakeThreePIDs()
	a, app := newAccountTestApp(t, withThreePIDs(f))
	waitUntil(t, app, "addresses loaded", a.threePIDsLoaded)

	dialog := "role:dialog Add Phone Number"
	app.Press("id:account-add-phone")
	app.Settle()
	app.Type(dialog+" >> role:textbox >> nth=0", "+44 7700 900000")
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "code sent", func() bool {
		return slices.Contains(app.Texts(), "Enter the code sent to +44 7700 900000.")
	})

	app.Type(dialog+" >> role:textbox >> nth=0", "000000")
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "wrong code", func() bool { return slices.Contains(app.Texts(), "The code is not correct") })

	app.Clear(dialog + " >> role:textbox >> nth=0")
	app.Type(dialog+" >> role:textbox >> nth=0", "123456")
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "password asked", func() bool { return !slices.Contains(app.Texts(), "Code") })
	app.Type(dialog+" >> role:textbox >> nth=0", "pw")
	app.Press(addThreePIDConfirm)
	waitUntil(t, app, "added", func() bool { return a.toastText.GetUntracked() == "Phone number added" })
	waitUntil(t, app, "listed", func() bool { return slices.Contains(app.Texts(), "+447700900000") })

	codes := slices.DeleteFunc(slices.Clone(f.calls), func(c string) bool { return len(c) < 5 || c[:5] != "code:" })
	if !slices.Equal(codes, []string{"code:000000", "code:123456"}) {
		t.Fatalf("codes sent = %v; an accepted code should not be sent again", codes)
	}
}

func TestAccountRemoveThreePID(t *testing.T) {
	f := newFakeThreePIDs(matrix.ThreePID{Medium: matrix.ThreePIDEmail, Address: "alice@example.org"})
	a, app := newAccountTestApp(t, withThreePIDs(f))
	waitUntil(t, app, "addresses loaded", a.threePIDsLoaded)

	app.Press("id:account-remove-alice@example.org")
	app.Settle()
	requireTexts(t, app, "alice@example.org will be removed from your account.")
	app.Press("id:account-remove-threepid-confirm")
	waitUntil(t, app, "removed", func() bool { return a.toastText.GetUntracked() == "alice@example.org removed" })
	waitUntil(t, app, "gone", func() bool { return !app.Exists("id:account-remove-alice@example.org") })
}

func TestAccountThreePIDsReadOnly(t *testing.T) {
	f := newFakeThreePIDs(matrix.ThreePID{Medium: matrix.ThreePIDEmail, Address: "alice@example.org"})
	a, app := newAccountTestApp(t, withThreePIDs(f), func(a *App) {
		a.serverCapsFn = func() matrix.ServerCapabilities { return matrix.ServerCapabilities{Loaded: true} }
	})
	waitUntil(t, app, "addresses loaded", a.threePIDsLoaded)
	requireTexts(t, app, "alice@example.org")
	if app.Exists("id:account-remove-alice@example.org") || app.Exists("id:account-add-email") {
		t.Fatal("a server that does not allow changes should only list addresses")
	}
	if slices.Contains(app.Texts(), "Phone Numbers") {
		t.Fatal("an empty group with nothing to do should be hidden")
	}
}

func TestAccountThreePIDsHiddenForAccountPage(t *testing.T) {
	f := newFakeThreePIDs(matrix.ThreePID{Medium: matrix.ThreePIDEmail, Address: "alice@example.org"})
	a, app := newAccountTestApp(t, withThreePIDs(f), managedAt(&matrix.AccountManagement{URI: "https://auth.example.org/account"}))
	waitUntil(t, app, "account checked", func() bool { return a.accountVia() != nil })
	app.Settle()
	if slices.Contains(app.Texts(), "Email Addresses") || slices.Contains(f.calls, "list") {
		t.Fatal("OAuth 2.0 servers manage addresses on their account page")
	}
}
