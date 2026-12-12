// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
)

func TestRoomDetailsListsServersAndState(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	a, app := newServerSettingsTestApp(t, func(_ context.Context, serverName string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{ServerName: serverName, Remote: serverName != ""}, nil
	})
	a.getRoomSourceFn = func(_ context.Context, roomID id.RoomID) (*matrix.RoomSource, error) {
		if roomID != room {
			t.Errorf("room source requested for %s", roomID)
		}
		return &matrix.RoomSource{
			Servers: []matrix.RoomServer{
				{Name: "example.org", Joined: 2},
				{Name: "alias.org", Alias: true},
			},
			State: []matrix.RoomStateEntry{
				{Type: "m.room.create", EventID: "$create"},
				{Type: "m.room.name", EventID: "$name"},
				{Type: "m.space.child", StateKey: "!child:example.org", EventID: "$child"},
			},
			Members: 3,
		}, nil
	}
	openDetails := func() {
		a.postToRoot(func(*core.Scope) {
			a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "Room", Abbr: "R"})
			a.detailsRoom.Set(room)
		})
		app.Settle()
	}

	openDetails()
	app.Press(`role:dialog >> text:"Servers"`)
	waitUntil(t, app, "servers listed", func() bool { return slices.Contains(app.Texts(), "alias.org") })
	requireTexts(t, app, "example.org", "2 joined members", "Hosts an alias")
	app.Press(`id:room-source-list >> text:"alias.org"`)
	app.Settle()
	if got := a.serverDetailsName.Get(); got != "alias.org" {
		t.Fatalf("server details = %q, want alias.org", got)
	}
	a.serverDetailsName.Set("")
	app.Settle()

	// The account's own server closes the room dialogs for the Server tab.
	app.Press(`id:room-source-list >> text:"example.org"`)
	app.Settle()
	if a.roomSourceTarget.Get() != nil || a.detailsRoom.Get() != "" || a.settingsTab.Get() != "server" {
		t.Fatalf("own server: list %v, details %q, settings tab %q", a.roomSourceTarget.Get(), a.detailsRoom.Get(), a.settingsTab.Get())
	}
	a.settingsOpen.Set(false)
	app.Settle()

	openDetails()
	app.Press(`role:dialog >> text:"Room State"`)
	waitUntil(t, app, "state listed", func() bool { return slices.Contains(app.Texts(), "m.space.child") })
	var titles []string
	for _, text := range app.Texts() {
		if len(text) > 2 && text[:2] == "m." {
			titles = append(titles, text)
		}
	}
	if want := []string{"m.room.create", "m.room.member", "m.room.name", "m.space.child"}; !slices.Equal(titles, want) {
		t.Fatalf("state rows = %v, want %v", titles, want)
	}
	requireTexts(t, app, "3 events", "!child:example.org")
	a.roomSourceTarget.Set(nil)
	a.detailsRoom.Set("")
	app.Settle()

	a.setDeveloperMode(false)
	openDetails()
	if app.Exists(`role:dialog >> text:"Room State"`) {
		t.Fatal("room source rows shown with developer mode off")
	}
}

func TestRoomDetailsListsStickyEvents(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	a, app := newServerSettingsTestApp(t, func(_ context.Context, serverName string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{ServerName: serverName}, nil
	})
	a.nowFn = func() time.Time { return now }
	sticky := []matrix.StickyEvent{
		{EventID: "$old", Sender: "@bob:example.org", Type: "m.rtc.member", StickyKey: "LAPTOP", Timestamp: now.Add(-10 * time.Minute), Duration: time.Hour, ExpiresAt: now.Add(50 * time.Minute)},
		{EventID: "$new", Sender: "@bob:example.org", Type: "m.rtc.member", StickyKey: "LAPTOP", Timestamp: now.Add(-time.Minute), Duration: time.Hour, ExpiresAt: now.Add(59*time.Minute + time.Second)},
		{EventID: "$plain", Sender: "@carol:example.org", Type: "org.example.ping", Timestamp: now.Add(-time.Minute), Duration: 90 * time.Second, ExpiresAt: now.Add(20 * time.Second)},
	}
	a.getRoomSourceFn = func(context.Context, id.RoomID) (*matrix.RoomSource, error) {
		return &matrix.RoomSource{Sticky: sticky}, nil
	}
	openSticky := func() {
		a.postToRoot(func(*core.Scope) {
			a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "Room", Abbr: "R"})
			a.detailsRoom.Set(room)
		})
		app.Settle()
		app.Press(`role:dialog >> text:"Sticky Events"`)
	}

	openSticky()
	waitUntil(t, app, "sticky events listed", func() bool { return slices.Contains(app.Texts(), "org.example.ping") })
	requireTexts(t, app,
		"@bob:example.org · LAPTOP · Expires in 50 minutes · Replaced",
		"@bob:example.org · LAPTOP · Expires in 60 minutes",
		"@carol:example.org · Expires in 1 minute",
	)
	a.roomSourceTarget.Set(nil)
	a.detailsRoom.Set("")
	app.Settle()

	sticky = nil
	openSticky()
	waitUntil(t, app, "empty sticky list", func() bool { return slices.Contains(app.Texts(), "No Sticky Events") })
}

func TestStickyMinutesLeft(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	for left, want := range map[time.Duration]int{
		time.Second:                  1,
		time.Minute:                  1,
		time.Minute + time.Second:    2,
		59*time.Minute + time.Second: 60,
		// The list was read before the event expired.
		-time.Second: 1,
	} {
		if got := stickyMinutesLeft(now.Add(left), now); got != want {
			t.Errorf("stickyMinutesLeft(%v) = %d, want %d", left, got, want)
		}
	}
}
