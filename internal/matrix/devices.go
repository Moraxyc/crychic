// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// DeleteOwnDevices signs out the given devices of the current account.
// Without auth, or when auth is not enough, it returns a *UIARequiredError.
func (s *Service) DeleteOwnDevices(ctx context.Context, deviceIDs []id.DeviceID, auth *UIAuth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return ErrClientUnavailable
	}
	return deleteDevices(ctx, s.client.Client, s.client.Account.UserID, deviceIDs, auth)
}

func deleteDevices(ctx context.Context, cli *mautrix.Client, userID id.UserID, deviceIDs []id.DeviceID, auth *UIAuth) error {
	return uiaRequest(ctx, cli, userID, cli.BuildClientURL("v3", "delete_devices"), auth, func(authData any) any {
		return &mautrix.ReqDeleteDevices[any]{Devices: deviceIDs, Auth: authData}
	}, nil)
}
