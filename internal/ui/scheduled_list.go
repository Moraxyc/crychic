// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// scheduledAction is what the user asks of a scheduled message.
type scheduledAction int

const (
	// scheduledSendNow has the homeserver send it at once.
	scheduledSendNow scheduledAction = iota
	// scheduledCancel has the homeserver drop it.
	scheduledCancel
	// scheduledDismiss forgets one the homeserver could not send.
	scheduledDismiss
)

// scheduledListRequest names the scheduled messages the list dialog shows:
// those a composer would post into one room and thread.
type scheduledListRequest struct {
	cs   *composerState
	room id.RoomID
}

func (a *App) actOnScheduled(ctx context.Context, action scheduledAction, roomID id.RoomID, delayID id.DelayID) error {
	if a.scheduledActionFn != nil {
		return a.scheduledActionFn(ctx, action, roomID, delayID)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	switch action {
	case scheduledSendNow:
		return a.matrix.SendScheduledNow(ctx, roomID, delayID)
	case scheduledCancel:
		return a.matrix.CancelScheduled(ctx, roomID, delayID)
	default:
		a.matrix.DismissScheduled(ctx, roomID, delayID)
		return nil
	}
}

// scheduledFor returns the messages scheduled in room that a composer for
// thread posts, in send order.
func (a *App) scheduledFor(room id.RoomID, thread id.EventID) []state.ScheduledMessage {
	_ = a.rev.Get()
	if room == "" || a.store == nil {
		return nil
	}
	var out []state.ScheduledMessage
	a.store.WithRLock(func(st *state.Store) {
		for _, m := range st.Scheduled[room] {
			if m.ThreadRoot == thread {
				out = append(out, m)
			}
		}
	})
	return out
}

// countScheduled returns how many of msgs are scheduled and how many of
// them the homeserver could not send.
func countScheduled(msgs []state.ScheduledMessage) (total, failed int) {
	for _, m := range msgs {
		if m.Failed {
			failed++
		}
	}
	return len(msgs), failed
}

// formatScheduledWhen says when a message is due, in now's time zone:
// today, tomorrow, or on a date.
func formatScheduledWhen(msgs locales.Messages, at, now time.Time) string {
	at = at.In(now.Location())
	y, m, d := at.Date()
	ny, nm, nd := now.Date()
	if y == ny && m == nm && d == nd {
		return msgs.ScheduledWhenToday(at)
	}
	ty, tm, td := now.AddDate(0, 0, 1).Date()
	if y == ty && m == tm && d == td {
		return msgs.ScheduledWhenTomorrow(at)
	}
	return msgs.ScheduledWhenDate(at)
}

// scheduledBar sits at the top of the composer card while cs's room and
// thread have scheduled messages; pressing it lists them.
func (a *App) scheduledBar(cx *core.Scope, cs *composerState) core.Node {
	msgs := func() []state.ScheduledMessage {
		return a.scheduledFor(a.selectedRoom.Get(), cs.threadRoot())
	}
	return core.Show{
		When: func() bool { return len(msgs()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID:    "scheduled-bar",
				LabelFunc: func() string { return locales.ChatScheduledShow(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.ChatScheduledShow(cx) }),
				OnPress: func(core.PressEvent) {
					if rid := a.selectedRoom.Get(); rid != "" {
						a.scheduledListTarget.Set(&scheduledListRequest{cs: cs, room: rid})
					}
				},
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         8,
						Padding:     edgesXY(12, 7),
						Background:  p.SidebarBG,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
						Cursor:      core.CursorPointer,
						Hover:       &core.Style{Background: p.HoverBG},
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.Clock(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext0}
						},
					},
					core.Text{
						ContentFunc: func() string {
							total, _ := countScheduled(msgs())
							return locales.ChatScheduledCount(cx, total)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{FlexShrink: core.NoShrink, FontSize: 12.5, Color: a.palette().Subtext0}
						},
					},
					core.Show{
						When: func() bool {
							_, failed := countScheduled(msgs())
							return failed > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID: "scheduled-bar-failed",
								ContentFunc: func() string {
									_, failed := countScheduled(msgs())
									return "· " + locales.ChatScheduledFailedCount(cx, failed)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12.5, Color: a.palette().Red}
								},
							}
						},
					},
					core.View{Style: core.Style{FlexGrow: 1}},
					core.Icon{
						SVG: lucide.ChevronRight(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext0}
						},
					},
				},
			}
		},
	}
}

