// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

const (
	localSearchDebounce  = 150 * time.Millisecond
	serverSearchDebounce = 400 * time.Millisecond
)

// messageSearch searches messages within the rooms returned by scope (or every
// joined room when scope is unfiltered) as its query changes: stored messages
// after a short pause in typing, server messages after a longer one. Hits from
// the last query stay until those of the next arrive, so the list does not
// empty and refill on every key. An empty query lists recent mentions while
// mentions reports true, and nothing otherwise.
type messageSearch struct {
	hits    *core.Signal[[]state.SearchHit]
	loading *core.Signal[bool]
	errText *core.Signal[string]
	// next continues the server's results, "" when there are no more.
	next *core.Signal[string]

	run  func(from string)
	stop func() bool
}

func (a *App) newMessageSearch(cx *core.Scope, scope func() messageScope, sender func() id.UserID, query func() string, server func() bool, active func() bool) *messageSearch {
	m := &messageSearch{
		hits:    core.NewSignalFunc[[]state.SearchHit](cx, nil, nil),
		loading: core.NewSignal(cx, false),
		errText: core.NewSignal(cx, ""),
		next:    core.NewSignal(cx, ""),
	}
	var gen uint64
	var cancel context.CancelFunc
	cx.Cleanup(func() {
		if m.stop != nil {
			m.stop()
		}
		if cancel != nil {
			cancel()
		}
	})
	fetch := func(q string, roomIDs []id.RoomID, fromSender id.UserID, onServer bool, from string, myGen uint64) {
		if a.matrix == nil {
			m.loading.Set(false)
			return
		}
		if cancel != nil {
			cancel()
		}
		ctx, c := context.WithCancel(context.Background())
		cancel = c
		m.loading.Set(true)
		svc := a.matrix
		go func() {
			search := svc.SearchLocal
			if q != "" && onServer {
				search = svc.SearchServer
			}
			page, err := search(ctx, q, roomIDs, fromSender, from)
			cx.Post(func() {
				if gen != myGen {
					return
				}
				m.loading.Set(false)
				if err != nil {
					m.errText.Set(locales.ModalSearchFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
					return
				}
				m.errText.Set("")
				hits, next := page.Hits, page.NextBatch
				if from != "" {
					hits = append(append([]state.SearchHit(nil), m.hits.GetUntracked()...), hits...)
				}
				m.hits.Set(hits)
				m.next.Set(next)
			})
		}()
	}
	cx.Effect(func() {
		isActive := active == nil || active()
		q := strings.TrimSpace(query())
		sc := scope()
		var fromSender id.UserID
		if sender != nil {
			fromSender = sender()
		}
		onServer := server()
		cx.Untrack(func() {
			if m.stop != nil {
				m.stop()
				m.stop = nil
			}
			gen++
			myGen := gen
			m.next.Set("")
			if !isActive || (q == "" && fromSender == "") || (sc.filtered && len(sc.rooms) == 0) {
				if cancel != nil {
					cancel()
					cancel = nil
				}
				m.run = nil
				m.hits.Set(nil)
				m.errText.Set("")
				m.loading.Set(false)
				return
			}
			rooms := sc.rooms
			m.run = func(from string) { fetch(q, rooms, fromSender, onServer, from, myGen) }
			if q == "" {
				m.run("")
				return
			}
			m.loading.Set(true)
			delay := localSearchDebounce
			if onServer {
				delay = serverSearchDebounce
			}
			m.stop = cx.AfterFunc(delay, func() {
				m.stop = nil
				m.run("")
			})
		})
	})
	return m
}

// more loads the next page of hits.
func (m *messageSearch) more() {
	if from := m.next.GetUntracked(); from != "" && !m.loading.GetUntracked() && m.run != nil {
		m.run(from)
	}
}

// openSearchHit shows the message h found in its room.
func (a *App) openSearchHit(h state.SearchHit) {
	a.navigateRoom(h.RoomID)
	if h.EventID != "" {
		a.jumpToMessage(h.RoomID, h.EventID)
	}
}

// searchHitSpans is the text of h, with the words searched for in the
// primary text color and semibold.
func (a *App) searchHitSpans(h state.SearchHit) []core.Span {
	if len(h.Snippet) == 0 {
		return []core.Span{{Content: h.Body}}
	}
	spans := make([]core.Span, 0, len(h.Snippet))
	for _, p := range h.Snippet {
		span := core.Span{Content: p.Text}
		if p.Hit {
			span.StyleFunc = func() core.Style {
				return core.Style{FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
			}
		}
		spans = append(spans, span)
	}
	return spans
}

// searchHitRow shows a message found by a search: its sender and time over
// its text, and its room when the scope spans multiple rooms.
func (a *App) searchHitRow(cx *core.Scope, item func() state.SearchHit, withRoom func() bool) core.Node {
	header := []core.Node{
		core.Text{
			ContentFunc: func() string { return item().SenderName },
			MaxLines:    1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
			},
		},
	}
	header = append(header, core.Show{When: withRoom, Then: func(*core.Scope) core.Node {
		return core.Text{
			ContentFunc: func() string { return item().RoomName },
			MaxLines:    1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(12), Color: a.roles().TextMuted}
			},
		}
	}})
	header = append(header,
		core.View{Style: core.Style{FlexGrow: 1}},
		core.Text{
			ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().Timestamp) },
			MaxLines:    1,
			StyleFunc: func() core.Style {
				return core.Style{FlexShrink: core.NoShrink, FontSize: uiPt(11.5), Color: a.roles().TextMuted}
			},
		},
	)
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: uiPt(10), FlexGrow: 1, MinWidth: core.Pt(0)},
		Children: []core.Node{
			a.adwAvatar(cx,
				func() id.ContentURIString { return item().SenderAvatarMXC },
				func() string { return item().SenderAbbr },
				func() int { return item().SenderColorIdx },
				uiPt(32), uiPt(999), uiPt(13)),
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(3)},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
						Children: header,
					},
					core.Text{
						SpansFunc:     func() []core.Span { return a.searchHitSpans(item()) },
						MaxLines:      8,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
						},
					},
				},
			},
		},
	}
}
