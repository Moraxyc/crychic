// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"crychic/internal/state"
)

func TestCheckScheduled(t *testing.T) {
	later := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	tests := []struct {
		name       string
		status     int
		resp       string
		wantLeft   int
		wantFailed bool
		wantSendAt time.Time
	}{
		{name: "sent", status: http.StatusOK, resp: `{"finalised":{"event_id":"$e","finalised_ts":1}}`},
		{name: "cancelled", status: http.StatusOK, resp: `{"finalised":{"finalised_ts":1}}`},
		{name: "failed", status: http.StatusOK, resp: `{"finalised":{"error":{"errcode":"M_FORBIDDEN"},"finalised_ts":1}}`, wantLeft: 1, wantFailed: true},
		{name: "gone", status: http.StatusNotFound, resp: `{"errcode":"M_NOT_FOUND"}`},
		{
			name:       "delayed further",
			status:     http.StatusOK,
			resp:       fmt.Sprintf(`{"delay_ms":1000,"delayed_since_ts":%d}`, later.UnixMilli()-1000),
			wantLeft:   1,
			wantSendAt: later,
		},
		{name: "not sent yet", status: http.StatusOK, resp: `{"delay_ms":1000,"delayed_since_ts":1}`, wantLeft: 1},
		{name: "lookup failed", status: http.StatusForbidden, resp: `{"errcode":"M_FORBIDDEN"}`, wantLeft: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			support := DelayedEventsSupport{API: DelayedEventsStable, MaxScheduled: 1}
			svc, reqs := newScheduledTestService(t, support, func(w http.ResponseWriter, _ delayedRequest) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.resp)
			})
			due := time.Now().Add(-time.Second).Truncate(time.Millisecond)
			seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_a", RoomID: "!r:x", SendAt: due})
			seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_later", RoomID: "!r:x", SendAt: time.Now().Add(24 * time.Hour)})
			seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_failed", RoomID: "!r:x", SendAt: due, Failed: true})

			svc.checkScheduled()

			if len(*reqs) != 1 || (*reqs)[0].path != "/_matrix/client/v1/delayed_events/syd_a" {
				t.Fatalf("requests = %+v, want one look-up of syd_a", *reqs)
			}
			saved, err := loadScheduledDB(context.Background(), svc.sqlDB)
			if err != nil {
				t.Fatal(err)
			}
			var got *state.ScheduledMessage
			for i := range saved {
				if saved[i].DelayID == "syd_a" {
					got = &saved[i]
				}
			}
			if len(saved) != tt.wantLeft+2 || len(svc.store.Scheduled["!r:x"]) != len(saved) {
				t.Fatalf("saved %d, stored %d, want %d", len(saved), len(svc.store.Scheduled["!r:x"]), tt.wantLeft+2)
			}
			if tt.wantLeft == 0 {
				return
			}
			if got == nil {
				t.Fatal("syd_a is gone")
			}
			if got.Failed != tt.wantFailed {
				t.Errorf("failed = %v, want %v", got.Failed, tt.wantFailed)
			}
			wantSendAt := due
			if !tt.wantSendAt.IsZero() {
				wantSendAt = tt.wantSendAt
			}
			if !got.SendAt.Equal(wantSendAt) {
				t.Errorf("send time = %v, want %v", got.SendAt, wantSendAt)
			}
		})
	}
}

func TestCheckScheduledWaitsForCapabilities(t *testing.T) {
	svc, reqs := newScheduledTestService(t, DelayedEventsSupport{}, func(w http.ResponseWriter, _ delayedRequest) {
		t.Error("unexpected request")
	})
	seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_a", RoomID: "!r:x", SendAt: time.Now().Add(-time.Minute)})

	// Without delayed event support nothing is asked and the record stays.
	svc.checkScheduled()
	if len(*reqs) != 0 || len(svc.store.Scheduled["!r:x"]) != 1 {
		t.Errorf("requests %d, records %d", len(*reqs), len(svc.store.Scheduled["!r:x"]))
	}

	// Before the capabilities arrive, the check comes back later.
	svc.serverCaps.Loaded = false
	svc.checkScheduled()
	svc.scheduledMu.Lock()
	armed := svc.scheduledTimer != nil
	svc.scheduledMu.Unlock()
	if !armed {
		t.Error("no check armed while waiting for capabilities")
	}
}

func TestArmScheduledCheck(t *testing.T) {
	svc, _ := newScheduledTestService(t, DelayedEventsSupport{}, func(w http.ResponseWriter, _ delayedRequest) {})
	armed := func() bool {
		svc.scheduledMu.Lock()
		defer svc.scheduledMu.Unlock()
		return svc.scheduledTimer != nil
	}
	svc.armScheduledCheck(0)
	if armed() {
		t.Error("armed with nothing scheduled")
	}
	seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_failed", RoomID: "!r:x", SendAt: time.Now(), Failed: true})
	svc.armScheduledCheck(0)
	if armed() {
		t.Error("armed for a failed message")
	}
	seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_a", RoomID: "!r:x", SendAt: time.Now().Add(time.Hour)})
	svc.armScheduledCheck(0)
	if !armed() {
		t.Error("not armed for a scheduled message")
	}
	svc.stopScheduledCheck()
	if armed() {
		t.Error("still armed after stopping")
	}
}
