// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"cmp"
	"slices"
	"time"

	"maunium.net/go/mautrix/id"
)

// ScheduledMessage is a text message the homeserver holds to send later
// (MSC4140). Text is what the user typed, so it can go back to the composer.
type ScheduledMessage struct {
	DelayID   id.DelayID
	RoomID    id.RoomID
	Text      string
	Formatted bool
	// ThreadRoot is the thread the message goes into, if any.
	ThreadRoot id.EventID
	// ReplyTo and ReplySender name the message it replies to, if any.
	ReplyTo     id.EventID
	ReplySender id.UserID
	SendAt      time.Time
	// Failed means the homeserver tried to send it and could not.
	Failed bool
}

// PutScheduledLocked adds msg to its room's scheduled messages, replacing
// the one with the same delay ID, keeping them in send order. The caller
// holds the write lock.
func (s *Store) PutScheduledLocked(msg ScheduledMessage) {
	if msg.RoomID == "" || msg.DelayID == "" {
		return
	}
	list := slices.DeleteFunc(s.Scheduled[msg.RoomID], func(m ScheduledMessage) bool { return m.DelayID == msg.DelayID })
	list = append(list, msg)
	slices.SortStableFunc(list, func(a, b ScheduledMessage) int {
		if c := a.SendAt.Compare(b.SendAt); c != 0 {
			return c
		}
		return cmp.Compare(a.DelayID, b.DelayID)
	})
	s.Scheduled[msg.RoomID] = list
}

// RemoveScheduledLocked drops the scheduled message delayID from roomID and
// reports whether it was there. The caller holds the write lock.
func (s *Store) RemoveScheduledLocked(roomID id.RoomID, delayID id.DelayID) bool {
	list := s.Scheduled[roomID]
	n := len(list)
	list = slices.DeleteFunc(list, func(m ScheduledMessage) bool { return m.DelayID == delayID })
	if len(list) == n {
		return false
	}
	if len(list) == 0 {
		delete(s.Scheduled, roomID)
	} else {
		s.Scheduled[roomID] = list
	}
	return true
}
