// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func startSecurityTab(t *testing.T, hasRecoveryKey bool, setup func(a *App)) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized:         true,
			LoggedIn:            true,
			Verified:            true,
			VerificationChecked: true,
			HasCrossSigning:     true,
			HasSSSS:             hasRecoveryKey,
			UserID:              "@me:example.org",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	if setup != nil {
		setup(a)
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)
	a.openSettingsTab("security")
	app.Advance(0)
	return a, app
}

func shownRecoveryKey(t *testing.T, app *nsgotest.App) string {
	t.Helper()
	for _, text := range app.Texts() {
		if recoveryKeyPattern.MatchString(text) {
			return strings.ReplaceAll(text, "\n", " ")
		}
	}
	t.Fatalf("no recovery key in %v", app.Texts())
	return ""
}

func TestSecurityRecoveryChangesKey(t *testing.T) {
	var stored []string
	a, app := startSecurityTab(t, true, func(a *App) {
		a.canChangeRecoveryKeyFn = func() bool { return true }
		a.changeRecoveryKeyFn = func(_ context.Context, key *matrix.RecoveryKey) error {
			stored = append(stored, key.String())
			return nil
		}
		a.resetEncryptionFn = func(context.Context, *matrix.EncryptionReset, *matrix.UIAuth) error {
			t.Fatal("changing the key must not reset encryption")
			return nil
		}
	})
	app.Press("text:Change Recovery Key")
	app.Settle()
	requireTexts(t, app, "Change Recovery Key?")
	app.Press("id:recovery-begin")
	app.Settle()
	key := shownRecoveryKey(t, app)

	app.Press("id:recovery-continue")
	waitUntil(t, app, "dialog closed", func() bool { return !slices.Contains(app.Texts(), "Save Your Recovery Key") })
	if len(stored) != 1 || stored[0] != key {
		t.Fatalf("stored keys = %q, want [%q]", stored, key)
	}
	if got := a.toastText.Get(); got != "Recovery key changed" {
		t.Fatalf("toast = %q", got)
	}
}

func TestSecurityRecoverySetsUpMissingKey(t *testing.T) {
	calls := 0
	a, app := startSecurityTab(t, false, func(a *App) {
		a.canChangeRecoveryKeyFn = func() bool { return true }
		a.changeRecoveryKeyFn = func(context.Context, *matrix.RecoveryKey) error {
			calls++
			return nil
		}
	})
	if app.Exists("text:Change Recovery Key") {
		t.Fatal("an account without a recovery key has nothing to change")
	}
	app.Press("text:Set Up Recovery Key")
	app.Settle()
	requireTexts(t, app, "Set Up Encryption")
	app.Press("id:recovery-begin")
	app.Settle()
	app.Press("id:recovery-continue")
	waitUntil(t, app, "key stored", func() bool { return calls == 1 })
	app.Settle()
	if got := a.toastText.Get(); got != "Recovery key set up" {
		t.Fatalf("toast = %q", got)
	}
}

func TestSecurityRecoveryResetsWhenKeysMissing(t *testing.T) {
	var resets []*matrix.EncryptionReset
	a, app := startSecurityTab(t, true, func(a *App) {
		a.canChangeRecoveryKeyFn = func() bool { return false }
		a.changeRecoveryKeyFn = func(context.Context, *matrix.RecoveryKey) error {
			t.Fatal("a device without every secret cannot change the key")
			return nil
		}
		a.resetEncryptionFn = func(_ context.Context, r *matrix.EncryptionReset, _ *matrix.UIAuth) error {
			resets = append(resets, r)
			return nil
		}
	})
	app.Press("text:Change Recovery Key")
	app.Settle()
	requireTexts(t, app, "Reset Encryption?",
		"This device does not have all of your encryption keys, so a new recovery key means resetting encryption. Your other devices and contacts will need to verify you again.")
	app.Press("id:recovery-begin")
	app.Settle()
	key := shownRecoveryKey(t, app)
	app.Press("id:recovery-continue")
	waitUntil(t, app, "reset applied", func() bool { return len(resets) == 1 })
	app.Settle()
	if got := resets[0].Key.String(); got != key {
		t.Fatalf("reset key = %q, shown %q", got, key)
	}
	if got := a.toastText.Get(); got != "Encryption reset" {
		t.Fatalf("toast = %q", got)
	}
}

func TestSecurityRecoveryResetCancel(t *testing.T) {
	_, app := startSecurityTab(t, true, func(a *App) {
		a.resetEncryptionFn = func(context.Context, *matrix.EncryptionReset, *matrix.UIAuth) error {
			t.Fatal("cancelled reset ran")
			return nil
		}
	})
	app.Press("text:Reset Encryption")
	app.Settle()
	requireTexts(t, app, "Reset Encryption?")
	app.Press("text:Cancel")
	app.Settle()
	if app.Exists("text:Reset Encryption?") {
		t.Fatal("dialog still open after Cancel")
	}
}
