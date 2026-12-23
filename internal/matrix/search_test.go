// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/state"
	"github.com/liustack/sqlite/search"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"
)

func openSearchDB(t *testing.T) (*sql.DB, *database.Database) {
	t.Helper()
	sqlDB, db := openMatrixTestDB(t, t.TempDir()+"/matrix.db")
	for _, room := range []id.RoomID{"!a:example.org", "!b:example.org"} {
		if _, err := sqlDB.Exec(`INSERT INTO room (room_id) VALUES (?)`, room); err != nil {
			t.Fatal(err)
		}
	}
	return sqlDB, db
}

func storeMessage(t *testing.T, db *database.Database, room id.RoomID, n int, body string) database.EventRowID {
	t.Helper()
	content, _ := json.Marshal(map[string]string{"msgtype": "m.text", "body": body})
	evt := &database.Event{
		RoomID:    room,
		ID:        id.EventID(fmt.Sprintf("$%d:example.org", n)),
		Sender:    "@alice:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(int64(n) * 1000)),
		Content:   content,
		Unsigned:  jsontext.Value("{}"),
	}
	rowID, err := db.Event.Upsert(context.Background(), evt)
	if err != nil {
		t.Fatal(err)
	}
	return rowID
}

func TestEnrichSearchHitsResolvesSelfFromAccount(t *testing.T) {
	t.Parallel()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@me:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.AvatarMXC = "mxc://example.org/me"
	})
	svc := &Service{store: st}
	hits := svc.enrichSearchHits(context.Background(), []state.SearchHit{{
		RoomID:     "!r:example.org",
		Sender:     "@me:example.org",
		SenderName: "@me:example.org",
		SenderAbbr: "@",
		Body:       "hi",
	}})
	if len(hits) != 1 || hits[0].SenderName != "Alice" || hits[0].SenderAbbr != "A" || hits[0].SenderAvatarMXC != "mxc://example.org/me" {
		t.Fatalf("enriched hit = %+v, want Alice with avatar", hits[0])
	}
}

func TestSearchLocalPagination(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	const room = id.RoomID("!a:example.org")
	db := svc.client.DB
	if err := db.Room.CreateRow(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	check := func(from, next string, want ...id.EventID) string {
		t.Helper()
		page, err := svc.searchLocalPage(t.Context(), "needle", []id.RoomID{room}, "", from, 2)
		if err != nil {
			t.Fatal(err)
		}
		var got []id.EventID
		for _, hit := range page.Hits {
			got = append(got, hit.EventID)
		}
		if !slices.Equal(got, want) || page.NextBatch != next {
			t.Fatalf("from %q: got %v, next %q; want %v, next %q", from, got, page.NextBatch, want, next)
		}
		return page.NextBatch
	}
	storeMessage(t, db, room, 1, "needle")
	storeMessage(t, db, room, 2, "needle")
	check("", "", "$2:example.org", "$1:example.org")
	storeMessage(t, db, room, 3, "needle")
	if _, err := svc.sqlDB.Exec("UPDATE event SET timestamp = 1000 WHERE room_id = ?", room); err != nil {
		t.Fatal(err)
	}
	next := check("", "2", "$3:example.org", "$2:example.org")
	check(next, "", "$1:example.org")
	for _, invalid := range []string{"bad", "-1"} {
		check(invalid, "2", "$3:example.org", "$2:example.org")
	}
}

func TestSearchLocalMarksSnippet(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.NotFoundHandler())
	const room = id.RoomID("!a:example.org")
	if err := svc.client.DB.Room.CreateRow(t.Context(), room); err != nil {
		t.Fatal(err)
	}
	storeMessage(t, svc.client.DB, room, 1, "明天去臺灣開會")
	page, err := svc.SearchLocal(t.Context(), "台湾", []id.RoomID{room}, "", "")
	if err != nil || len(page.Hits) != 1 {
		t.Fatalf("hits = %+v, err = %v", page, err)
	}
	want := []search.Part{{Text: "明天去"}, {Text: "臺灣", Hit: true}, {Text: "開會"}}
	if got := page.Hits[0].Snippet; !slices.Equal(got, want) {
		t.Fatalf("snippet = %+v, want %+v", got, want)
	}
	if got, err := searchSnippet("hello", " "); got != nil || err != nil {
		t.Fatalf("snippet without a query = %+v, %v, want nil", got, err)
	}
}

