// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/gomuks/pkg/hicli"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func openScheduledTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "matrix.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := ensureScheduledSchema(context.Background(), db); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	return db
}

// newScheduledTestService returns a service whose homeserver answers with
// respond and which keeps scheduled messages in a fresh database.
func newScheduledTestService(t *testing.T, support DelayedEventsSupport, respond func(w http.ResponseWriter, r delayedRequest)) (*Service, *[]delayedRequest) {
	t.Helper()
	cli, reqs := newDelayedEventsTestClient(t, respond)
	caps := defaultServerCapabilities()
	caps.Loaded = true
	caps.DelayedEvents = support
	svc := &Service{
		store:      state.NewStore(),
		client:     &hicli.HiClient{Client: cli},
		sqlDB:      openScheduledTestDB(t),
		serverCaps: caps,
	}
	t.Cleanup(svc.stopScheduledCheck)
	return svc, reqs
}

func TestScheduledDBRoundTrip(t *testing.T) {
	db := openScheduledTestDB(t)
	ctx := context.Background()
	sendAt := time.UnixMilli(1800000000123)
	msg := state.ScheduledMessage{
		DelayID:     "syd_a",
		RoomID:      "!r:x",
		Text:        "**hello**",
		Formatted:   true,
		ThreadRoot:  "$root",
		ReplyTo:     "$reply",
		ReplySender: "@bob:x",
		SendAt:      sendAt,
	}
	if err := saveScheduledDB(ctx, db, msg); err != nil {
		t.Fatal(err)
	}
	msg.Failed = true
	if err := saveScheduledDB(ctx, db, msg); err != nil {
		t.Fatal(err)
	}
	if err := saveScheduledDB(ctx, db, state.ScheduledMessage{DelayID: "syd_b", RoomID: "!r:x", SendAt: sendAt}); err != nil {
		t.Fatal(err)
	}
	if err := deleteScheduledDB(ctx, db, "syd_b"); err != nil {
		t.Fatal(err)
	}
	got, err := loadScheduledDB(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("loaded %d messages, want 1", len(got))
	}
	if !got[0].SendAt.Equal(sendAt) {
		t.Errorf("send time = %v, want %v", got[0].SendAt, sendAt)
	}
	got[0].SendAt = sendAt
	if got[0] != msg {
		t.Errorf("loaded %+v, want %+v", got[0], msg)
	}
}

func TestScheduledDBNilIsNoop(t *testing.T) {
	ctx := context.Background()
	if err := ensureScheduledSchema(ctx, nil); err != nil {
		t.Error(err)
	}
	if err := saveScheduledDB(ctx, nil, state.ScheduledMessage{DelayID: "a", RoomID: "!r:x"}); err != nil {
		t.Error(err)
	}
	if err := deleteScheduledDB(ctx, nil, "a"); err != nil {
		t.Error(err)
	}
	if msgs, err := loadScheduledDB(ctx, nil); err != nil || msgs != nil {
		t.Errorf("load = %v, %v", msgs, err)
	}
}

func TestComposeScheduledContent(t *testing.T) {
	base := &event.MessageEventContent{
		MsgType:  event.MsgText,
		Body:     "hi @alice",
		Mentions: &event.Mentions{UserIDs: []id.UserID{"@alice:x"}, Room: true},
	}
	rel := &event.RelatesTo{InReplyTo: &event.InReplyTo{EventID: "$reply"}}
	previews := []*event.BeeperLinkPreview{{MatchedURL: "https://example.org"}}
	got := composeScheduledContent(base, rel, &event.Mentions{UserIDs: []id.UserID{"@bob:x", "@me:x"}}, previews, "@me:x")

	if got.RelatesTo != rel {
		t.Error("relation not set")
	}
	if len(got.BeeperLinkPreviews) != 1 {
		t.Error("previews not bundled")
	}
	want := []id.UserID{"@alice:x", "@bob:x"}
	if len(got.Mentions.UserIDs) != len(want) || got.Mentions.UserIDs[0] != want[0] || got.Mentions.UserIDs[1] != want[1] {
		t.Errorf("mentions = %v, want %v", got.Mentions.UserIDs, want)
	}
	if !got.Mentions.Room {
		t.Error("room mention dropped")
	}
	if len(base.Mentions.UserIDs) != 1 || base.RelatesTo != nil {
		t.Error("base content was changed")
	}
	if empty := composeScheduledContent(&event.MessageEventContent{Body: "x"}, nil, nil, nil, "@me:x"); empty.Mentions == nil {
		t.Error("mentions should always be set, as hicli does")
	}
}

