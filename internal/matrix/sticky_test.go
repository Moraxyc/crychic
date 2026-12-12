// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const stickyRoom = id.RoomID("!sticky:example.org")

var stickyNow = time.UnixMilli(1_757_920_400_000)

func stickyDBEvent(row database.EventRowID, evtID id.EventID, sent time.Time, duration time.Duration, unsigned string) *database.Event {
	return &database.Event{
		RowID: row, ID: evtID, RoomID: stickyRoom, Sender: "@alice:example.org", Type: "m.rtc.member",
		Timestamp: jsontime.UM(sent), Content: json.RawMessage(`{}`), Unsigned: json.RawMessage(unsigned),
		StickyDuration: jsontime.MS(duration),
	}
}

func TestStickyUntil(t *testing.T) {
	sent := stickyNow.Add(-2 * time.Minute)
	ttl := func(ms int64) string { return `{"msc4354_sticky_duration_ttl_ms":` + strconv.FormatInt(ms, 10) + `}` }
	cases := []struct {
		name  string
		evt   *database.Event
		fresh bool
		want  time.Time
	}{
		{
			name:  "fresh uses the remaining time",
			evt:   stickyDBEvent(1, "$a", sent, 10*time.Minute, ttl(7*60_000)),
			fresh: true,
			want:  stickyNow.Add(7 * time.Minute),
		},
		{
			name:  "fresh reads the stable remaining time first",
			evt:   stickyDBEvent(1, "$a", sent, 10*time.Minute, `{"sticky_duration_remaining_ms":60000,"msc4354_sticky_duration_ttl_ms":120000}`),
			fresh: true,
			want:  stickyNow.Add(time.Minute),
		},
		{
			name:  "fresh caps the remaining time at an hour",
			evt:   stickyDBEvent(1, "$a", sent, time.Hour, ttl(5*3_600_000)),
			fresh: true,
			want:  stickyNow.Add(time.Hour),
		},
		{
			name:  "no remaining time means expired",
			evt:   stickyDBEvent(1, "$a", sent, 10*time.Minute, `{}`),
			fresh: true,
		},
		{
			name:  "stored event restarts from its origin timestamp",
			evt:   stickyDBEvent(1, "$a", sent, 10*time.Minute, ttl(1)),
			fresh: false,
			want:  sent.Add(10 * time.Minute),
		},
		{
			name:  "stored event from the future starts now",
			evt:   stickyDBEvent(1, "$a", stickyNow.Add(time.Hour), 10*time.Minute, ttl(600_000)),
			fresh: false,
			want:  stickyNow.Add(10 * time.Minute),
		},
		{
			name: "not sticky",
			evt:  stickyDBEvent(1, "$a", sent, 0, ttl(600_000)), fresh: true,
		},
		{
			name: "soft-failed",
			evt:  stickyDBEvent(1, "$a", sent, 10*time.Minute, `{"msc4354_sticky_duration_ttl_ms":600000,"io.element.synapse.soft_failed":true}`), fresh: true,
		},
		{
			name: "spam",
			evt:  stickyDBEvent(1, "$a", sent, 10*time.Minute, `{"msc4354_sticky_duration_ttl_ms":600000,"io.element.synapse.policy_server_spammy":true}`), fresh: true,
		},
		{
			name: "redacted",
			evt: func() *database.Event {
				evt := stickyDBEvent(1, "$a", sent, 10*time.Minute, ttl(600_000))
				evt.RedactedBy = "$redaction"
				return evt
			}(),
			fresh: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stickyUntil(tc.evt, stickyNow, tc.fresh); !got.Equal(tc.want) {
				t.Fatalf("stickyUntil = %v, want %v", got, tc.want)
			}
		})
	}
}

func stickyIDs(evts []StickyEvent) []id.EventID {
	ids := make([]id.EventID, len(evts))
	for i, e := range evts {
		ids[i] = e.EventID
	}
	return ids
}

func newStickyTestService(now *time.Time) *Service {
	s := &Service{}
	s.sticky.now = func() time.Time { return *now }
	return s
}

