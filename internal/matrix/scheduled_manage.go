// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// SendScheduledNow asks the homeserver to send the scheduled message delayID
// in roomID right away.
func (s *Service) SendScheduledNow(ctx context.Context, roomID id.RoomID, delayID id.DelayID) error {
	return s.finishScheduled(ctx, roomID, delayID, event.DelayActionSend)
}

// CancelScheduled asks the homeserver not to send the scheduled message
// delayID in roomID.
func (s *Service) CancelScheduled(ctx context.Context, roomID id.RoomID, delayID id.DelayID) error {
	return s.finishScheduled(ctx, roomID, delayID, event.DelayActionCancel)
}

// DismissScheduled forgets the scheduled message delayID in roomID without
// asking the homeserver, for one it could not send.
func (s *Service) DismissScheduled(ctx context.Context, roomID id.RoomID, delayID id.DelayID) {
	s.forgetScheduled(ctx, roomID, delayID)
}

func (s *Service) finishScheduled(ctx context.Context, roomID id.RoomID, delayID id.DelayID, action event.DelayAction) error {
	if s == nil || s.client == nil {
		return ErrClientUnavailable
	}
	api := s.ServerCapabilities().DelayedEvents.API
	err := updateDelayedEvent(ctx, s.client.Client, api, delayID, action)
	if err != nil && !errors.Is(err, ErrDelayedEventNotFound) && !errors.Is(err, ErrDelayedEventFinalised) {
		// The message may still be scheduled, so keep it.
		return err
	}
	// Done, or nothing is left on the homeserver to act on: either way the
	// record no longer describes a pending message.
	s.forgetScheduled(ctx, roomID, delayID)
	return err
}

// forgetScheduled drops the record of the scheduled message delayID.
func (s *Service) forgetScheduled(ctx context.Context, roomID id.RoomID, delayID id.DelayID) {
	if err := deleteScheduledDB(ctx, s.sqlDB, delayID); err != nil {
		s.log.Warn().Err(err).Str("delay_id", string(delayID)).Msg("Failed to delete scheduled message")
	}
	var removed bool
	s.store.WithLock(func(st *state.Store) { removed = st.RemoveScheduledLocked(roomID, delayID) })
	if removed {
		s.notify()
	}
}
