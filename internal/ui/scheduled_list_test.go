// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestFormatScheduledWhen(t *testing.T) {
	msgs := locales.In("en")
	now := jumpDateWallTime // Saturday 14 March 2026, 12:00 UTC+9
	loc := now.Location()
	tests := []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 3, 14, 18, 30, 0, 0, loc), msgs.ScheduledWhenToday(time.Date(2026, 3, 14, 18, 30, 0, 0, loc))},
		{time.Date(2026, 3, 15, 9, 0, 0, 0, loc), msgs.ScheduledWhenTomorrow(time.Date(2026, 3, 15, 9, 0, 0, 0, loc))},
		{time.Date(2026, 3, 17, 9, 0, 0, 0, loc), msgs.ScheduledWhenDate(time.Date(2026, 3, 17, 9, 0, 0, 0, loc))},
		// 16:00 UTC on the 14th is already the 15th in UTC+9.
		{time.Date(2026, 3, 14, 16, 0, 0, 0, time.UTC), msgs.ScheduledWhenTomorrow(time.Date(2026, 3, 15, 1, 0, 0, 0, loc))},
	}
	for _, tt := range tests {
		if got := formatScheduledWhen(msgs, tt.at, now); got != tt.want {
			t.Errorf("formatScheduledWhen(%v) = %q, want %q", tt.at, got, tt.want)
		}
	}
}

type scheduledActionCall struct {
	action  scheduledAction
	room    id.RoomID
	delayID id.DelayID
}

func TestScheduledListManagesMessages(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	app.Clock.SetWallTime(jumpDateWallTime)
	const room = id.RoomID("!r1:example.org")
	loc := jumpDateWallTime.Location()
	calls := make(chan scheduledActionCall, 4)
	results := make(chan error, 4)
	a.scheduledActionFn = func(_ context.Context, action scheduledAction, roomID id.RoomID, delayID id.DelayID) error {
		calls <- scheduledActionCall{action, roomID, delayID}
		return <-results
	}
	// forget stands in for the service dropping a record and notifying.
	forget := func(delayID id.DelayID) {
		a.store.WithLock(func(st *state.Store) { st.RemoveScheduledLocked(room, delayID) })
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
		app.Advance(0)
	}
	a.store.WithLock(func(st *state.Store) {
		st.PutScheduledLocked(state.ScheduledMessage{DelayID: "d1", RoomID: room, Text: "lunch?", SendAt: time.Date(2026, 3, 14, 13, 0, 0, 0, loc)})
		st.PutScheduledLocked(state.ScheduledMessage{DelayID: "d2", RoomID: room, Text: "oops", ReplyTo: "$m", ReplySender: "@alice:example.org", SendAt: time.Date(2026, 3, 14, 11, 0, 0, 0, loc), Failed: true})
		st.PutScheduledLocked(state.ScheduledMessage{DelayID: "d3", RoomID: room, Text: "in thread", ThreadRoot: "$t", SendAt: time.Date(2026, 3, 15, 9, 0, 0, 0, loc)})
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)

	// The main composer counts its own room's messages, not the thread's.
	app.Find("text:2 scheduled messages")
	app.Find("text:· 1 could not be sent")

	app.Press("id:scheduled-bar")
	app.Advance(0)
	app.Find("id:scheduled-list")
	app.Find("text:lunch?")
	app.Find("text:" + locales.In("en").ScheduledWhenToday(time.Date(2026, 3, 14, 13, 0, 0, 0, loc)))
	app.Find("text:Could not be sent")
	if app.Exists("text:in thread") {
		t.Fatal("the main composer's list shows a thread's scheduled message")
	}

	app.Press("label:Send Now")
	if c := <-calls; c != (scheduledActionCall{scheduledSendNow, room, "d1"}) {
		t.Fatalf("send now call = %+v", c)
	}
	results <- nil
	forget("d1")
	waitUntil(t, app, "sent message gone", func() bool { return !app.Exists("text:lunch?") })
	app.Find("text:1 scheduled message")

	// Editing never overwrites a draft.
	a.composer.text.Set("half typed")
	app.Advance(0)
	app.Press("label:Edit")
	app.Advance(0)
	if got := a.toastText.GetUntracked(); got != "Send or clear your draft before editing a scheduled message" {
		t.Fatalf("toast = %q", got)
	}
	select {
	case c := <-calls:
		t.Fatalf("edit with a draft called %+v", c)
	default:
	}

	// A failed message goes back to the composer, reply and all, and the
	// list closes with its last message.
	a.composer.text.Set("")
	app.Advance(0)
	app.Press("label:Edit")
	if c := <-calls; c != (scheduledActionCall{scheduledDismiss, room, "d2"}) {
		t.Fatalf("edit call = %+v", c)
	}
	results <- nil
	forget("d2")
	waitUntil(t, app, "draft restored", func() bool { return a.composer.text.Get() == "oops" })
	if r := a.composer.replyTo.Get(); r == nil || r.EventID != "$m" {
		t.Fatalf("reply after edit = %+v, want $m", r)
	}
	waitUntil(t, app, "list closed", func() bool { return a.scheduledListTarget.Get() == nil })
	if app.Exists("id:scheduled-bar") {
		t.Fatal("bar still shown with no scheduled messages in the room")
	}
}

func TestScheduledEditKeepsMessageWhenCancelFails(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	app.Clock.SetWallTime(jumpDateWallTime)
	const room = id.RoomID("!r1:example.org")
	a.scheduledActionFn = func(context.Context, scheduledAction, id.RoomID, id.DelayID) error {
		return context.DeadlineExceeded
	}
	a.store.WithLock(func(st *state.Store) {
		st.PutScheduledLocked(state.ScheduledMessage{DelayID: "d1", RoomID: room, Text: "later", SendAt: jumpDateWallTime.Add(time.Hour)})
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	app.Press("id:scheduled-bar")
	app.Advance(0)
	app.Press("label:Edit")
	waitUntil(t, app, "error toast", func() bool {
		return a.toastText.GetUntracked() != ""
	})
	if a.composer.text.Get() != "" {
		t.Fatalf("draft = %q after a failed cancel, want it left empty", a.composer.text.Get())
	}
	if a.scheduledListTarget.Get() == nil {
		t.Fatal("list closed after a failed cancel")
	}
}
