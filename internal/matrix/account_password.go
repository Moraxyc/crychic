// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// errCodeWeakPassword is the spec's M_WEAK_PASSWORD, which mautrix does not name.
const errCodeWeakPassword = "M_WEAK_PASSWORD"

// WeakPasswordError means the server refused a new password as too weak.
// Reason is the server's explanation, such as its length rule, and may be
// empty.
type WeakPasswordError struct {
	Reason string
}

func (e *WeakPasswordError) Error() string {
	if e.Reason == "" {
		return "password is too weak"
	}
	return "password is too weak: " + e.Reason
}

type reqChangePassword struct {
	NewPassword   string `json:"new_password"`
	LogoutDevices bool   `json:"logout_devices"`
	Auth          any    `json:"auth,omitempty"`
}

// ChangePassword sets the account's password. With logoutDevices the server
// also signs out every other device. Without auth, or when auth is not
// enough, it returns a *UIARequiredError; a password the server finds too
// weak returns a *WeakPasswordError.
func (s *Service) ChangePassword(ctx context.Context, newPassword string, logoutDevices bool, auth *UIAuth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return ErrClientUnavailable
	}
	return changePassword(ctx, s.client.Client, s.client.Account.UserID, newPassword, logoutDevices, auth)
}

func changePassword(ctx context.Context, cli *mautrix.Client, userID id.UserID, newPassword string, logoutDevices bool, auth *UIAuth) error {
	err := uiaRequest(ctx, cli, userID, cli.BuildClientURL("v3", "account", "password"), auth, func(authData any) any {
		return &reqChangePassword{NewPassword: newPassword, LogoutDevices: logoutDevices, Auth: authData}
	}, nil)
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.RespError != nil && httpErr.RespError.ErrCode == errCodeWeakPassword {
		return &WeakPasswordError{Reason: httpErr.RespError.Err}
	}
	return err
}
