// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"maunium.net/go/mautrix"
)

func TestNewUIARequiredErrorFallbackStage(t *testing.T) {
	err := newUIARequiredError(&mautrix.RespUserInteractive{
		Session:   "S",
		Flows:     []mautrix.UIAFlow{{Stages: []mautrix.AuthType{mautrix.AuthTypeSSO, "m.login.terms"}}},
		Completed: []string{"m.login.sso"},
	}, true)
	if err.PasswordFlow || err.NextStage != "m.login.terms" || err.Rejected || err.ApprovalURL != "" {
		t.Fatalf("err = %+v", err)
	}
}

func TestNewUIARequiredErrorApprovalURL(t *testing.T) {
	var uia mautrix.RespUserInteractive
	if err := json.Unmarshal([]byte(`{
		"session": "S",
		"flows": [{"stages": ["m.oauth"]}],
		"params": {"m.oauth": {"url": "https://auth.example.org/account?action=org.matrix.cross_signing_reset"}}
	}`), &uia); err != nil {
		t.Fatal(err)
	}
	err := newUIARequiredError(&uia, false)
	if err.NextStage != mautrix.AuthTypeOAuth || err.ApprovalURL != "https://auth.example.org/account?action=org.matrix.cross_signing_reset" {
		t.Fatalf("err = %+v", err)
	}
	svc := &Service{}
	if got := svc.UIAPageURL(err); got != err.ApprovalURL {
		t.Fatalf("UIAPageURL = %q", got)
	}
}

func TestUIAuthAnswer(t *testing.T) {
	password := &UIARequiredError{Session: "S", PasswordFlow: true, NextStage: mautrix.AuthTypeSSO}
	if got := *password.Answer("pw"); got != (UIAuth{Session: "S", Stage: mautrix.AuthTypePassword, Password: "pw"}) {
		t.Fatalf("password answer = %+v", got)
	}
	browser := &UIARequiredError{Session: "S", NextStage: mautrix.AuthTypeOAuth}
	if got := *browser.Answer("ignored"); got != (UIAuth{Session: "S", Stage: mautrix.AuthTypeOAuth}) {
		t.Fatalf("browser answer = %+v", got)
	}
}

func TestUIAuthData(t *testing.T) {
	encode := func(a *UIAuth) string {
		raw, err := json.Marshal(a.authData("@alice:example.org"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	tests := []struct {
		name string
		auth *UIAuth
		want string
	}{
		{"none", nil, `null`},
		{"password", &UIAuth{Session: "S", Stage: mautrix.AuthTypePassword, Password: "pw"},
			`{"type":"m.login.password","session":"S","identifier":{"type":"m.id.user","user":"@alice:example.org"},"password":"pw"}`},
		{"oauth", &UIAuth{Session: "S", Stage: mautrix.AuthTypeOAuth}, `{"type":"m.oauth","session":"S"}`},
		{"fallback", &UIAuth{Session: "S", Stage: mautrix.AuthTypeSSO}, `{"type":"","session":"S"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := encode(tt.auth); got != tt.want {
				t.Fatalf("authData = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestUIARequiredPassesOtherErrors(t *testing.T) {
	forbidden := mautrix.HTTPError{Response: &http.Response{StatusCode: http.StatusForbidden}}
	if err := uiaRequired(forbidden, []byte(`{"flows":[{"stages":["m.login.password"]}]}`), false); !errors.Is(err, forbidden) {
		t.Fatalf("403 = %v", err)
	}
	unauthorized := mautrix.HTTPError{Response: &http.Response{StatusCode: http.StatusUnauthorized}}
	if err := uiaRequired(unauthorized, []byte(`{"errcode":"M_UNKNOWN_TOKEN"}`), false); !errors.Is(err, unauthorized) {
		t.Fatalf("401 without flows = %v", err)
	}
	if err := uiaRequired(nil, nil, false); err != nil {
		t.Fatalf("nil = %v", err)
	}
}
