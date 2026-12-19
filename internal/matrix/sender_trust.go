// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// sendKeysMinTrust withholds room keys (m.unverified) from devices their owner
// has not cross-signed, per MSC4153. Devices signed by a changed identity are
// still cross-signed and keep receiving keys.
const sendKeysMinTrust = id.TrustStateCrossSignedUntrusted

// sendKeysMinTrustFor maps the NeverSendToUnverifiedDevices preference to the
// mautrix SendKeysMinTrust threshold. Off restores mautrix's default full send.
func sendKeysMinTrustFor(neverUnverified bool) id.TrustState {
	if !neverUnverified {
		return id.TrustStateUnset
	}
	return sendKeysMinTrust
}

// shareKeysMinTrust is the least trust an own device needs for this one to
// answer its room key requests with the sessions it holds. The homeserver
// lists the account's devices, so a device it adds must not receive history:
// only devices the user cross-signed do, whatever NeverSendToUnverifiedDevices
// says about new room keys. Other users' requests keep mautrix's
// recipient-list check.
const shareKeysMinTrust = id.TrustStateCrossSignedTOFU

// applySendKeysTrust sets the send threshold from the preference, and the
// share threshold with it, in one place so the subscribe path cannot drift
// from startup.
func (s *Service) applySendKeysTrust(neverUnverified bool) {
	if s.client == nil {
		return
	}
	s.client.SetSendKeysTrust(sendKeysMinTrustFor(neverUnverified), shareKeysMinTrust)
}

// rotateOutboundSessionsForTrustChange drops stored outbound Megolm
// sessions so the next send in each encrypted room creates a fresh session
// and shares it under the new thresholds. Sessions already shared under the
// old threshold would otherwise keep withholding keys indefinitely, since
// ShareGroupSession short-circuits on shared, unexpired sessions.
func (s *Service) rotateOutboundSessionsForTrustChange(ctx context.Context) {
	if s.client == nil {
		return
	}
	rotated, err := s.client.RotateSharedOutboundGroupSessions(ctx)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to list rooms for outbound session rotation")
		return
	}
	if rotated > 0 {
		s.log.Info().Int("rooms", rotated).Msg("Rotated outbound sessions after key-sharing preference change")
	}
}

type sessionTrust struct {
	insecure bool
	sharedBy id.UserID
}

type roomSession struct {
	room    id.RoomID
	session id.SessionID
}

func (s *Service) messageTrust(ev *database.Event) sessionTrust {
	if ev.Type != event.EventEncrypted.Type || ev.MegolmSessionID == "" || len(ev.Decrypted) == 0 || s.client == nil || s.client.Crypto == nil {
		return sessionTrust{}
	}
	key := roomSession{ev.RoomID, ev.MegolmSessionID}
	s.mu.Lock()
	info, ok := s.senderInsecure.get(ev.Sender, key)
	s.mu.Unlock()
	if ok {
		return info
	}
	ctx := context.Background()
	mach := s.client.Crypto
	sess, err := mach.CryptoStore.GetGroupSession(ctx, ev.RoomID, ev.MegolmSessionID)
	if err != nil || sess == nil {
		return sessionTrust{}
	}
	info.sharedBy = bundleSender(sess)
	trust, ok := resolveSessionTrust(ctx, mach, sess, ev.Sender)
	if ok {
		info.insecure = insecureSenderTrust(trust)
		s.mu.Lock()
		s.senderInsecure.put(ev.Sender, key, info)
		s.mu.Unlock()
	}
	return info
}

func bundleSender(sess *crypto.InboundGroupSession) id.UserID {
	if sess.KeySource == id.KeySourceBundle {
		return sess.SourceUser
	}
	return ""
}

type senderTrustCache map[id.UserID]map[roomSession]sessionTrust

func (c senderTrustCache) get(sender id.UserID, key roomSession) (sessionTrust, bool) {
	info, ok := c[sender][key]
	return info, ok
}

func (c senderTrustCache) put(sender id.UserID, key roomSession, info sessionTrust) {
	if c[sender] == nil {
		c[sender] = make(map[roomSession]sessionTrust)
	}
	c[sender][key] = info
}

func (c senderTrustCache) invalidate(users []id.UserID) {
	for _, u := range users {
		delete(c, u)
	}
}

