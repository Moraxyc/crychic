// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package hicli

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

func TestFillPrevContentFromReplacesState(t *testing.T) {
	const room id.RoomID = "!room:example.org"
	sqlDB, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "hicli.db"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h := New(db, nil, zerolog.Nop(), make([]byte, 32), func(any) {})
	ctx := t.Context()
	if err := h.DB.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.DB.Room.CreateRow(ctx, room); err != nil {
		t.Fatal(err)
	}
	for _, old := range []*database.Event{
		{ID: "$alice", RoomID: room, Sender: "@alice:example.org", Type: event.StateMember.Type, StateKey: ptr.Ptr("@alice:example.org"),
			Content: json.RawMessage(`{"membership":"join","displayname":"Alice"}`), Unsigned: json.RawMessage(`{}`)},
		{ID: "$bob", RoomID: room, Sender: "@bob:example.org", Type: event.StateMember.Type, StateKey: ptr.Ptr("@bob:example.org"),
			Content: json.RawMessage(`{"membership":"join","displayname":"Bob"}`), Unsigned: json.RawMessage(`{}`)},
		{ID: "$topic", RoomID: room, Sender: "@alice:example.org", Type: event.StateTopic.Type, StateKey: ptr.Ptr("@alice:example.org"),
			Content: json.RawMessage(`{"topic":"hi"}`), Unsigned: json.RawMessage(`{}`)},
	} {
		if _, err := h.DB.Event.Upsert(ctx, old); err != nil {
			t.Fatal(err)
		}
	}

	rename := func(replaces id.EventID) *event.Event {
		return &event.Event{
			ID: "$new", RoomID: room, Sender: "@alice:example.org", Type: event.StateMember,
			StateKey: ptr.Ptr("@alice:example.org"),
			Content:  event.Content{VeryRaw: json.RawMessage(`{"membership":"join","displayname":"Alicia"}`)},
			Unsigned: event.Unsigned{ReplacesState: replaces},
		}
	}

	evt := rename("$alice")
	if err := h.fillPrevContent(ctx, evt); err != nil {
		t.Fatal(err)
	}
	if evt.Unsigned.PrevContent == nil || string(evt.Unsigned.PrevContent.VeryRaw) != `{"membership":"join","displayname":"Alice"}` {
		t.Fatalf("prev_content = %v", evt.Unsigned.PrevContent)
	}

	for _, replaces := range []id.EventID{"$bob", "$topic", "$missing"} {
		evt := rename(replaces)
		if err := h.fillPrevContent(ctx, evt); err != nil {
			t.Fatal(err)
		}
		if evt.Unsigned.PrevContent != nil {
			t.Fatalf("replaces_state %s filled prev_content from another state slot: %s", replaces, evt.Unsigned.PrevContent.VeryRaw)
		}
	}
}