func TestScheduleTextChecksBeforeSending(t *testing.T) {
	limited := DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour, MaxScheduled: 10}
	tests := []struct {
		name    string
		support DelayedEventsSupport
		sendAt  time.Time
		want    error
	}{
		{"unsupported", DelayedEventsSupport{}, time.Now().Add(time.Minute), ErrDelayedEventsUnsupported},
		{"in the past", limited, time.Now().Add(-time.Minute), ErrScheduleTimePassed},
		{"too far ahead", limited, time.Now().Add(2 * time.Hour), ErrDelayTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, reqs := newScheduledTestService(t, tt.support, func(w http.ResponseWriter, _ delayedRequest) {
				t.Error("unexpected request")
			})
			err := svc.ScheduleText(context.Background(), "!r:x", "hi", Relation{}, false, nil, tt.sendAt)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			if len(*reqs) != 0 {
				t.Errorf("made %d requests", len(*reqs))
			}
		})
	}
}

func TestScheduleMessageRecordsIt(t *testing.T) {
	support := DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour, MaxScheduled: 10}
	svc, reqs := newScheduledTestService(t, support, func(w http.ResponseWriter, _ delayedRequest) {
		_ = json.NewEncoder(w).Encode(map[string]string{"delay_id": "syd_new"})
	})
	msg := state.ScheduledMessage{RoomID: "!r:x", Text: "later", Formatted: true, ReplyTo: "$e", ReplySender: "@bob:x"}
	before := time.Now()
	err := svc.scheduleMessage(context.Background(), DelayedEventsStable, msg, event.EventMessage,
		map[string]any{"msgtype": "m.text", "body": "later"}, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != 1 || (*reqs)[0].body["delay_ms"] != float64(600000) {
		t.Fatalf("requests = %+v", *reqs)
	}
	list := svc.store.Scheduled["!r:x"]
	if len(list) != 1 {
		t.Fatalf("store has %d messages, want 1", len(list))
	}
	got := list[0]
	if got.DelayID != "syd_new" || got.Text != "later" || got.ReplyTo != "$e" {
		t.Errorf("stored %+v", got)
	}
	if got.SendAt.Before(before.Add(10*time.Minute)) || got.SendAt.After(time.Now().Add(10*time.Minute)) {
		t.Errorf("send time %v is not ten minutes from now", got.SendAt)
	}
	saved, err := loadScheduledDB(context.Background(), svc.sqlDB)
	if err != nil || len(saved) != 1 || saved[0].DelayID != "syd_new" {
		t.Errorf("saved = %+v, %v", saved, err)
	}

	// A fresh store picks the record up again.
	svc.store.Clear()
	svc.loadScheduledMessages(context.Background())
	if len(svc.store.Scheduled["!r:x"]) != 1 {
		t.Error("record not loaded back")
	}
}

func TestScheduleMessageFailureRecordsNothing(t *testing.T) {
	support := DelayedEventsSupport{API: DelayedEventsStable, MaxDelay: time.Hour, MaxScheduled: 10}
	svc, _ := newScheduledTestService(t, support, func(w http.ResponseWriter, _ delayedRequest) {
		w.Header().Set("Retry-After", "60")
		writeMatrixError(w, http.StatusTooManyRequests, "M_LIMIT_EXCEEDED", "limit")
	})
	err := svc.scheduleMessage(context.Background(), DelayedEventsStable, state.ScheduledMessage{RoomID: "!r:x"},
		event.EventMessage, map[string]any{}, time.Minute)
	if !errors.Is(err, ErrTooManyScheduled) {
		t.Errorf("err = %v", err)
	}
	if len(svc.store.Scheduled) != 0 {
		t.Error("failed schedule was recorded")
	}
}
