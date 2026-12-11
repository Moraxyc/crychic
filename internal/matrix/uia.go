// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// UIAuth answers a server's user-interactive authentication. Password is
// empty after the user completed Stage in the browser, which leaves only
// the session to send.
type UIAuth struct {
	Session  string
	Stage    mautrix.AuthType
	Password string
}

// UIARequiredError means the server wants the user to authenticate before
// it performs a request.
type UIARequiredError struct {
	Session string
	// PasswordFlow is true when a password alone completes authentication.
	PasswordFlow bool
	// NextStage is the first incomplete stage of the first flow, which the
	// browser completes when PasswordFlow is false.
	NextStage mautrix.AuthType
	// ApprovalURL is the page the server names for NextStage, such as the
	// account management page that approves a cross-signing reset. It is
	// empty when the stage uses the client-server API's fallback page.
	ApprovalURL string
	// Rejected is true when the server refused the previous attempt, such as
	// a wrong password.
	Rejected bool
}

func (e *UIARequiredError) Error() string { return "authentication required" }

// Answer returns the auth that completes e: the password when the server
// takes one, otherwise the stage the user completed in the browser.
func (e *UIARequiredError) Answer(password string) *UIAuth {
	if e.PasswordFlow {
		return &UIAuth{Session: e.Session, Stage: mautrix.AuthTypePassword, Password: password}
	}
	return &UIAuth{Session: e.Session, Stage: e.NextStage}
}

// uiaPasswordAuth is the m.login.password stage. mautrix.ReqUIAuthLogin only
// has the deprecated top-level user field, so the spec's identifier is sent here.
type uiaPasswordAuth struct {
	mautrix.BaseAuthData
	Identifier mautrix.UserIdentifier `json:"identifier"`
	Password   string                 `json:"password"`
}

// uiaSessionAuth reissues a request after the user completed a stage in
// the browser. The spec lets the type be omitted then, and mautrix.BaseAuthData
// would send it empty.
type uiaSessionAuth struct {
	Session string `json:"session"`
}

// authData returns the request's auth dict for userID, or nil for a nil
// auth so the server can say whether it wants any.
func (a *UIAuth) authData(userID id.UserID) any {
	switch {
	case a == nil:
		return nil
	case a.Password != "":
		return &uiaPasswordAuth{
			BaseAuthData: mautrix.BaseAuthData{Type: mautrix.AuthTypePassword, Session: a.Session},
			Identifier:   mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: string(userID)},
			Password:     a.Password,
		}
	case a.Stage == mautrix.AuthTypeOAuth:
		// Some servers, such as Continuwuity, want the type with the session.
		return &mautrix.BaseAuthData{Type: mautrix.AuthTypeOAuth, Session: a.Session}
	default:
		return &uiaSessionAuth{Session: a.Session}
	}
}

// uiaRequired turns a 401 response whose body lists UIA flows into a
// *UIARequiredError, and returns any other err unchanged. retried says
// whether the request carried auth.
func uiaRequired(err error, content []byte, retried bool) error {
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || !httpErr.IsStatus(http.StatusUnauthorized) {
		return err
	}
	var uia mautrix.RespUserInteractive
	if json.Unmarshal(content, &uia) != nil || len(uia.Flows) == 0 {
		return err
	}
	return newUIARequiredError(&uia, retried)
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
	if params, ok := uia.Params[out.NextStage].(map[string]any); ok {
		out.ApprovalURL, _ = params["url"].(string)
	}
	return out
}

// UIAPageURL returns the page where the user completes e's next stage.
func (s *Service) UIAPageURL(e *UIARequiredError) string {
	if e == nil {
		return ""
	} else if e.ApprovalURL != "" {
		return e.ApprovalURL
	} else if s.client == nil || s.client.Client == nil {
		return ""
	}
	return s.client.Client.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "auth", e.NextStage, "fallback", "web"}, map[string]string{"session": e.Session})
}
