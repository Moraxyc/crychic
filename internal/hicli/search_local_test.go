// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli_test

import (
	"encoding/json/jsontext"
	"net/http"
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/hiclitest"
	"crychic/internal/hicli/jsoncmd"
)

func TestSearchLocalTakesTypedText(t *testing.T) {
	t.Parallel()
	h := hiclitest.New(t, "@alice:example.org", http.NotFoundHandler())
	const room = id.RoomID("!a:example.org")
	if err := h.DB.Room.CreateRow(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB.Event.Upsert(t.Context(), &database.Event{
		RoomID: room, ID: "$1:example.org", Sender: "@alice:example.org", Type: "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(1000)),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"我们去北京大学 (OR not)"}`),
		Unsigned:  jsontext.Value("{}"),
	}); err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"京大", `"北京" OR`, "(OR"} {
		resp, err := h.SearchLocal(t.Context(), &jsoncmd.SearchParams{SearchTerm: term, Limit: 10})
		if err != nil || len(resp.Events) != 1 {
			t.Errorf("search %q = %v, err = %v; want the message", term, resp, err)
		}
	}
}