func TestSearchOffsetPagination(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	room := id.RoomID("!a:example.org")
	idsAt := func(offset int) []database.EventRowID {
		t.Helper()
		ids, err := searchEventRowIDs(ctx, sqlDB, "needle", []id.RoomID{room}, "", 2, offset)
		if err != nil {
			t.Fatalf("offset %d: %v", offset, err)
		}
		return ids
	}
	var stored []database.EventRowID
	for i := 1; i <= 5; i++ {
		stored = append(stored, storeMessage(t, db, room, i, "pagination needle"))
	}
	// Rows are returned newest first (stored[4] down to stored[0]).
	if got := idsAt(0); !slices.Equal(got, []database.EventRowID{stored[4], stored[3]}) {
		t.Fatalf("offset 0 = %v, want %v", got, []database.EventRowID{stored[4], stored[3]})
	}
	if got := idsAt(2); !slices.Equal(got, []database.EventRowID{stored[2], stored[1]}) {
		t.Fatalf("offset 2 = %v, want %v", got, []database.EventRowID{stored[2], stored[1]})
	}
	if got := idsAt(4); !slices.Equal(got, []database.EventRowID{stored[0]}) {
		t.Fatalf("offset 4 = %v, want %v", got, []database.EventRowID{stored[0]})
	}
	if got := idsAt(5); len(got) != 0 {
		t.Fatalf("offset 5 = %v, want empty", got)
	}
}

func TestSearchIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)

	beijing := storeMessage(t, db, "!a:example.org", 1, "我们明天去北京大学吃饭")
	english := storeMessage(t, db, "!a:example.org", 2, "plain english release notes")
	glued := storeMessage(t, db, "!b:example.org", 3, "用NSGo写的客户端")
	later := storeMessage(t, db, "!a:example.org", 4, "北京见")
	taiwan := storeMessage(t, db, "!b:example.org", 6, "下周去台湾")
	thai := storeMessage(t, db, "!b:example.org", 7, "สวัสดีครับทุกคน")
	bush := storeMessage(t, db, "!b:example.org", 8, "布什今天到了")
	storeMessage(t, db, "!b:example.org", 9, "他宣布什么时候出发")
	softFailed := storeMessage(t, db, "!a:example.org", 5, "北京 soft failed")
	if _, err := sqlDB.Exec(`UPDATE event SET unsigned = '{"io.element.synapse.soft_failed":true}' WHERE rowid = ?`, softFailed); err != nil {
		t.Fatal(err)
	}

	search := func(query string, rooms []id.RoomID) []database.EventRowID {
		t.Helper()
		ids, err := searchEventRowIDs(ctx, sqlDB, query, rooms, "", 50, 0)
		if err != nil {
			t.Fatalf("search %q: %v", query, err)
		}
		return ids
	}
	for _, tc := range []struct {
		query string
		rooms []id.RoomID
		want  []database.EventRowID
	}{
		{"北京", nil, []database.EventRowID{later, beijing}},
		{"北京", []id.RoomID{"!b:example.org"}, nil},
		{"京大", nil, []database.EventRowID{beijing}},
		{"饭", nil, []database.EventRowID{beijing}},
		{"去北京大学", nil, []database.EventRowID{beijing}},
		{"北京大学 食堂", nil, nil},
		{"nsgo", nil, []database.EventRowID{glued}},
		{"客户端 nsgo", nil, []database.EventRowID{glued}},
		{"releases", nil, []database.EventRowID{english}},
		{"foo-bar", nil, nil},
		{"臺灣", nil, []database.EventRowID{taiwan}},
		{"ทุกคน", nil, []database.EventRowID{thai}},
		{"布什", nil, []database.EventRowID{bush}},
		{"RÉLEASE", nil, []database.EventRowID{english}},
	} {
		if got := search(tc.query, tc.rooms); !slices.Equal(got, tc.want) {
			t.Errorf("search %q in %q = %v, want %v", tc.query, tc.rooms, got, tc.want)
		}
	}

	if _, err := sqlDB.Exec(`DELETE FROM event WHERE rowid = ?`, later); err != nil {
		t.Fatal(err)
	}
	if got := search("北京", nil); !slices.Equal(got, []database.EventRowID{beijing}) {
		t.Errorf("after deleting, search 北京 = %v, want [%d]", got, beijing)
	}

}

