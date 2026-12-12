// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// uiaPrompt is the authentication step of a dialog whose request the server
// guards with user-interactive authentication. It starts empty, so the first
// attempt goes out without auth; the server's answer then decides whether the
// dialog asks for the password or a step in the browser.
type uiaPrompt struct {
	need     *core.Signal[*matrix.UIARequiredError]
	password *core.Signal[string]
}

func newUIAPrompt(cx *core.Scope) uiaPrompt {
	return uiaPrompt{
		need:     core.NewSignal[*matrix.UIARequiredError](cx, nil),
		password: core.NewSignal(cx, ""),
	}
}

func (p uiaPrompt) reset() {
	p.need.Set(nil)
	p.password.Set("")
}

// usesPassword reports whether the server asked for the password.
func (p uiaPrompt) usesPassword() bool {
	n := p.need.Get()
	return n != nil && n.PasswordFlow
}

// usesBrowser reports whether the server asked for a step in the browser.
func (p uiaPrompt) usesBrowser() bool {
	n := p.need.Get()
	return n != nil && !n.PasswordFlow
}

// auth returns what the next attempt answers the server with: nil before it
// asked, or the session and password after. ok is false while the password
// it asked for is still empty.
func (p uiaPrompt) auth() (auth *matrix.UIAuth, ok bool) {
	n := p.need.Get()
	if n == nil {
		return nil, true
	}
	auth = &matrix.UIAuth{Session: n.Session}
	if n.PasswordFlow {
		auth.Password = p.password.Get()
		if auth.Password == "" {
			return nil, false
		}
	}
	return auth, true
}

// handle takes the result of an attempt. It returns true when err asked for
// authentication, in which case the prompt shows the step to take and
// errText says whether the previous answer was refused.
func (p uiaPrompt) handle(cx *core.Scope, err error, errText *core.Signal[string]) bool {
	var need *matrix.UIARequiredError
	if !errors.As(err, &need) {
		return false
	}
	p.need.Set(need)
	p.password.Set("")
	if need.Rejected {
		errText.Set(locales.AuthFailed(cx))
	} else {
		errText.Set("")
	}
	return true
}

// uiaPromptView shows the step the server asked for: a password entry that
// submits with Enter, or a row that opens the browser fallback. passwordLabel
// names the entry when "Password" alone would be ambiguous, or is nil.
func (a *App) uiaPromptView(cx *core.Scope, p uiaPrompt, passwordLabel func() string, submit func()) core.Node {
	if passwordLabel == nil {
		passwordLabel = func() string { return locales.AuthPassword(cx) }
	}
	openFallback := func() {
		n := p.need.GetUntracked()
		if n == nil || a.matrix == nil {
			return
		}
		cx.OpenURL(a.matrix.UIAFallbackURL(n.NextStage, n.Session), nil)
	}
	return core.Group{
		core.Show{
			When: p.usesPassword,
			Then: func(cx *core.Scope) core.Node {
				return a.adwBoxedList(cx, a.adwEntryRowFunc(cx,
					passwordLabel, nil, p.password, true, submit))
			},
		},
		core.Show{
			When: p.usesBrowser,
			Then: func(cx *core.Scope) core.Node {
				return a.adwBoxedList(cx, a.adwActionRowFunc(cx,
					func() string { return locales.AuthBrowser(cx) },
					func() string { return locales.AuthBrowserDesc(cx) },
					a.adwExternalLinkIcon(), openFallback))
			},
		},
	}
}
