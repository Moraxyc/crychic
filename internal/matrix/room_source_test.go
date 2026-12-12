// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"
)

func TestRoomSourceFrom(t *testing.T) {
	state := func(typ, stateKey, content string) *database.Event {
		return &database.Event{ID: id.EventID("$" + typ + stateKey), Type: typ, StateKey: &stateKey, Content: json.RawMessage(content)}
	}
	src := roomSourceFrom([]*database.Event{
		state("m.room.member", "@a:big.org", `{"membership":"join"}`),
		state("m.room.member", "@b:big.org", `{"membership":"join"}`),
		state("m.room.member", "@c:small.org", `{"membership":"join"}`),
		state("m.room.member", "@d:gone.org", `{"membership":"leave"}`),
		state("m.room.canonical_alias", "", `{"alias":"#room:small.org","alt_aliases":["#room:alias.org"]}`),
		state("m.room.name", "", `{"name":"Room"}`),
		state("m.room.create", "", `{}`),
		{ID: "$message", Type: "m.room.message", Content: json.RawMessage(`{}`)},
	})
	want := &RoomSource{
		Servers: []RoomServer{
			{Name: "big.org", Joined: 2},
			{Name: "small.org", Joined: 1, Alias: true},
			{Name: "alias.org", Alias: true},
		},
		State: []RoomStateEntry{
			{Type: "m.room.canonical_alias", EventID: "$m.room.canonical_alias"},
			{Type: "m.room.create", EventID: "$m.room.create"},
			{Type: "m.room.name", EventID: "$m.room.name"},
		},
		Members: 4,
	}
	if !reflect.DeepEqual(src, want) {
		t.Fatalf("room source = %+v, want %+v", src, want)
	}
}

func TestMessageSourceShowsStateKey(t *testing.T) {
	s := &Service{eventCache: newEventLRU(8)}
	stateKey := ""
	s.eventCache.Put(1, &database.Event{
		RowID: 1, ID: "$name", RoomID: "!room:x.org", Sender: "@alice:x.org", Type: "m.room.name",
		StateKey: &stateKey, Content: json.RawMessage(`{"name":"Room"}`),
	})
	src := s.GetMessageSource(context.Background(), "!room:x.org", "$name")
	if src == nil || !strings.Contains(src.OriginalJSON, `"state_key": ""`) {
		t.Fatalf("source = %+v, want the state key", src)
	}
}

func TestMessageSourceShowsStickyDuration(t *testing.T) {
	s := &Service{eventCache: newEventLRU(8)}
	s.eventCache.Put(1, &database.Event{
		RowID: 1, ID: "$member", RoomID: "!room:x.org", Sender: "@alice:x.org", Type: "m.room.encrypted",
		DecryptedType: "m.rtc.member", Content: json.RawMessage(`{"algorithm":"m.megolm.v1.aes-sha2"}`),
		Decrypted: json.RawMessage(`{"sticky_key":"LAPTOP"}`), StickyDuration: jsontime.MS(10 * time.Minute),
	})
	s.eventCache.Put(2, &database.Event{
		RowID: 2, ID: "$plain", RoomID: "!room:x.org", Sender: "@alice:x.org", Type: "m.room.message",
		Content: json.RawMessage(`{"body":"hi"}`),
	})
	const want = `"msc4354_sticky": {
    "duration_ms": 600000
  }`
	src := s.GetMessageSource(context.Background(), "!room:x.org", "$member")
	if src == nil || !strings.Contains(src.OriginalJSON, want) || !strings.Contains(src.DecryptedJSON, want) {
		t.Fatalf("source = %+v, want the sticky duration in both envelopes", src)
	}
	src = s.GetMessageSource(context.Background(), "!room:x.org", "$plain")
	if src == nil || strings.Contains(src.OriginalJSON, "msc4354_sticky") {
		t.Fatalf("source = %+v, want no sticky object on a plain event", src)
	}
}
