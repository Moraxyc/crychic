// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"time"

	"crychic/internal/state"
)

const (
	// scheduledCheckGrace is how long after a message is due it is looked
	// up, giving the homeserver time to send it.
	scheduledCheckGrace = 5 * time.Second
	// scheduledRetryWait is how long to wait before looking again when a
	// look-up failed or the homeserver has not sent a due message yet.
	scheduledRetryWait = time.Minute
	// scheduledLookupTimeout bounds one look-up.
	scheduledLookupTimeout = 20 * time.Second
)

// armScheduledCheck sets the timer that looks up scheduled messages for when
// the next one is due, waiting at least minWait.
func (s *Service) armScheduledCheck(minWait time.Duration) {
	var next time.Time
	s.store.WithRLock(func(st *state.Store) {
		for _, list := range st.Scheduled {
			for _, msg := range list {
				if !msg.Failed && (next.IsZero() || msg.SendAt.Before(next)) {
					next = msg.SendAt
				}
			}
		}
	})
	s.scheduledMu.Lock()
	defer s.scheduledMu.Unlock()
	if s.scheduledTimer != nil {
		s.scheduledTimer.Stop()
		s.scheduledTimer = nil
	}
	if next.IsZero() {
		return
	}
	wait := max(time.Until(next)+scheduledCheckGrace, minWait)
	s.scheduledTimer = time.AfterFunc(wait, s.checkScheduled)
}

// stopScheduledCheck stops the timer armScheduledCheck set.
func (s *Service) stopScheduledCheck() {
	s.scheduledMu.Lock()
	defer s.scheduledMu.Unlock()
	if s.scheduledTimer != nil {
		s.scheduledTimer.Stop()
		s.scheduledTimer = nil
	}
}

// checkScheduled looks up every scheduled message that is due and updates
// its record with what the homeserver did: a sent or cancelled message is
// forgotten, one it could not send is marked failed, and one it delayed
// further moves to its new time.
func (s *Service) checkScheduled() {
	if !s.scheduledChecking.CompareAndSwap(false, true) {
		return
	}
	defer s.scheduledChecking.Store(false)
	caps := s.ServerCapabilities()
	if !caps.Loaded {
		s.armScheduledCheck(scheduledRetryWait)
		return
	}
	if !caps.DelayedEvents.Available() {
		// Nothing can be asked; the records stay for the user to dismiss.
		return
	}
	now := time.Now()
	var due []state.ScheduledMessage
	s.store.WithRLock(func(st *state.Store) {
		for _, list := range st.Scheduled {
			for _, msg := range list {
				if !msg.Failed && !msg.SendAt.After(now) {
					due = append(due, msg)
				}
			}
		}
	})
	retry := false
	for _, msg := range due {
		ctx, cancel := context.WithTimeout(context.Background(), scheduledLookupTimeout)
		status, err := lookupDelayedEvent(ctx, s.client.Client, caps.DelayedEvents.API, msg.DelayID)
		cancel()
		switch {
		case errors.Is(err, ErrDelayedEventNotFound):
			// The homeserver keeps finished events only for a while, so this
			// one was sent or dropped long ago.
			s.forgetScheduled(context.Background(), msg.RoomID, msg.DelayID)
		case err != nil:
			s.log.Debug().Err(err).Str("delay_id", string(msg.DelayID)).Msg("Failed to look up scheduled message")
			retry = true
		default:
			if s.applyScheduledStatus(msg, status, now) {
				retry = true
			}
		}
	}
	var minWait time.Duration
	if retry {
		minWait = scheduledRetryWait
	}
	s.armScheduledCheck(minWait)
}

// applyScheduledStatus updates msg's record with status and reports whether
// msg is due but still waiting on the homeserver.
func (s *Service) applyScheduledStatus(msg state.ScheduledMessage, status DelayedEventStatus, now time.Time) (stillDue bool) {
	ctx := context.Background()
	switch status.Outcome {
	case DelayedEventSent, DelayedEventCancelled:
		s.forgetScheduled(ctx, msg.RoomID, msg.DelayID)
		return false
	case DelayedEventFailed:
		msg.Failed = true
	default:
		if status.SendAt.IsZero() || !status.SendAt.After(now) {
			return true
		}
		msg.SendAt = status.SendAt
	}
	s.updateScheduled(ctx, msg)
	return false
}

// updateScheduled saves msg over the record with the same delay ID, if the
// record is still there.
func (s *Service) updateScheduled(ctx context.Context, msg state.ScheduledMessage) {
	var exists bool
	s.store.WithLock(func(st *state.Store) {
		for _, m := range st.Scheduled[msg.RoomID] {
			if m.DelayID == msg.DelayID {
				exists = true
				st.PutScheduledLocked(msg)
				return
			}
		}
	})
	if !exists {
		// Sent or cancelled from this client meanwhile.
		return
	}
	if err := saveScheduledDB(ctx, s.sqlDB, msg); err != nil {
		s.log.Warn().Err(err).Str("delay_id", string(msg.DelayID)).Msg("Failed to save scheduled message")
	}
	s.notify()
}
