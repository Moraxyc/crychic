// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// uiaPrompt asks for the user-interactive authentication a request needs:
// the account password, or a stage the user finishes in the browser. It
// holds no request of its own, so any dialog can retry its request with
// answer once the server asked.
type uiaPrompt struct {
	app      *App
	need     *core.Signal[*matrix.UIARequiredError]
	password *core.Signal[string]
}

func (a *App) newUIAPrompt(cx *core.Scope) *uiaPrompt {
	return &uiaPrompt{
		app:      a,
		need:     core.NewSignal[*matrix.UIARequiredError](cx, nil),
		password: core.NewSignal(cx, ""),
	}
}

func (p *uiaPrompt) reset() {
	p.need.Set(nil)
	p.password.Set("")
}

// usePassword reports whether the server asked for the account password.
func (p *uiaPrompt) usePassword() bool {
	u := p.need.Get()
	return u != nil && u.PasswordFlow
}

// useBrowser reports whether the server asked for a stage in the browser.
func (p *uiaPrompt) useBrowser() bool {
	u := p.need.Get()
	return u != nil && !u.PasswordFlow
}

// answer returns the auth to retry the request with: nil before the server
// asked, and ok false while the password it asked for is still empty.
func (p *uiaPrompt) answer() (auth *matrix.UIAuth, ok bool) {
	u := p.need.Get()
	switch {
	case u == nil:
		return nil, true
	case u.PasswordFlow && p.password.Get() == "":
		return nil, false
	}
	return u.Answer(p.password.Get()), true
}

// handle shows the authentication err asks for. It returns false for any
// other error, and the message to show when the server refused the
// previous answer.
func (p *uiaPrompt) handle(cx *core.Scope, err error) (handled bool, message string) {
	var need *matrix.UIARequiredError
	if !errors.As(err, &need) {
		return false, ""
	}
	p.need.Set(need)
	p.password.Set("")
	if need.Rejected {
		return true, locales.AuthRejected(cx)
	}
	return true, ""
}

// view shows the password row or the browser row once the server asked.
// submit runs when the user presses Enter in the password row.
func (p *uiaPrompt) view(cx *core.Scope, submit func()) core.Node {
	a := p.app
	openPage := func() {
		u := p.need.GetUntracked()
		if u == nil || a.matrix == nil {
			return
		}
		cx.OpenURL(a.matrix.UIAPageURL(u), nil)
	}
	return core.Show{
		When: func() bool { return p.need.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				core.Show{
					When: p.usePassword,
					Then: func(cx *core.Scope) core.Node {
						return a.adwBoxedList(cx, a.adwEntryRowFunc(cx,
							func() string { return locales.AuthPassword(cx) }, nil,
							p.password, true, submit))
					},
				},
				core.Show{
					When: p.useBrowser,
					Then: func(cx *core.Scope) core.Node {
						return a.adwBoxedList(cx, a.adwActionRowFunc(cx,
							func() string { return locales.AuthBrowser(cx) },
							func() string { return locales.AuthBrowserDesc(cx) },
							a.adwExternalLinkIcon(), openPage))
					},
				},
			}}
		},
	}
}
