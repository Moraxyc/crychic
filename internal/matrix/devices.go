// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net/http"
	"net/url"
	"slices"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"
)

// AccountManagement is the OAuth 2.0 account management page of a homeserver.
// Servers that support the OAuth 2.0 API sign devices out there, because
// clients must not delete devices through the client-server API.
type AccountManagement struct {
	// URI is empty when the server supports OAuth 2.0 but names no page.
	URI     string
	Actions []oauth.AccountManagementAction
}

// AccountManagement returns the server's account management page, or nil
// when the server does not support the OAuth 2.0 API.
func (s *Service) AccountManagement(ctx context.Context) (*AccountManagement, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}
	return accountManagement(ctx, s.client.Client)
}

func accountManagement(ctx context.Context, cli *mautrix.Client) (*AccountManagement, error) {
	meta, err := cli.OAuthGetServerMetadata(ctx)
	if isEndpointUnsupported(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	} else if meta == nil {
		return nil, nil
	}
	return &AccountManagement{URI: meta.AccountManagementURI, Actions: meta.AccountManagementActionsSupported}, nil
}

// DeviceURL returns the page that signs out deviceID, or the device list
// when deviceID is empty. It returns "" when the server names no page.
func (m *AccountManagement) DeviceURL(deviceID id.DeviceID) string {
	if m == nil || m.URI == "" {
		return ""
	}
	u, err := url.Parse(m.URI)
	if err != nil {
		return ""
	}
	var action oauth.AccountManagementAction
	switch {
	case deviceID == "" && slices.Contains(m.Actions, oauth.AccountManagementActionDeviceList):
		action = oauth.AccountManagementActionDeviceList
	case deviceID != "" && slices.Contains(m.Actions, oauth.AccountManagementActionDeviceDelete):
		action = oauth.AccountManagementActionDeviceDelete
	case deviceID != "" && slices.Contains(m.Actions, oauth.AccountManagementActionDeviceView):
		action = oauth.AccountManagementActionDeviceView
	}
	if action != "" {
		q := u.Query()
		q.Set("action", string(action))
		if deviceID != "" {
			q.Set("device_id", string(deviceID))
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// DeleteOwnDevices signs out the given devices of the current account.
// Without auth, or when auth is not enough, it returns a *UIARequiredError.
func (s *Service) DeleteOwnDevices(ctx context.Context, deviceIDs []id.DeviceID, auth *UIAuth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return ErrClientUnavailable
	}
	return deleteDevices(ctx, s.client.Client, s.client.Account.UserID, deviceIDs, auth)
}

func deleteDevices(ctx context.Context, cli *mautrix.Client, userID id.UserID, deviceIDs []id.DeviceID, auth *UIAuth) error {
	// Client.DeleteDevices drops the 401 body, which holds the UIA flows.
	content, err := cli.MakeFullRequest(ctx, mautrix.FullRequest{
		Method:           http.MethodPost,
		URL:              cli.BuildClientURL("v3", "delete_devices"),
		RequestJSON:      &mautrix.ReqDeleteDevices[any]{Devices: deviceIDs, Auth: auth.authData(userID)},
		SensitiveContent: auth != nil,
	})
	return uiaRequired(err, content, auth != nil)
}
