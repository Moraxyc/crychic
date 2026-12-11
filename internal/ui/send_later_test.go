// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestSendLaterDefault(t *testing.T) {
	loc := time.FixedZone("UTC+9", 9*3600)
	at := func(h, m int) time.Time { return time.Date(2026, 3, 14, h, m, 0, 0, loc) }
	tests := []struct {
		now      time.Time
		maxDelay time.Duration
		want     time.Time
	}{
		{at(12, 0), 0, at(13, 0)},
		{at(12, 2), 0, at(13, 5)},
		{at(12, 2).Add(30 * time.Second), 0, at(13, 5)},
		{at(23, 58), 0, time.Date(2026, 3, 15, 1, 0, 0, 0, loc)},
		{at(12, 0), 30 * time.Minute, at(12, 30)},
		{at(12, 0), 7 * 24 * time.Hour, at(13, 0)},
	}
	for _, tt := range tests {
		if got := sendLaterDefault(tt.now, tt.maxDelay); !got.Equal(tt.want) {
			t.Errorf("sendLaterDefault(%v, %v) = %v, want %v", tt.now, tt.maxDelay, got, tt.want)
		}
	}
}

func TestSendLaterAtAndCheck(t *testing.T) {
	loc := time.FixedZone("UTC+9", 9*3600)
	now := time.Date(2026, 3, 14, 12, 0, 0, 0, loc)
	day := base.DateValue{Start: base.NewDate(2026, 3, 15, base.TimeOfDay{})}
	got := sendLaterAt(day, base.TimeOfDay{Hour: 9, Minute: 30, Second: 59}, loc)
	if want := time.Date(2026, 3, 15, 9, 30, 0, 0, loc); !got.Equal(want) {
		t.Fatalf("sendLaterAt = %v, want %v", got, want)
	}
	if !sendLaterAt(base.DateValue{}, base.TimeOfDay{Hour: 9}, loc).IsZero() {
		t.Error("no day should give no time")
	}

	support := matrix.DelayedEventsSupport{API: matrix.DelayedEventsStable, MaxDelay: 24 * time.Hour, MaxScheduled: 5}
	tests := []struct {
		name string
		at   time.Time
		want error
	}{
		{"unset", time.Time{}, matrix.ErrScheduleTimePassed},
		{"now", now, matrix.ErrScheduleTimePassed},
		{"past", now.Add(-time.Minute), matrix.ErrScheduleTimePassed},
		{"within the limit", now.Add(24 * time.Hour), nil},
		{"past the limit", now.Add(24*time.Hour + time.Minute), matrix.ErrDelayTooLarge},
	}
	for _, tt := range tests {
		if err := checkSendLater(tt.at, now, support); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestSendLaterDayDisabled(t *testing.T) {
	loc := time.FixedZone("UTC+9", 9*3600)
	now := time.Date(2026, 3, 14, 23, 0, 0, 0, loc)
	day := func(d int) time.Time { return base.NewDate(2026, 3, d, base.TimeOfDay{}) }
	tests := []struct {
		day      time.Time
		maxDelay time.Duration
		want     bool
	}{
		{day(13), 0, true},
		{day(14), 0, false},
		{day(30), 0, false},
		// Two hours from 23:00 reaches into the next day.
		{day(15), 2 * time.Hour, false},
		{day(16), 2 * time.Hour, true},
	}
	for _, tt := range tests {
		if got := sendLaterDayDisabled(tt.day, now, tt.maxDelay); got != tt.want {
			t.Errorf("day %v, max %v: disabled = %v, want %v", tt.day.Format("Jan 2"), tt.maxDelay, got, tt.want)
		}
	}
}

type scheduleCall struct {
	room id.RoomID
	text string
	rel  matrix.Relation
	at   time.Time
}

func TestSendLaterSchedulesDraft(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	support := matrix.DelayedEventsSupport{}
	a.serverCapsFn = func() matrix.ServerCapabilities {
		return matrix.ServerCapabilities{Loaded: true, DelayedEvents: support}
	}
	calls := make(chan scheduleCall, 2)
	results := make(chan error, 2)
	a.scheduleTextFn = func(_ context.Context, roomID id.RoomID, text string, rel matrix.Relation, _ []*event.BeeperLinkPreview, at time.Time) error {
		calls <- scheduleCall{roomID, text, rel, at}
		return <-results
	}
	app.Clock.SetWallTime(jumpDateWallTime)
	reply := &state.ReplyRef{EventID: "$m", Sender: "@alice:example.org"}
	a.composer.text.Set("see you")
	a.composer.replyTo.Set(reply)
	app.Advance(0)

	// Without homeserver support the send button has no menu.
	if a.canSendLater(a.composer) {
		t.Fatal("send later offered without homeserver support")
	}

	support = matrix.DelayedEventsSupport{API: matrix.DelayedEventsStable, MaxDelay: 7 * 24 * time.Hour, MaxScheduled: 10}
	a.composer.text.Set("see you ")
	// The capabilities arrive with a store change.
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	if !a.canSendLater(a.composer) {
		t.Fatalf("cannot send later: text %q room %q", a.composer.text.Get(), a.selectedRoom.Get())
	}
	app.RightClick("label:Send message")
	app.Advance(0)
	app.Press("text:Send Later…")
	app.Advance(0)
	app.Find("id:send-later")
	want := time.Date(2026, 3, 14, 13, 0, 0, 0, jumpDateWallTime.Location())
	app.Find("text:" + locales.In("en").SendLaterSummary(want))

	// A refused schedule keeps the dialog and the draft.
	app.Press("text:Schedule")
	c := <-calls
	if c.room != "!r1:example.org" || c.text != "see you" || c.rel.ReplyTo != reply || !c.at.Equal(want) {
		t.Fatalf("schedule call = %+v, want see you in !r1 replying to $m at %v", c, want)
	}
	results <- matrix.ErrTooManyScheduled
	waitUntil(t, app, "error", func() bool {
		return app.Exists("text:Could not schedule the message: You have scheduled as many messages as your homeserver allows")
	})
	if a.composer.text.Get() != "see you " || a.composer.replyTo.Get() != reply {
		t.Fatal("a failed schedule changed the draft")
	}

	app.Press("text:Schedule")
	<-calls
	results <- nil
	waitUntil(t, app, "dialog closed", func() bool { return a.sendLaterTarget.Get() == nil })
	if a.composer.text.Get() != "" || a.composer.replyTo.Get() != nil {
		t.Fatalf("draft = %q reply %v after scheduling, want both cleared", a.composer.text.Get(), a.composer.replyTo.Get())
	}
}

func TestCanSendLater(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")
	a.serverCapsFn = func() matrix.ServerCapabilities {
		return matrix.ServerCapabilities{Loaded: true, DelayedEvents: matrix.DelayedEventsSupport{API: matrix.DelayedEventsStable, MaxScheduled: 1}}
	}
	tests := []struct {
		text    string
		editing bool
		want    bool
	}{
		{"hello", false, true},
		{"   ", false, false},
		{"/me waves", false, false},
		{"//not a command", false, true},
		{"hello", true, false},
	}
	for _, tt := range tests {
		a.composer.text.Set(tt.text)
		if tt.editing {
			a.composer.editing.Set(&state.EditRef{EventID: "$e", OrigBody: "x"})
		} else {
			a.composer.editing.Set(nil)
		}
		app.Advance(0)
		if got := a.canSendLater(a.composer); got != tt.want {
			t.Errorf("text %q editing %v: canSendLater = %v, want %v", tt.text, tt.editing, got, tt.want)
		}
	}
}