func TestSearchAndMentionScopes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	raw, db := openSearchDB(t)
	const a, b, c, left = "!a:example.org", "!b:example.org", "!c:example.org", "!left:example.org"
	for _, rid := range []id.RoomID{c, left} {
		if err := db.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
	}
	var rows []database.EventRowID
	for i, rid := range []id.RoomID{a, b, c, left} {
		rows = append(rows, storeMessage(t, db, rid, i+1, "needle"))
	}
	if _, err := raw.Exec("INSERT INTO left_room (room_id) VALUES (?)", left); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec("UPDATE event SET unread_type = ?", database.UnreadTypeHighlight); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		rooms []id.RoomID
		want  []database.EventRowID
	}{
		{nil, []database.EventRowID{rows[2], rows[1], rows[0]}},
		{[]id.RoomID{a, c}, []database.EventRowID{rows[2], rows[0]}},
		{[]id.RoomID{b, left}, []database.EventRowID{rows[3], rows[1]}},
	} {
		got, err := searchEventRowIDs(ctx, raw, "needle", tc.rooms, "", 50, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("search in %v = %v, want %v", tc.rooms, got, tc.want)
		}
		events, err := db.Event.GetMentions(ctx, time.Now(), database.UnreadTypeHighlight, 50, tc.rooms)
		if err != nil {
			t.Fatal(err)
		}
		var mentions []database.EventRowID
		for _, evt := range events {
			mentions = append(mentions, evt.RowID)
		}
		if !slices.Equal(mentions, tc.want) {
			t.Errorf("mentions in %v = %v, want %v", tc.rooms, mentions, tc.want)
		}
	}
}

func TestClientSchemaUpgrade(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"fresh", "legacy", "no client tables"} {
		t.Run(mode, func(t *testing.T) {
			raw, db := openSearchDB(t)
			ctx := context.Background()
			exec := func(q string) {
				t.Helper()
				if _, err := raw.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "fresh" {
				exec("UPDATE version SET version=34")
				exec("ALTER TABLE room DROP COLUMN bridge")
				if err := saveURLPreviewDB(ctx, raw, "example", nil, time.UnixMilli(123)); err != nil {
					t.Fatal(err)
				}
				row := storeMessage(t, db, "!a:example.org", 1, "北京大学")
				if mode == "legacy" {
					exec(`DROP TABLE crychic_scheduled_messages;
                    CREATE TABLE crychic_scheduled_messages (delay_id TEXT PRIMARY KEY, room_id TEXT, text TEXT, formatted INTEGER, thread_root TEXT, reply_to TEXT, reply_sender TEXT, send_at INTEGER, failed INTEGER);
                    INSERT INTO crychic_scheduled_messages VALUES ('d','!a:example.org','hello',1,'','$1:example.org','@stale:example.org',123,0)`)
					// Older clients built crychic_search outside migrations, with
					// triggers that call a function no build registers any more.
					exec(`CREATE TABLE crychic_search_version (version INTEGER NOT NULL);
                    INSERT INTO crychic_search_version VALUES (1);
                    CREATE VIRTUAL TABLE crychic_search USING fts5 (body, content='', contentless_delete=1);
                    CREATE TRIGGER crychic_search_insert AFTER INSERT ON event BEGIN
                        INSERT INTO crychic_search(rowid, body) VALUES (NEW.rowid, crychic_search_text(NEW.content ->> '$.body'));
                    END`)
				} else {
					exec("DROP TABLE crychic_read_positions")
					exec("DROP TABLE crychic_revealed_media")
					exec("DROP TABLE crychic_scheduled_messages")
				}
				if err := db.Upgrade(ctx); err != nil {
					t.Fatal(err)
				}
				if mode == "legacy" {
					msgs, err := loadScheduledDB(ctx, raw)
					if err != nil || len(msgs) != 1 || msgs[0].ReplySender != "@alice:example.org" {
						t.Fatalf("scheduled after upgrade = %+v, err = %v", msgs, err)
					}
				}
				var at int
				if err := raw.QueryRow("SELECT fetched_at FROM crychic_url_previews WHERE url='example'").Scan(&at); err != nil || at != 123 {
					t.Fatalf("preview timestamp = %d, err = %v", at, err)
				}
				ids, err := searchEventRowIDs(ctx, raw, "京大", nil, "", 10, 0)
				if err != nil || !slices.Equal(ids, []database.EventRowID{row}) {
					t.Fatalf("index after upgrade = %v, err = %v", ids, err)
				}
			}
			for _, name := range []string{"crychic_read_positions", "crychic_revealed_media", "crychic_url_previews", "crychic_scheduled_messages"} {
				var typ string
				if err := raw.QueryRow("SELECT type FROM sqlite_master WHERE name=? AND type='table'", name).Scan(&typ); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			}
			var leftover int
			if err := raw.QueryRow("SELECT count(*) FROM sqlite_master WHERE name GLOB 'crychic_search*'").Scan(&leftover); err != nil || leftover != 0 {
				t.Errorf("crychic_search objects after upgrade = %d, err = %v", leftover, err)
			}
		})
	}
}

