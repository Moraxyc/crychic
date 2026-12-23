// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

func TestTruncatePreviewTextUTF8(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		want      string
		truncated bool
	}{
		{
			name:  "ascii at limit",
			input: strings.Repeat("a", 400),
			want:  strings.Repeat("a", 400),
		},
		{
			name:      "ascii over limit",
			input:     strings.Repeat("a", 401),
			want:      strings.Repeat("a", 350) + " […]",
			truncated: true,
		},
		{
			name:  "cjk under rune limit over byte limit",
			input: strings.Repeat("你", 400),
			want:  strings.Repeat("你", 400),
		},
		{
			name:      "cjk over rune limit",
			input:     "a" + strings.Repeat("你", 400),
			want:      "a" + strings.Repeat("你", 349) + " […]",
			truncated: true,
		},
		{
			name:      "4-byte emoji over rune limit",
			input:     strings.Repeat("😀", 401),
			want:      strings.Repeat("😀", 350) + " […]",
			truncated: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := truncatePreviewText(tc.input)
			if !utf8.ValidString(got) {
				t.Fatalf("invalid UTF-8: %q", got)
			}
			if got != tc.want {
				t.Fatalf("len=%d runes=%d, want len=%d runes=%d", len(got), utf8.RuneCountInString(got), len(tc.want), utf8.RuneCountInString(tc.want))
			}
		})
	}
}

func TestGeneratePreviewTextFileNameRunes(t *testing.T) {
	h := &HiClient{}
	shortCJK := strings.Repeat("文", 99)
	if got := h.generatePreviewText(&event.MessageEventContent{MsgType: event.MsgFile, Body: shortCJK, FileName: shortCJK}); got != "Sent a file: "+shortCJK {
		t.Fatalf("99-rune CJK filename omitted: %q", got)
	}
	longCJK := strings.Repeat("文", 100)
	if got := h.generatePreviewText(&event.MessageEventContent{MsgType: event.MsgFile, Body: longCJK, FileName: longCJK}); got != "Sent a file" {
		t.Fatalf("100-rune CJK filename included: %q", got)
	}
}

func TestSaveLongMultibytePreviewEvents(t *testing.T) {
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
	h.Account = &database.Account{UserID: "@me:example.org"}
	ctx := t.Context()
	if err := h.DB.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.DB.Room.CreateRow(ctx, room); err != nil {
		t.Fatal(err)
	}

	// Byte 350 lands inside a 3-byte CJK character; previously this broke json/v2 marshaling.
	longBody := "a" + strings.Repeat("你", 400)
	msgContent, err := json.Marshal(map[string]any{
		"msgtype": "m.text",
		"body":    longBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	msgEvt := &event.Event{
		ID:        "$longmsg",
		RoomID:    room,
		Sender:    "@alice:example.org",
		Type:      event.EventMessage,
		Timestamp: 1000,
		Content:   event.Content{VeryRaw: jsontext.Value(msgContent)},
	}
	dbMsg, err := h.processEvent(ctx, msgEvt, nil, nil, false)
	if err != nil {
		t.Fatalf("processEvent(message) failed: %v", err)
	}
	if dbMsg.LocalContent == nil || !utf8.ValidString(dbMsg.LocalContent.PreviewText) {
		t.Fatalf("message preview invalid: %+v", dbMsg.LocalContent)
	}
	if want := "a" + strings.Repeat("你", 349) + " […]"; dbMsg.LocalContent.PreviewText != want {
		t.Fatalf("message preview = %q, want %q", dbMsg.LocalContent.PreviewText, want)
	}

	longQuestion := strings.Repeat("问", 400)
	pollContent, err := json.Marshal(map[string]any{
		"m.poll": map[string]any{
			"question": map[string]any{
				"m.text": []map[string]any{{"body": longQuestion}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	pollEvt := &event.Event{
		ID:        "$longpoll",
		RoomID:    room,
		Sender:    "@alice:example.org",
		Type:      event.Type{Type: "m.poll.start", Class: event.MessageEventType},
		Timestamp: 2000,
		Content:   event.Content{VeryRaw: jsontext.Value(pollContent)},
	}
	dbPoll, err := h.processEvent(ctx, pollEvt, nil, nil, false)
	if err != nil {
		t.Fatalf("processEvent(poll) failed: %v", err)
	}
	if dbPoll.LocalContent == nil || !utf8.ValidString(dbPoll.LocalContent.PreviewText) {
		t.Fatalf("poll preview invalid: %+v", dbPoll.LocalContent)
	}
	if want := "Poll: " + strings.Repeat("问", 344) + " […]"; dbPoll.LocalContent.PreviewText != want {
		t.Fatalf("poll preview = %q, want %q", dbPoll.LocalContent.PreviewText, want)
	}
}
