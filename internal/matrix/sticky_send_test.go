// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"maunium.net/go/mautrix"
)

type stickySendRecorder struct {
	mu    sync.Mutex
	path  string
	query url.Values
	body  string
}

func (r *stickySendRecorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.path, r.query, r.body = req.Method+" "+req.URL.Path, req.URL.Query(), string(body)
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"event_id":"$sent"}`))
}

func TestSendStickyEvent(t *testing.T) {
	rec := &stickySendRecorder{}
	svc := newHicliTestService(t, rec)
	svc.client.Client.SpecVersions = &mautrix.RespVersions{UnstableFeatures: map[string]bool{"org.matrix.msc4354": true}}
	ctx := context.Background()

	evtID, err := svc.SendStickyEvent(ctx, "!room:example.org", "m.rtc.member", map[string]any{"sticky_key": "LAPTOP"}, 5*time.Minute)
	if err != nil || evtID != "$sent" {
		t.Fatalf("send = %q, %v", evtID, err)
	}
	if !strings.HasPrefix(rec.path, "PUT /_matrix/client/v3/rooms/!room:example.org/send/m.rtc.member/") {
		t.Fatalf("request = %s", rec.path)
	}
	if got := rec.query.Get("org.matrix.msc4354.sticky_duration_ms"); got != "300000" {
		t.Fatalf("sticky duration = %q, want 300000", got)
	}
	if rec.body != `{"sticky_key":"LAPTOP"}` {
		t.Fatalf("body = %s", rec.body)
	}

	if _, err := svc.SendStickyEvent(ctx, "!room:example.org", "m.rtc.member", struct{}{}, 3*time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := rec.query.Get("org.matrix.msc4354.sticky_duration_ms"); got != "3600000" {
		t.Fatalf("sticky duration = %q, want it capped at an hour", got)
	}
}

func TestSendStickyEventRefusesBeforeSending(t *testing.T) {
	rec := &stickySendRecorder{}
	svc := newHicliTestService(t, rec)
	ctx := context.Background()

	svc.client.Client.SpecVersions = &mautrix.RespVersions{Versions: []mautrix.SpecVersion{mautrix.SpecV119}}
	if _, err := svc.SendStickyEvent(ctx, "!room:example.org", "m.rtc.member", struct{}{}, time.Minute); !errors.Is(err, ErrStickyUnsupported) {
		t.Fatalf("send without MSC4354 = %v, want ErrStickyUnsupported", err)
	}
	svc.client.Client.SpecVersions.UnstableFeatures = map[string]bool{"org.matrix.msc4354": true}
	for _, d := range []time.Duration{0, -time.Minute} {
		if _, err := svc.SendStickyEvent(ctx, "!room:example.org", "m.rtc.member", struct{}{}, d); !errors.Is(err, ErrInvalidStickyDuration) {
			t.Fatalf("send for %v = %v, want ErrInvalidStickyDuration", d, err)
		}
	}
	if rec.path != "" {
		t.Fatalf("refused sends reached the homeserver: %s", rec.path)
	}
}
