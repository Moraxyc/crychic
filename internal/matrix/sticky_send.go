// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// featureStickyEvents is how /versions advertises MSC4354.
var featureStickyEvents = mautrix.UnstableFeature{UnstableFlag: "org.matrix.msc4354"}

// SendStickyEvent sends a message event that the homeserver keeps
// delivering to the room's joined members for duration, capped at
// event.MaxStickyDuration (an hour); keeping a value longer means sending it
// again. In an encrypted room the event is encrypted, and its sticky object
// stays outside the payload for the homeserver to read. It returns
// ErrStickyUnsupported when the homeserver does not advertise MSC4354, which
// would otherwise send the event as a plain one.
func (s *Service) SendStickyEvent(ctx context.Context, roomID id.RoomID, evtType string, content any, duration time.Duration) (id.EventID, error) {
	if duration <= 0 {
		return "", ErrInvalidStickyDuration
	}
	if s.client == nil || s.client.Client == nil {
		return "", ErrClientUnavailable
	}
	if versions := s.client.Client.SpecVersions; versions != nil && !versions.Supports(featureStickyEvents) {
		return "", ErrStickyUnsupported
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	return s.client.API.SendStickyEvent(ctx, &jsoncmd.SendStickyEventParams{
		RoomID:         roomID,
		EventType:      event.Type{Type: evtType, Class: event.MessageEventType},
		Content:        raw,
		StickyDuration: jsontime.MS(min(duration, event.MaxStickyDuration)),
	})
}
