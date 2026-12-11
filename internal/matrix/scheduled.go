// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// Scheduled messages are text messages the homeserver holds as MSC4140
// delayed events. The homeserver can look one up by delay ID but cannot list
// them, so this account keeps its own record of what it scheduled.

func ensureScheduledSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS crychic_scheduled_messages (
			delay_id     TEXT PRIMARY KEY,
			room_id      TEXT NOT NULL,
			text         TEXT NOT NULL,
			formatted    INTEGER NOT NULL,
			thread_root  TEXT NOT NULL DEFAULT '',
			reply_to     TEXT NOT NULL DEFAULT '',
			reply_sender TEXT NOT NULL DEFAULT '',
			send_at      INTEGER NOT NULL,
			failed       INTEGER NOT NULL DEFAULT 0
		);
	`)
	return err
}

func saveScheduledDB(ctx context.Context, db *sql.DB, msg state.ScheduledMessage) error {
	if db == nil || msg.DelayID == "" || msg.RoomID == "" {
		return nil
	}
	_, err := db.ExecContext(ctx,
		`INSERT INTO crychic_scheduled_messages (delay_id, room_id, text, formatted, thread_root, reply_to, reply_sender, send_at, failed)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(delay_id) DO UPDATE SET
		   room_id = excluded.room_id,
		   text = excluded.text,
		   formatted = excluded.formatted,
		   thread_root = excluded.thread_root,
		   reply_to = excluded.reply_to,
		   reply_sender = excluded.reply_sender,
		   send_at = excluded.send_at,
		   failed = excluded.failed`,
		string(msg.DelayID), string(msg.RoomID), msg.Text, msg.Formatted, string(msg.ThreadRoot),
		string(msg.ReplyTo), string(msg.ReplySender), msg.SendAt.UnixMilli(), msg.Failed,
	)
	return err
}

func deleteScheduledDB(ctx context.Context, db *sql.DB, delayID id.DelayID) error {
	if db == nil || delayID == "" {
		return nil
	}
	_, err := db.ExecContext(ctx, `DELETE FROM crychic_scheduled_messages WHERE delay_id = ?`, string(delayID))
	return err
}

func loadScheduledDB(ctx context.Context, db *sql.DB) ([]state.ScheduledMessage, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx,
		`SELECT delay_id, room_id, text, formatted, thread_root, reply_to, reply_sender, send_at, failed
		 FROM crychic_scheduled_messages`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []state.ScheduledMessage
	for rows.Next() {
		var delayID, roomID, threadRoot, replyTo, replySender string
		var msg state.ScheduledMessage
		var sendAt int64
		if err := rows.Scan(&delayID, &roomID, &msg.Text, &msg.Formatted, &threadRoot, &replyTo, &replySender, &sendAt, &msg.Failed); err != nil {
			return nil, err
		}
		msg.DelayID = id.DelayID(delayID)
		msg.RoomID = id.RoomID(roomID)
		msg.ThreadRoot = id.EventID(threadRoot)
		msg.ReplyTo = id.EventID(replyTo)
		msg.ReplySender = id.UserID(replySender)
		msg.SendAt = time.UnixMilli(sendAt)
		out = append(out, msg)
	}
	return out, rows.Err()
}

// loadScheduledMessages puts the scheduled messages saved for this account
// into the store.
func (s *Service) loadScheduledMessages(ctx context.Context) {
	msgs, err := loadScheduledDB(ctx, s.sqlDB)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to load scheduled messages")
		return
	}
	if len(msgs) == 0 {
		return
	}
	s.store.WithLock(func(st *state.Store) {
		for _, msg := range msgs {
			st.PutScheduledLocked(msg)
		}
	})
	s.armScheduledCheck(0)
}

// composeScheduledContent finishes a message for a delayed send the way
// hicli finishes one it sends now: the relation goes on it, the mentions are
// merged in without the own user, and link previews are bundled. Edits are
// never scheduled, so a replace relation is not expected here.
func composeScheduledContent(base *event.MessageEventContent, relatesTo *event.RelatesTo, mentions *event.Mentions, previews []*event.BeeperLinkPreview, self id.UserID) *event.MessageEventContent {
	content := *base
	if content.Mentions == nil {
		content.Mentions = &event.Mentions{}
	} else {
		copied := *content.Mentions
		copied.UserIDs = append([]id.UserID(nil), copied.UserIDs...)
		content.Mentions = &copied
	}
	if mentions != nil {
		content.Mentions.Room = content.Mentions.Room || mentions.Room
		for _, userID := range mentions.UserIDs {
			if userID != self {
				content.Mentions.Add(userID)
			}
		}
	}
	content.BeeperLinkPreviews = previews
	content.RelatesTo = relatesTo
	return &content
}

// ScheduleText asks the homeserver to send a text message into roomID at
// sendAt, built exactly as SendText would build it now. In an encrypted
// room the message is encrypted now, so only those who could read a message
// sent now can read it when it arrives.
func (s *Service) ScheduleText(ctx context.Context, roomID id.RoomID, text string, rel Relation, formatted bool, previews []*event.BeeperLinkPreview, sendAt time.Time) error {
	if s == nil || s.client == nil {
		return ErrClientUnavailable
	}
	support := s.ServerCapabilities().DelayedEvents
	if !support.Available() {
		return ErrDelayedEventsUnsupported
	}
	delay := time.Until(sendAt)
	if delay <= 0 {
		return ErrScheduleTimePassed
	}
	if !support.AllowsDelay(delay) {
		return ErrDelayTooLarge
	}
	base, relatesTo, mentions := s.buildTextMessage(ctx, roomID, text, rel, formatted)
	if base == nil {
		return nil
	}
	content := composeScheduledContent(base, relatesTo, mentions, previews, s.client.Account.UserID)
	evtType, payload, err := s.encryptForRoom(ctx, roomID, event.EventMessage, content)
	if err != nil {
		return err
	}
	msg := state.ScheduledMessage{
		RoomID:     roomID,
		Text:       text,
		Formatted:  formatted,
		ThreadRoot: rel.Thread,
	}
	if rel.ReplyTo != nil {
		msg.ReplyTo = rel.ReplyTo.EventID
		msg.ReplySender = rel.ReplyTo.Sender
	}
	return s.scheduleMessage(ctx, support.API, msg, evtType, payload, delay)
}

// encryptForRoom returns the event type and content to send content of
// evtType into roomID with: encrypted when the room is.
func (s *Service) encryptForRoom(ctx context.Context, roomID id.RoomID, evtType event.Type, content any) (event.Type, any, error) {
	room, err := s.client.DB.Room.Get(ctx, roomID)
	if err != nil {
		return evtType, nil, fmt.Errorf("failed to get room metadata: %w", err)
	} else if room == nil {
		return evtType, nil, errors.New("unknown room")
	}
	if room.EncryptionEvent == nil {
		return evtType, content, nil
	}
	encrypted, err := s.client.Encrypt(ctx, room, evtType, content)
	if err != nil {
		return evtType, nil, fmt.Errorf("failed to encrypt event: %w", err)
	}
	return event.EventEncrypted, encrypted, nil
}

// scheduleMessage schedules payload as evtType after delay and records msg,
// which describes it, under the delay ID the homeserver returns.
func (s *Service) scheduleMessage(ctx context.Context, api DelayedEventsAPI, msg state.ScheduledMessage, evtType event.Type, payload any, delay time.Duration) error {
	txnID := "crychic-delay-" + s.client.Client.TxnID()
	delayID, err := scheduleDelayedEvent(ctx, s.client.Client, api, msg.RoomID, evtType, payload, delay, txnID)
	if err != nil {
		return err
	}
	msg.DelayID = delayID
	msg.SendAt = time.Now().Add(delay)
	if err := saveScheduledDB(ctx, s.sqlDB, msg); err != nil {
		// The message is still scheduled; only its record will not outlive
		// this run.
		s.log.Warn().Err(err).Str("delay_id", string(delayID)).Msg("Failed to save scheduled message")
	}
	s.store.WithLock(func(st *state.Store) { st.PutScheduledLocked(msg) })
	s.notify()
	s.armScheduledCheck(0)
	return nil
}
