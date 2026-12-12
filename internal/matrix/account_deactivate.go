// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

type reqDeactivateAccount struct {
	Erase bool `json:"erase"`
	Auth  any  `json:"auth,omitempty"`
}

// DeactivateAccount closes the account for good. With erase the server also
// removes the account's messages and profile as far as it can. Without auth,
// or when auth is not enough, it returns a *UIARequiredError. Once the
// server confirms, this device is signed out like on logout, since its
// session no longer works.
func (s *Service) DeactivateAccount(ctx context.Context, erase bool, auth *UIAuth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return ErrClientUnavailable
	}
	if err := deactivateAccount(ctx, s.client.Client, s.client.Account.UserID, erase, auth); err != nil {
		return err
	}
	return s.Logout(ctx)
}

func deactivateAccount(ctx context.Context, cli *mautrix.Client, userID id.UserID, erase bool, auth *UIAuth) error {
	return uiaRequest(ctx, cli, userID, cli.BuildClientURL("v3", "account", "deactivate"), auth, func(authData any) any {
		return &reqDeactivateAccount{Erase: erase, Auth: authData}
	}, nil)
}