func TestStickySyncTracksStickySectionAndTimeline(t *testing.T) {
	now := stickyNow
	s := newStickyTestService(&now)
	ttl := `{"msc4354_sticky_duration_ttl_ms":300000}`
	old := stickyDBEvent(1, "$old", now.Add(-time.Minute), 5*time.Minute, ttl)
	live := stickyDBEvent(2, "$live", now, 5*time.Minute, ttl)
	plain := &database.Event{RowID: 3, ID: "$plain", RoomID: stickyRoom, Sender: "@bob:example.org", Type: "m.room.message", Timestamp: jsontime.UM(now)}
	// Events also lists events only needed for display, such as a reply
	// target; those stay untracked even when sticky.
	replyTarget := stickyDBEvent(4, "$reply-target", now, 5*time.Minute, ttl)
	s.applyStickySync(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{stickyRoom: {
		Events:   []*database.Event{old, live, plain, replyTarget},
		Sticky:   []database.EventRowID{1},
		Timeline: []database.TimelineRowTuple{{Timeline: 10, Event: 2}, {Timeline: 11, Event: 3}},
	}}})

	got, err := s.StickyEvents(context.Background(), stickyRoom)
	if err != nil {
		t.Fatal(err)
	}
	if want := []id.EventID{"$old", "$live"}; !slices.Equal(stickyIDs(got), want) {
		t.Fatalf("sticky events = %v, want %v", stickyIDs(got), want)
	}
	if e := got[0]; e.Type != "m.rtc.member" || e.Sender != "@alice:example.org" || e.Duration != 5*time.Minute || !e.ExpiresAt.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("sticky event = %+v", e)
	}

	now = now.Add(5 * time.Minute)
	if got, _ := s.StickyEvents(context.Background(), stickyRoom); len(got) != 0 {
		t.Fatalf("sticky events after expiry = %v, want none", stickyIDs(got))
	}
}

func TestStickySyncForgetsRedactedAndLeftRooms(t *testing.T) {
	now := stickyNow
	s := newStickyTestService(&now)
	ttl := `{"msc4354_sticky_duration_ttl_ms":300000}`
	other := id.RoomID("!other:example.org")
	inOther := stickyDBEvent(5, "$o", now, 5*time.Minute, ttl)
	inOther.RoomID = other
	s.applyStickySync(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
		stickyRoom: {
			Events: []*database.Event{
				stickyDBEvent(1, "$a", now, 5*time.Minute, ttl),
				stickyDBEvent(2, "$b", now, 5*time.Minute, ttl),
				stickyDBEvent(3, "$c", now, 5*time.Minute, ttl),
			},
			Sticky: []database.EventRowID{1, 2, 3},
		},
		other: {Events: []*database.Event{inOther}, Sticky: []database.EventRowID{5}},
	}})

	redactedB := stickyDBEvent(2, "$b", now, 5*time.Minute, ttl)
	redactedB.RedactedBy = "$r2"
	s.applyStickySync(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{stickyRoom: {
		Events: []*database.Event{
			{RowID: 6, ID: "$r1", RoomID: stickyRoom, Type: event.EventRedaction.Type, Content: json.RawMessage(`{"redacts":"$a"}`)},
			redactedB,
		},
	}}})
	if got, _ := s.StickyEvents(context.Background(), stickyRoom); !slices.Equal(stickyIDs(got), []id.EventID{"$c"}) {
		t.Fatalf("sticky events after redactions = %v, want [$c]", stickyIDs(got))
	}

	s.applyStickySync(&jsoncmd.SyncComplete{LeftRooms: []id.RoomID{other}})
	if got, _ := s.StickyEvents(context.Background(), other); len(got) != 0 {
		t.Fatalf("sticky events of a left room = %v, want none", stickyIDs(got))
	}
	s.applyStickySync(&jsoncmd.SyncComplete{ClearState: true})
	if got, _ := s.StickyEvents(context.Background(), stickyRoom); len(got) != 0 {
		t.Fatalf("sticky events after a state reset = %v, want none", stickyIDs(got))
	}
}

func TestStickyEventsHideIgnoredAndFollowDecryption(t *testing.T) {
	now := stickyNow
	s := newStickyTestService(&now)
	ttl := `{"msc4354_sticky_duration_ttl_ms":300000}`
	enc := stickyDBEvent(1, "$enc", now, 5*time.Minute, ttl)
	enc.Type = event.EventEncrypted.Type
	ignored := stickyDBEvent(2, "$ignored", now, 5*time.Minute, ttl)
	ignored.Sender = "@spam:example.org"
	s.applyStickySync(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{stickyRoom: {
		Events: []*database.Event{enc, ignored},
		Sticky: []database.EventRowID{1, 2},
	}}})
	s.ignoredUsers.Store(&map[id.UserID]struct{}{"@spam:example.org": {}})

	got, _ := s.StickyEvents(context.Background(), stickyRoom)
	if len(got) != 1 || got[0].EventID != "$enc" || got[0].Type != event.EventEncrypted.Type || !got[0].Encrypted {
		t.Fatalf("sticky events = %+v, want only the encrypted one", got)
	}
	dec := *enc
	dec.DecryptedType = "m.rtc.member"
	s.sticky.decrypted(&dec)
	if got, _ := s.StickyEvents(context.Background(), stickyRoom); got[0].Type != "m.rtc.member" || !got[0].Encrypted || !got[0].ExpiresAt.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("decrypted sticky event = %+v", got[0])
	}
}

