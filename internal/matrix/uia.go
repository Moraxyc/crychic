// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// UIAuth answers the server's user-interactive authentication. Password is
// empty after the user completed a stage in the browser, which leaves only
// the session to send.
type UIAuth struct {
	Session  string
	Password string
}

// UIARequiredError means the server wants the user to authenticate before
// it carries out the request.
type UIARequiredError struct {
	Session string
	// PasswordFlow is true when a password alone completes authentication.
	PasswordFlow bool
	// NextStage is the first incomplete stage of the first flow, which the
	// browser fallback completes when PasswordFlow is false.
	NextStage mautrix.AuthType
	// Rejected is true when the server refused the previous attempt, such as
	// a wrong password.
	Rejected bool
}

func (e *UIARequiredError) Error() string { return "authentication required" }

// uiaPasswordAuth is the m.login.password stage. mautrix.ReqUIAuthLogin only
// has the deprecated top-level user field, so the spec's identifier is sent here.
type uiaPasswordAuth struct {
	mautrix.BaseAuthData
	Identifier mautrix.UserIdentifier `json:"identifier"`
	Password   string                 `json:"password"`
}

// uiaSessionAuth answers after the user completed a stage in the browser.
// The spec lets the type be left out then, and servers such as Synapse
// reject the empty type mautrix.BaseAuthData would send.
type uiaSessionAuth struct {
	Session string `json:"session"`
}

// authData is the auth object of a request answering auth for userID, or
// nil to start authentication.
func (auth *UIAuth) authData(userID id.UserID) any {
	switch {
	case auth == nil:
		return nil
	case auth.Password != "":
		return &uiaPasswordAuth{
			BaseAuthData: mautrix.BaseAuthData{Type: mautrix.AuthTypePassword, Session: auth.Session},
			Identifier:   mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: string(userID)},
			Password:     auth.Password,
		}
	default:
		return &uiaSessionAuth{Session: auth.Session}
	}
}

// uiaRequest is a POST to url behind user-interactive authentication. body
// builds the request from its auth object. Without auth, or when auth is not
// enough, it returns a *UIARequiredError.
func uiaRequest(ctx context.Context, cli *mautrix.Client, userID id.UserID, url string, auth *UIAuth, body func(auth any) any, resp any) error {
	// mautrix's endpoint helpers drop the 401 body, which holds the UIA flows.
	content, err := cli.MakeFullRequest(ctx, mautrix.FullRequest{
		Method:           http.MethodPost,
		URL:              url,
		RequestJSON:      body(auth.authData(userID)),
		ResponseJSON:     resp,
		SensitiveContent: true,
	})
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || !httpErr.IsStatus(http.StatusUnauthorized) {
		return err
	}
	var uia mautrix.RespUserInteractive
	if json.Unmarshal(content, &uia) != nil || len(uia.Flows) == 0 {
		return err
	}
	return newUIARequiredError(&uia, auth != nil)
}

func newUIARequiredError(uia *mautrix.RespUserInteractive, retried bool) *UIARequiredError {
	out := &UIARequiredError{Session: uia.Session, Rejected: retried && uia.ErrCode != ""}
	for _, flow := range uia.Flows {
		if len(flow.Stages) == 1 && flow.Stages[0] == mautrix.AuthTypePassword {
			out.PasswordFlow = true
		}
	}
	for _, stage := range uia.Flows[0].Stages {
		if !slices.Contains(uia.Completed, string(stage)) {
			out.NextStage = stage
			break
		}
	}
	return out
}

// UIAFallbackURL returns the browser page that completes one authentication
// stage for session.
func (s *Service) UIAFallbackURL(stage mautrix.AuthType, session string) string {
	if s.client == nil || s.client.Client == nil {
		return ""
	}
	return s.client.Client.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "auth", stage, "fallback", "web"}, map[string]string{"session": session})
}