// editScheduled puts a scheduled message back in its composer to change it:
// the homeserver drops it first, so it can't go out twice. A draft in the
// composer is never overwritten.
func (a *App) editScheduled(cx *core.Scope, req *scheduledListRequest, m state.ScheduledMessage, busy *core.Signal[id.DelayID]) {
	cs := req.cs
	if strings.TrimSpace(cs.text.Get()) != "" || cs.editing.Get() != nil {
		a.showToast(locales.ScheduledEditDraftBusy(cx))
		return
	}
	restore := func() {
		a.scheduledListTarget.Set(nil)
		if a.selectedRoom.Get() != req.room || strings.TrimSpace(cs.text.Get()) != "" || cs.editing.Get() != nil {
			return
		}
		cs.text.Set(m.Text)
		cs.dismissedPreview.Set("")
		if m.ReplyTo == "" {
			cs.replyTo.Set(nil)
			return
		}
		ref := &state.ReplyRef{EventID: m.ReplyTo, Sender: m.ReplySender}
		if target, ok := a.resolveReplyTargetMessage(req.room, ref); ok {
			a.startReplyToMessage(cs, target)
			return
		}
		cs.replyTo.Set(ref)
	}
	if m.Failed {
		// The homeserver no longer holds it; forget it and edit the text.
		a.runScheduledAction(cx, scheduledDismiss, req.room, m.DelayID, busy, restore)
		return
	}
	a.runScheduledAction(cx, scheduledCancel, req.room, m.DelayID, busy, restore)
}

// runScheduledAction asks for action on one message off the UI thread and
// runs then once it succeeded, or shows why it didn't.
func (a *App) runScheduledAction(cx *core.Scope, action scheduledAction, room id.RoomID, delayID id.DelayID, busy *core.Signal[id.DelayID], then func()) {
	if busy.Get() != "" {
		return
	}
	busy.Set(delayID)
	go func() {
		err := a.actOnScheduled(context.Background(), action, room, delayID)
		cx.Post(func() {
			busy.Set("")
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					a.showToast(locales.ScheduledActionFailed(cx, formatMatrixError(locales.For(cx), err)))
				}
				return
			}
			if then != nil {
				then()
			}
		})
	}()
}

func (a *App) scheduledListDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal[id.DelayID](cx, "")
	msgs := func() []state.ScheduledMessage {
		req := a.scheduledListTarget.Get()
		if req == nil {
			return nil
		}
		return a.scheduledFor(req.room, req.cs.threadRoot())
	}
	// The dialog goes away with the last message it lists.
	cx.Effect(func() {
		if a.scheduledListTarget.Get() != nil && len(msgs()) == 0 {
			cx.Untrack(func() { a.scheduledListTarget.Set(nil) })
		}
	})
	closeDialog := func() { a.scheduledListTarget.Set(nil) }
	// Actions report back on the dialog's scope: a row's goes away as soon
	// as its message leaves the store, which may be before the answer.
	dialogCx := cx

	row := func(cx *core.Scope, msgAt func() state.ScheduledMessage, _ func() int) core.Node {
		act := func(action scheduledAction) func() {
			return func() {
				if req := a.scheduledListTarget.Get(); req != nil {
					a.runScheduledAction(dialogCx, action, req.room, msgAt().DelayID, busy, nil)
				}
			}
		}
		edit := func() {
			if req := a.scheduledListTarget.Get(); req != nil {
				a.editScheduled(dialogCx, req, msgAt(), busy)
			}
		}
		return core.View{
			TestID: "scheduled-row",
			StyleFunc: func() core.Style {
				p := a.palette()
				st := core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          8,
					Padding:      edgesXY(10, 8),
					CornerRadius: 8,
					Background:   p.SidebarBG,
				}
				if busy.Get() == msgAt().DelayID {
					st.Opacity = core.Alpha(0.5)
				}
				return st
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
					Children: []core.Node{
						core.Text{
							TestID: "scheduled-when",
							ContentFunc: func() string {
								m := msgAt()
								if m.Failed {
									return locales.ScheduledFailed(cx)
								}
								return formatScheduledWhen(locales.For(cx), m.SendAt, cx.WallTime())
							},
							MaxLines: 1,
							StyleFunc: func() core.Style {
								p := a.palette()
								c := p.Subtext0
								if msgAt().Failed {
									c = p.Red
								}
								return core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: c}
							},
						},
						core.Text{
							ContentFunc: func() string { return formatRoomSubtitle(msgAt().Text) },
							MaxLines:    2,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13.5, Color: a.palette().Text}
							},
						},
					},
				},
				core.Show{
					When: func() bool { return !msgAt().Failed },
					Then: func(cx *core.Scope) core.Node {
						return a.adwIconButtonFunc(cx, lucide.Send, func() string { return locales.ScheduledSendNow(cx) }, nil, act(scheduledSendNow))
					},
				},
				a.adwIconButtonFunc(cx, lucide.Pencil, func() string { return locales.ScheduledEdit(cx) }, nil, edit),
				core.Show{
					When: func() bool { return !msgAt().Failed },
					Then: func(cx *core.Scope) core.Node {
						return a.adwIconButtonFunc(cx, lucide.Ban, func() string { return locales.ScheduledCancel(cx) }, nil, act(scheduledCancel))
					},
					Else: func(cx *core.Scope) core.Node {
						return a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.ScheduledRemove(cx) }, nil, act(scheduledDismiss))
					},
				},
			},
		}
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.scheduledListTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ScheduledTitle(cx) },
		Width:     420,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(420)},
				Children: []core.Node{
					core.View{
						TestID: "scheduled-list",
						Style:  core.Style{Padding: core.All(12), Gap: 6},
						Children: []core.Node{
							core.Each(msgs, func(m state.ScheduledMessage) id.DelayID { return m.DelayID }, row),
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closeDialog),
		},
	})
}