func TestStickySeedKeepsLiveEventsAndYieldsToRedactions(t *testing.T) {
	now := stickyNow
	var tr stickyTracker
	tr.now = func() time.Time { return now }
	live := StickyEvent{RoomID: stickyRoom, EventID: "$live", ExpiresAt: now.Add(time.Minute)}
	tr.put(live)

	need, gen := tr.beginSeed(stickyRoom)
	if !need {
		t.Fatal("unseeded room reported as seeded")
	}
	// A redaction lands while the database read runs.
	tr.remove(stickyRoom, "$gone")
	stored := []StickyEvent{
		{RoomID: stickyRoom, EventID: "$live", ExpiresAt: now.Add(time.Hour)},
		{RoomID: stickyRoom, EventID: "$gone", ExpiresAt: now.Add(time.Hour)},
	}
	tr.finishSeed(stickyRoom, gen, stored)
	if got := stickyIDs(tr.active(stickyRoom, now)); !slices.Equal(got, []id.EventID{"$live"}) {
		t.Fatalf("after an overtaken read = %v, want [$live]", got)
	}

	need, gen = tr.beginSeed(stickyRoom)
	if !need {
		t.Fatal("overtaken read marked the room seeded")
	}
	tr.finishSeed(stickyRoom, gen, stored[:1])
	got := tr.active(stickyRoom, now)
	if len(got) != 1 || !got[0].ExpiresAt.Equal(live.ExpiresAt) {
		t.Fatalf("seed replaced the live event: %+v", got)
	}
	if need, _ := tr.beginSeed(stickyRoom); need {
		t.Fatal("room still needs seeding after a read")
	}
}

func TestStickyEventsReadBackEarlierEventsFromDatabase(t *testing.T) {
	svc := newHicliTestService(t, http.NotFoundHandler())
	ctx := context.Background()
	if err := svc.client.DB.Room.CreateRow(ctx, stickyRoom); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	stored := func(evtID id.EventID, sent time.Time, unsigned string) *database.Event {
		evt := stickyDBEvent(0, evtID, sent, 10*time.Minute, unsigned)
		evt.RowID = 0
		return evt
	}
	for _, evt := range []*database.Event{
		stored("$sticky", now.Add(-2*time.Minute), `{"msc4354_sticky_duration_ttl_ms":600000}`),
		// The homeserver had already stopped counting it as sticky.
		stored("$expired-on-server", now.Add(-2*time.Minute), `{}`),
		stored("$too-old", now.Add(-20*time.Minute), `{"msc4354_sticky_duration_ttl_ms":600000}`),
	} {
		if _, err := svc.client.DB.Event.Insert(ctx, evt); err != nil {
			t.Fatalf("insert %s: %v", evt.ID, err)
		}
	}
	got, err := svc.StickyEvents(ctx, stickyRoom)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(stickyIDs(got), []id.EventID{"$sticky"}) {
		t.Fatalf("sticky events = %v, want [$sticky]", stickyIDs(got))
	}
	if want := now.Add(-2 * time.Minute).Add(10 * time.Minute).Truncate(time.Millisecond); !got[0].ExpiresAt.Equal(want) {
		t.Fatalf("expires at %v, want %v", got[0].ExpiresAt, want)
	}
}

