// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func startUnverified(t *testing.T, size nsgotest.Option, edit func(s *state.Store)) *nsgotest.App {
	t.Helper()
	_, app := startUnverifiedApp(t, size, edit, nil)
	return app
}

func startUnverifiedApp(t *testing.T, size nsgotest.Option, edit func(s *state.Store), setup func(a *App)) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
		s.Account.VerificationChecked = true
		s.Account.HasCrossSigning = true
		s.Account.HasSSSS = true
		if edit != nil {
			edit(s)
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	if setup != nil {
		setup(a)
	}
	return a, nsgotest.Start(t, a.Root, size)
}

func TestVerifyDeviceChooser(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), nil)
	if app.Exists("text:Skip for Now") {
		t.Fatal("skip button must be gone: skipping leaves the device without rooms")
	}
	if app.Exists("label:Back") {
		t.Fatal("chooser has nothing to go back to")
	}

	app.Press("text:Use Recovery Key")
	app.Find("text:Enter Recovery Key")
	app.Press("label:Back")
	app.Find("text:Use Another Device")
}

func TestVerifyDeviceHidesRecoveryKeyWithoutSecretStorage(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), func(s *state.Store) { s.Account.HasSSSS = false })
	app.Find("text:Use Another Device")
	if app.Exists("text:Use Recovery Key") {
		t.Fatal("recovery key option shown for an account without secret storage")
	}
}

// recoveryKeyPattern matches a recovery key shown as two lines of six groups
// of four base58 characters.
var recoveryKeyPattern = regexp.MustCompile(`^(([1-9A-HJ-NP-Za-km-z]{4} ){5}[1-9A-HJ-NP-Za-km-z]{4}\n)([1-9A-HJ-NP-Za-km-z]{4} ){5}[1-9A-HJ-NP-Za-km-z]{4}$`)

func TestVerifyDeviceSetsUpEncryption(t *testing.T) {
	var calls []*matrix.UIAuth
	var resets []*matrix.EncryptionReset
	_, app := startUnverifiedApp(t, nsgotest.Size(900, 640), func(s *state.Store) { s.Account.HasCrossSigning = false }, func(a *App) {
		a.resetEncryptionFn = func(_ context.Context, r *matrix.EncryptionReset, auth *matrix.UIAuth) error {
			calls = append(calls, auth)
			resets = append(resets, r)
			if auth == nil || auth.Password != "pw" {
				return &matrix.UIARequiredError{Session: "S", PasswordFlow: true, Rejected: auth != nil}
			}
			return nil
		}
	})
	app.Find("text:Set Up Encryption")
	app.Find("text:Log Out")
	app.Press("id:recovery-begin")
	app.Settle()
	requireTexts(t, app, "Save Your Recovery Key")
	app.Find("id:recovery-key")
	key := ""
	for _, text := range app.Texts() {
		if recoveryKeyPattern.MatchString(text) {
			key = strings.ReplaceAll(text, "\n", " ")
		}
	}
	if key == "" {
		t.Fatalf("no recovery key in %v", app.Texts())
	}

	app.Press("id:recovery-continue")
	waitUntil(t, app, "password asked", func() bool { return slices.Contains(app.Texts(), "Password") })
	requireTexts(t, app, "Confirm It's You")
	app.Type("role:textbox", "pw")
	app.Press("id:recovery-continue")
	waitUntil(t, app, "reset applied", func() bool { return len(calls) == 2 })
	if calls[0] != nil || calls[1].Session != "S" || calls[1].Password != "pw" {
		t.Fatalf("auth = %+v", calls)
	}
	if resets[0] != resets[1] || resets[1].Key.String() != key {
		t.Fatal("retry must apply the reset whose key the user saved")
	}
}