// A v44 database indexed words with unicode61 in event_search and runs of
// Chinese, Japanese or Korean as pairs in crychic_search. v45 drops
// crychic_search and indexes every message again with chinese1, which cuts
// Chinese into words.
func TestSearchUpgradeFromV44(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	raw, db := openSearchDB(t)
	const room = id.RoomID("!a:example.org")
	orig := storeMessage(t, db, room, 1, "alpha 北京")
	storeMessage(t, db, room, 2, "unrelated")
	edit := storeMessage(t, db, room, 3, "* 臺灣大学")
	if _, err := raw.Exec(`UPDATE event SET relation_type = 'm.replace', content = json_set(content, '$."m.new_content"', json('{"msgtype":"m.text","body":"台湾大学"}')) WHERE rowid = ?;
		UPDATE event SET last_edit_rowid = ? WHERE rowid = ?`, edit, edit, orig); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DROP TABLE event_search;
		CREATE VIRTUAL TABLE event_search USING fts5 ("from", body, tokenize='porter unicode61 remove_diacritics 2', content='', contentless_delete=1, detail=full);
		CREATE VIRTUAL TABLE crychic_search USING fts5 (body, tokenize='porter unicode61 remove_diacritics 2', content='', contentless_delete=1, detail=full);
		CREATE TRIGGER crychic_search_delete AFTER DELETE ON event BEGIN DELETE FROM crychic_search WHERE rowid = OLD.rowid; END;
		UPDATE version SET version = 44, compat = 44`); err != nil {
		t.Fatal(err)
	}
	if err := db.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string][]database.EventRowID{
		"台湾":    {orig},
		"湾大":    {orig},
		"alpha": nil,
		"北京":    nil,
	} {
		got, err := searchEventRowIDs(ctx, raw, query, nil, "", 10, 0)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("search %q after upgrade = %v, err = %v; want %v", query, got, err, want)
		}
	}
	var leftover int
	if err := raw.QueryRow("SELECT count(*) FROM sqlite_master WHERE name GLOB 'crychic_search*'").Scan(&leftover); err != nil || leftover != 0 {
		t.Errorf("crychic_search objects after upgrade = %d, err = %v", leftover, err)
	}
}

func TestSearchIndexesLatestEdit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const room = id.RoomID("!a:example.org")
	search := func(query string) []database.EventRowID {
		t.Helper()
		ids, err := searchEventRowIDs(ctx, sqlDB, query, nil, "", 50, 0)
		if err != nil {
			t.Fatalf("search %q: %v", query, err)
		}
		return ids
	}
	expect := func(step string, want map[string][]database.EventRowID) {
		t.Helper()
		for query, rows := range want {
			if got := search(query); !slices.Equal(got, rows) {
				t.Errorf("%s: search %q = %v, want %v", step, query, got, rows)
			}
		}
	}
	upsert := func(evt *database.Event) database.EventRowID {
		t.Helper()
		evt.RoomID, evt.Sender, evt.Unsigned = room, "@alice:example.org", jsontext.Value("{}")
		rowID, err := db.Event.Upsert(ctx, evt)
		if err != nil {
			t.Fatal(err)
		}
		return rowID
	}
	const editContent = `{"body":"* beta 上海","m.new_content":{"msgtype":"m.text","body":"beta 上海"},"m.relates_to":{"rel_type":"m.replace","event_id":"$%s"}}`

	orig := storeMessage(t, db, room, 1, "alpha 北京")
	edit := upsert(&database.Event{
		ID: "$edit", Type: "m.room.message", Timestamp: jsontime.UM(time.UnixMilli(2000)),
		Content: jsontext.Value(fmt.Sprintf(editContent, "1:example.org")), RelatesTo: "$1:example.org", RelationType: "m.replace",
	})
	expect("edited", map[string][]database.EventRowID{"alpha": nil, "北京": nil, "beta": {orig}, "上海": {orig}})

	if _, err := sqlDB.Exec("UPDATE event SET redacted_by = '$red' WHERE rowid = ?", edit); err != nil {
		t.Fatal(err)
	}
	expect("edit redacted", map[string][]database.EventRowID{"alpha": {orig}, "北京": {orig}, "beta": nil, "上海": nil})

	enc := upsert(&database.Event{
		ID: "$enc", Type: "m.room.encrypted", Timestamp: jsontime.UM(time.UnixMilli(3000)),
		Content:   jsontext.Value(`{"algorithm":"m.megolm.v1.aes-sha2"}`),
		Decrypted: jsontext.Value(`{"msgtype":"m.text","body":"gamma"}`), DecryptedType: "m.room.message",
	})
	encEdit := upsert(&database.Event{
		ID: "$encedit", Type: "m.room.encrypted", Timestamp: jsontime.UM(time.UnixMilli(4000)),
		Content: jsontext.Value(`{"algorithm":"m.megolm.v1.aes-sha2"}`), RelatesTo: "$enc", RelationType: "m.replace",
	})
	expect("edit undecrypted", map[string][]database.EventRowID{"gamma": {enc}})
	if _, err := sqlDB.Exec("UPDATE event SET decrypted = ?, decrypted_type = 'm.room.message' WHERE rowid = ?", fmt.Sprintf(editContent, "enc"), encEdit); err != nil {
		t.Fatal(err)
	}
	expect("edit decrypted", map[string][]database.EventRowID{"gamma": nil, "beta": {enc}, "上海": {enc}})
}

func TestEnrichSearchHitsIsolatesPerRoomProfiles(t *testing.T) {
	t.Parallel()
	const uid = "@alice:example.org"
	st := state.NewStore()
	st.Members["!a:example.org"] = []state.Member{{UserID: uid, DisplayName: "Alice", AvatarMXC: "mxc://a"}}
	st.Members["!b:example.org"] = []state.Member{{UserID: uid, DisplayName: "Alice B", AvatarMXC: "mxc://b"}}
	s := &Service{store: st}
	hits := s.enrichSearchHits(t.Context(), []state.SearchHit{
		{RoomID: "!a:example.org", Sender: uid},
		{RoomID: "!b:example.org", Sender: uid},
		{RoomID: "!c:example.org", Sender: uid, SenderName: "Alice C", SenderAvatarMXC: "mxc://c"},
		{RoomID: "!a:example.org", Sender: uid, SenderName: "Original"},
		{RoomID: "!b:example.org", Sender: uid, SenderAvatarMXC: "mxc://original"},
	})
	for i, want := range []struct {
		name   string
		avatar id.ContentURIString
	}{{"Alice", "mxc://a"}, {"Alice B", "mxc://b"}, {"Alice C", "mxc://c"}, {"Original", "mxc://a"}, {"Alice B", "mxc://original"}} {
		if h := hits[i]; h.SenderName != want.name || h.SenderAvatarMXC != want.avatar {
			t.Errorf("hit %d = %+v, want %+v", i, h, want)
		}
	}
}

func TestSearchProfileSharesUserProfileCache(t *testing.T) {
	t.Parallel()
	const uid = "@bob:example.org"
	var calls atomic.Int32
	s := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_matrix/client/v3/profile/"+uid {
			t.Errorf("path = %s", r.URL.Path)
		}
		calls.Add(1)
		fmt.Fprint(w, `{"displayname":"Bob","avatar_url":"mxc://example.org/b"}`)
	}, nil, nil)
	h := s.enrichSearchHits(t.Context(), []state.SearchHit{{Sender: uid}})[0]
	if h.SenderName != "Bob" || h.SenderAvatarMXC != "mxc://example.org/b" || calls.Load() != 1 {
		t.Fatalf("hit = %+v, calls = %d", h, calls.Load())
	}
	check := func(want int32) {
		t.Helper()
		u, err := s.LookupUser(t.Context(), uid)
		if err != nil || u.DisplayName != "Bob" || calls.Load() != want {
			t.Fatalf("user = %+v, err = %v, calls = %d, want %d", u, err, calls.Load(), want)
		}
	}
	check(1)
	s.initFeatures()
	s.clearMemoryCaches()
	check(2)
}

func TestSetOwnDisplayNameUpdatesDirectoryCache(t *testing.T) {
	t.Parallel()
	s := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "{}") }, nil, nil)
	uid := s.ownUserID()
	if err := s.SetOwnDisplayName(t.Context(), "First"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.cachedDirectoryUser(uid); ok {
		t.Fatal("cache hit with unknown avatar")
	}
	if err := s.ClearOwnAvatar(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOwnDisplayName(t.Context(), " New "); err != nil {
		t.Fatal(err)
	}
	if u, ok := s.cachedDirectoryUser(uid); !ok || u.DisplayName != "New" {
		t.Fatalf("cached user = %+v, ok = %v", u, ok)
	}
}