func TestStickyKeyOf(t *testing.T) {
	cases := []struct {
		name string
		evt  database.Event
		want string
	}{
		{name: "stable", evt: database.Event{Type: "m.rtc.member", Content: json.RawMessage(`{"sticky_key":"LAPTOP"}`)}, want: "LAPTOP"},
		{name: "unstable", evt: database.Event{Type: "m.rtc.member", Content: json.RawMessage(`{"msc4354_sticky_key":"PHONE"}`)}, want: "PHONE"},
		{name: "decrypted", evt: database.Event{Type: event.EventEncrypted.Type, DecryptedType: "m.rtc.member", Decrypted: json.RawMessage(`{"sticky_key":"TABLET"}`)}, want: "TABLET"},
		{name: "still encrypted", evt: database.Event{Type: event.EventEncrypted.Type, Content: json.RawMessage(`{"sticky_key":"FAKE"}`)}},
		{name: "not a string", evt: database.Event{Type: "m.rtc.member", Content: json.RawMessage(`{"sticky_key":42}`)}},
		{name: "none", evt: database.Event{Type: "m.rtc.member", Content: json.RawMessage(`{}`)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stickyKeyOf(&tc.evt); got != tc.want {
				t.Fatalf("stickyKeyOf = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCurrentStickyValues(t *testing.T) {
	at := func(evtID id.EventID, sender id.UserID, key string, sent time.Duration, duration time.Duration) StickyEvent {
		return StickyEvent{
			RoomID: stickyRoom, EventID: evtID, Sender: sender, Type: "m.rtc.member", StickyKey: key,
			Timestamp: stickyNow.Add(sent), Duration: duration,
		}
	}
	const alice, bob = id.UserID("@alice:example.org"), id.UserID("@bob:example.org")
	evts := []StickyEvent{
		// A later event with a shorter duration is meant to expire first,
		// so the earlier one keeps the value.
		at("$long", alice, "LAPTOP", 0, 30*time.Minute),
		at("$short", alice, "LAPTOP", time.Minute, 10*time.Minute),
		// Equal intended expiry: the highest event ID wins, whatever the order.
		at("$z-tie", alice, "PHONE", 0, 10*time.Minute),
		at("$a-tie", alice, "PHONE", 0, 10*time.Minute),
		at("$bob", bob, "LAPTOP", 0, 10*time.Minute),
		at("$unkeyed", alice, "", 0, 10*time.Minute),
	}
	want := map[StickyMapKey]id.EventID{
		{Sender: alice, Type: "m.rtc.member", StickyKey: "LAPTOP"}: "$long",
		{Sender: alice, Type: "m.rtc.member", StickyKey: "PHONE"}:  "$z-tie",
		{Sender: bob, Type: "m.rtc.member", StickyKey: "LAPTOP"}:   "$bob",
	}
	reversed := slices.Clone(evts)
	slices.Reverse(reversed)
	for _, order := range [][]StickyEvent{evts, reversed} {
		got := CurrentStickyValues(order)
		if len(got) != len(want) {
			t.Fatalf("current values = %v, want %v", got, want)
		}
		for key, evtID := range want {
			if got[key].EventID != evtID {
				t.Fatalf("current value of %+v = %s, want %s", key, got[key].EventID, evtID)
			}
		}
	}
}

func TestStickyDecryptionFillsInStickyKey(t *testing.T) {
	now := stickyNow
	s := newStickyTestService(&now)
	enc := stickyDBEvent(1, "$enc", now, 5*time.Minute, `{"msc4354_sticky_duration_ttl_ms":300000}`)
	enc.Type = event.EventEncrypted.Type
	s.applyStickySync(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{stickyRoom: {
		Events: []*database.Event{enc}, Sticky: []database.EventRowID{1},
	}}})
	dec := *enc
	dec.DecryptedType, dec.Decrypted = "m.rtc.member", json.RawMessage(`{"sticky_key":"LAPTOP"}`)
	s.sticky.decrypted(&dec)
	got, _ := s.StickyEvents(context.Background(), stickyRoom)
	if len(got) != 1 || got[0].StickyKey != "LAPTOP" || got[0].Type != "m.rtc.member" {
		t.Fatalf("sticky events = %+v, want the decrypted key", got)
	}
}

func TestRoomSourceListsStickyEvents(t *testing.T) {
	svc := newHicliTestService(t, http.NotFoundHandler())
	ctx := context.Background()
	if err := svc.client.DB.Room.CreateRow(ctx, stickyRoom); err != nil {
		t.Fatal(err)
	}
	// With the member list already loaded, the room source reads only the
	// database and asks the homeserver for nothing.
	if err := svc.client.DB.Room.Update(ctx, &database.Room{ID: stickyRoom, HasMemberList: true}); err != nil {
		t.Fatal(err)
	}
	evt := stickyDBEvent(0, "$sticky", time.Now().Add(-time.Minute), 10*time.Minute, `{"msc4354_sticky_duration_ttl_ms":600000}`)
	evt.RowID = 0
	if _, err := svc.client.DB.Event.Insert(ctx, evt); err != nil {
		t.Fatal(err)
	}
	src, err := svc.GetRoomSource(ctx, stickyRoom)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(stickyIDs(src.Sticky), []id.EventID{"$sticky"}) {
		t.Fatalf("room source sticky events = %v, want [$sticky]", stickyIDs(src.Sticky))
	}
}