func TestVerifyDeviceResetAsksInBrowser(t *testing.T) {
	_, app := startUnverifiedApp(t, nsgotest.Size(900, 640), nil, func(a *App) {
		a.resetEncryptionFn = func(context.Context, *matrix.EncryptionReset, *matrix.UIAuth) error {
			return &matrix.UIARequiredError{Session: "S", NextStage: mautrix.AuthTypeOAuth, ApprovalURL: "https://auth.example.org/account"}
		}
	})
	app.Press("text:Reset Encryption")
	app.Settle()
	requireTexts(t, app, "Reset Encryption?")
	app.Press("id:recovery-begin")
	app.Settle()
	app.Press("id:recovery-continue")
	waitUntil(t, app, "browser asked", func() bool { return slices.Contains(app.Texts(), "Confirm in Browser") })
}

func TestVerifyDeviceResetCancel(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), nil)
	app.Press("text:Reset Encryption")
	app.Settle()
	requireTexts(t, app, "Reset Encryption?")
	app.Press("text:Cancel")
	app.Settle()
	app.Find("text:Use Another Device")
}

func TestVerifyDeviceResetShowsErrors(t *testing.T) {
	_, app := startUnverifiedApp(t, nsgotest.Size(900, 640), nil, func(a *App) {
		a.resetEncryptionFn = func(context.Context, *matrix.EncryptionReset, *matrix.UIAuth) error {
			return matrix.ErrClientUnavailable
		}
	})
	app.Press("text:Reset Encryption")
	app.Settle()
	app.Press("id:recovery-begin")
	app.Settle()
	app.Press("id:recovery-continue")
	waitUntil(t, app, "failure shown", func() bool { return slices.Contains(app.Texts(), "Try Again") })
	requireTexts(t, app, "Client unavailable")
}

func TestVerifyDeviceCompareEmojiFitsNarrowWindow(t *testing.T) {
	const width = 360
	app := startUnverified(t, nsgotest.Size(width, 720), func(s *state.Store) {
		s.Verification = state.Verification{
			TxnID:      "txn",
			Phase:      state.VerificationCompare,
			DeviceName: "Phone",
			Emojis: sasEmojis("🐶", "Dog", "🐱", "Cat", "🦁", "Lion", "🐎", "Horse",
				"🦄", "Unicorn", "🐷", "Pig", "🎧", "Headphones"),
		}
	})
	for _, name := range []string{"Dog", "Headphones"} {
		f := app.Find("text:" + name).Frame
		if f.Origin.X < 0 || f.Origin.X+f.Size.Width > width {
			t.Fatalf("%s overflows the %dpt window: %+v", name, width, f)
		}
	}
}

func sasEmojis(pairs ...string) []state.SASEmoji {
	out := make([]state.SASEmoji, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, state.SASEmoji{Emoji: pairs[i], Description: pairs[i+1]})
	}
	return out
}

func TestVerificationDialogInWorkspace(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Verification = state.Verification{
			TxnID:      "txn",
			Phase:      state.VerificationIncoming,
			Incoming:   true,
			DeviceName: "New Laptop",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 640))
	app.Find("text:Verification Request")

	st.WithLock(func(s *state.Store) { s.Verification = state.Verification{} })
	a.NotifyStateChanged()
	app.Settle()
	app.WaitForGone("text:Verification Request", time.Second)
}

func TestVerifyDeviceShowsQRCode(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(360, 720), func(s *state.Store) {
		s.Verification = state.Verification{
			TxnID:          "txn",
			Phase:          state.VerificationShowQR,
			DeviceName:     "Phone",
			QRCode:         []byte("MATRIX\x02\x02\x00\x03txn0123456789abcdef"),
			EmojiAvailable: true,
		}
	})
	app.Find("text:Scan this code with Phone.")
	code := app.Find("label:Verification code").Frame
	if code.Size.Width <= 0 || code.Origin.X < 0 || code.Origin.X+code.Size.Width > 360 {
		t.Fatalf("QR code does not fit the window: %+v", code)
	}
	app.Find("text:Compare Emoji Instead")
}