// refreshSenderTrust re-evaluates loaded messages from users whose device
// lists changed. hicli only marks those users outdated during sync and fetches
// their keys later, so the keys are fetched first; otherwise the stale trust
// would be cached again.
func (s *Service) refreshSenderTrust(ctx context.Context, users []id.UserID) {
	client := s.client
	if client == nil || client.DB == nil {
		return
	}
	if err := client.FetchKeysForOutdatedUsers(ctx); err != nil {
		s.log.Warn().Err(err).Msg("Failed to fetch changed device lists")
	}
	if ownUser := s.selfUserID(); ownUser != "" && slices.Contains(users, ownUser) {
		s.refreshOwnTrustChain(ctx, client, ownUser)
	}
	s.mu.Lock()
	s.senderInsecure.invalidate(users)
	s.mu.Unlock()

	affected := make(map[id.UserID]bool, len(users))
	for _, u := range users {
		affected[u] = true
	}
	var rowIDs []database.EventRowID
	rooms := make(map[id.RoomID]bool)
	collect := func(roomID id.RoomID, msgs []*state.Message) {
		for _, m := range msgs {
			if affected[m.Sender] && m.RowID != 0 && !m.IsRedacted {
				rowIDs = append(rowIDs, database.EventRowID(m.RowID))
				rooms[roomID] = true
			}
		}
	}
	s.store.WithRLock(func(st *state.Store) {
		for roomID, msgs := range st.Timelines {
			collect(roomID, msgs)
		}
		for roomID, ft := range st.FocusedTimelines {
			if ft != nil {
				collect(roomID, ft.Messages)
			}
		}
	})
	if len(rowIDs) == 0 {
		return
	}
	evts, err := s.client.DB.Event.GetByRowIDs(ctx, rowIDs...)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to load events for sender trust refresh")
		return
	}
	next := make(map[database.EventRowID]sessionTrust, len(evts))
	for _, ev := range evts {
		next[ev.RowID] = s.messageTrust(ev)
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		for roomID := range rooms {
			if st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
				return applySessionTrust(msgs, next)
			}) {
				changed = true
			}
		}
	})
	if changed {
		s.notify()
	}
}

func applySessionTrust(msgs []*state.Message, next map[database.EventRowID]sessionTrust) bool {
	changed := false
	for _, m := range msgs {
		if v, ok := next[database.EventRowID(m.RowID)]; ok && (m.SenderDeviceInsecure != v.insecure || m.KeySharedBy != v.sharedBy) {
			m.SenderDeviceInsecure = v.insecure
			m.KeySharedBy = v.sharedBy
			changed = true
		}
	}
	return changed
}

// resolveSessionTrust mirrors OlmMachine.DecryptMegolmEvent's trust
// resolution. ok is false when the sending device is unknown, so
// the result is not cached before the device list arrives.
func resolveSessionTrust(ctx context.Context, mach *crypto.OlmMachine, sess *crypto.InboundGroupSession, sender id.UserID) (trust id.TrustState, ok bool) {
	if sess.KeySource == id.KeySourceBackup || sess.KeySource == id.KeySourceImport {
		return id.TrustStateBackup, true
	}
	senderKey, forwarded := sessionOriginKey(sess)
	if own := mach.OwnIdentity(); !forwarded && own != nil && senderKey == own.IdentityKey && sess.SigningKey == own.SigningKey {
		return id.TrustStateVerified, true
	}
	device, err := mach.CryptoStore.FindDeviceByKey(ctx, sender, senderKey)
	if err != nil || device == nil {
		return id.TrustStateUnset, false
	}
	if !forwarded && device.SigningKey != sess.SigningKey {
		return id.TrustStateDeviceKeyMismatch, true
	}
	trust, err = mach.ResolveTrustContext(ctx, device)
	if err != nil {
		return id.TrustStateUnset, false
	}
	return trust, true
}

// sessionOriginKey returns the identity key of the device that created the
// session, following the forwarding chain to its last hop.
func sessionOriginKey(sess *crypto.InboundGroupSession) (id.SenderKey, bool) {
	chain := sess.ForwardingChains
	if len(chain) == 0 || (len(chain) == 1 && chain[0] == sess.SenderKey.String()) {
		return sess.SenderKey, false
	}
	return id.SenderKey(chain[len(chain)-1]), true
}

// insecureSenderTrust treats key-backup sessions as secure: their trust
// level only says the key came from backup, not anything about the sender.
func insecureSenderTrust(t id.TrustState) bool {
	return t != id.TrustStateBackup && t < sendKeysMinTrust
}
