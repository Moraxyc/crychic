// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"testing"
	"time"

	"maunium.net/go/mautrix/id"
)

func TestScheduledMessagesOrderAndReplace(t *testing.T) {
	s := NewStore()
	base := time.Unix(1000, 0)
	room := id.RoomID("!r:x")
	s.WithLock(func(st *Store) {
		st.PutScheduledLocked(ScheduledMessage{DelayID: "b", RoomID: room, SendAt: base.Add(2 * time.Minute)})
		st.PutScheduledLocked(ScheduledMessage{DelayID: "a", RoomID: room, SendAt: base.Add(time.Minute)})
		st.PutScheduledLocked(ScheduledMessage{DelayID: "c", RoomID: room, SendAt: base.Add(time.Minute)})
		// Replacing keeps one entry and moves it to its new place.
		st.PutScheduledLocked(ScheduledMessage{DelayID: "b", RoomID: room, SendAt: base, Text: "new"})
		// Entries without a room or delay ID are ignored.
		st.PutScheduledLocked(ScheduledMessage{DelayID: "d"})
		st.PutScheduledLocked(ScheduledMessage{RoomID: room})
	})
	got := s.Scheduled[room]
	want := []id.DelayID{"b", "a", "c"}
	if len(got) != len(want) {
		t.Fatalf("got %d messages, want %d", len(got), len(want))
	}
	for i, m := range got {
		if m.DelayID != want[i] {
			t.Errorf("message %d = %s, want %s", i, m.DelayID, want[i])
		}
	}
	if got[0].Text != "new" {
		t.Errorf("replaced message text = %q, want new", got[0].Text)
	}
}

func TestRemoveScheduledLocked(t *testing.T) {
	s := NewStore()
	room := id.RoomID("!r:x")
	s.WithLock(func(st *Store) {
		st.PutScheduledLocked(ScheduledMessage{DelayID: "a", RoomID: room})
		st.PutScheduledLocked(ScheduledMessage{DelayID: "b", RoomID: room})
		if st.RemoveScheduledLocked(room, "missing") {
			t.Error("removed a message that was not there")
		}
		if !st.RemoveScheduledLocked(room, "a") || len(st.Scheduled[room]) != 1 {
			t.Error("did not remove a")
		}
		if !st.RemoveScheduledLocked(room, "b") {
			t.Error("did not remove b")
		}
		if _, ok := st.Scheduled[room]; ok {
			t.Error("empty room entry left behind")
		}
	})
	s.WithLock(func(st *Store) { st.PutScheduledLocked(ScheduledMessage{DelayID: "a", RoomID: room}) })
	s.Clear()
	if len(s.Scheduled) != 0 {
		t.Error("Clear kept scheduled messages")
	}
}
