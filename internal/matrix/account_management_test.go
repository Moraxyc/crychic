// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"
)

func TestAccountManagementURL(t *testing.T) {
	mgmt := &AccountManagement{
		URI:     "https://auth.example.org/account?lang=en",
		Actions: []oauth.AccountManagementAction{oauth.AccountManagementActionProfile, oauth.AccountManagementActionAccountDeactivate},
	}
	tests := []struct {
		name   string
		mgmt   *AccountManagement
		action oauth.AccountManagementAction
		params url.Values
		want   string
	}{
		{"nil", nil, oauth.AccountManagementActionProfile, nil, ""},
		{"no page", &AccountManagement{Actions: mgmt.Actions}, oauth.AccountManagementActionProfile, nil, ""},
		{"page only", mgmt, "", nil, "https://auth.example.org/account?lang=en"},
		{"supported", mgmt, oauth.AccountManagementActionAccountDeactivate, nil, "https://auth.example.org/account?action=org.matrix.account_deactivate&lang=en"},
		{"params", mgmt, oauth.AccountManagementActionProfile, url.Values{"x": {"1"}}, "https://auth.example.org/account?action=org.matrix.profile&lang=en&x=1"},
		{"unsupported falls back to the page", mgmt, oauth.AccountManagementActionCrossSigningReset, url.Values{"x": {"1"}}, "https://auth.example.org/account?lang=en"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.mgmt.URL(tt.action, tt.params); got != tt.want {
				t.Fatalf("URL = %q, want %q", got, tt.want)
			}
		})
	}
	if !mgmt.Supports(oauth.AccountManagementActionProfile) || mgmt.Supports(oauth.AccountManagementActionDeviceList) {
		t.Fatal("Supports does not match Actions")
	}
}

func TestAccountManagementDeviceURL(t *testing.T) {
	all := []oauth.AccountManagementAction{oauth.AccountManagementActionDeviceList, oauth.AccountManagementActionDeviceDelete, oauth.AccountManagementActionDeviceView}
	tests := []struct {
		name     string
		mgmt     *AccountManagement
		deviceID id.DeviceID
		want     string
	}{
		{"no page", &AccountManagement{Actions: all}, "DEV", ""},
		{"delete action", &AccountManagement{URI: "https://auth.example.org/account?lang=en", Actions: all}, "DEV", "https://auth.example.org/account?action=org.matrix.device_delete&device_id=DEV&lang=en"},
		{"view fallback", &AccountManagement{URI: "https://auth.example.org/account", Actions: []oauth.AccountManagementAction{oauth.AccountManagementActionDeviceView}}, "DEV", "https://auth.example.org/account?action=org.matrix.device_view&device_id=DEV"},
		{"device list", &AccountManagement{URI: "https://auth.example.org/account", Actions: all}, "", "https://auth.example.org/account?action=org.matrix.devices_list"},
		{"no actions", &AccountManagement{URI: "https://auth.example.org/account"}, "DEV", "https://auth.example.org/account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.mgmt.DeviceURL(tt.deviceID); got != tt.want {
				t.Fatalf("DeviceURL = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAccountManagementWithoutOAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	mgmt, err := accountManagement(context.Background(), cli)
	if mgmt != nil || err != nil {
		t.Fatalf("accountManagement = %+v, %v; want nil, nil", mgmt, err)
	}
}
