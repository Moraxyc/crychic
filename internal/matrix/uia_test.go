// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix"
)

func TestNewUIARequiredErrorFallbackStage(t *testing.T) {
	err := newUIARequiredError(&mautrix.RespUserInteractive{
		Session:   "S",
		Flows:     []mautrix.UIAFlow{{Stages: []mautrix.AuthType{mautrix.AuthTypeSSO, "m.login.terms"}}},
		Completed: []string{"m.login.sso"},
	}, true)
	if err.PasswordFlow || err.NextStage != "m.login.terms" || err.Rejected {
		t.Fatalf("err = %+v", err)
	}
}

func TestUIAuthDataAfterBrowserStage(t *testing.T) {
	raw, err := json.Marshal((&UIAuth{Session: "S"}).authData("@alice:example.org"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"session":"S"}` {
		t.Fatalf("auth = %s, want only the session", raw)
	}
}
