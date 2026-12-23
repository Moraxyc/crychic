-- v45 (compatible with v45+): Search messages in every language, and Chinese by word
DROP TRIGGER IF EXISTS crychic_search_insert;
DROP TRIGGER IF EXISTS crychic_search_decrypted;
DROP TRIGGER IF EXISTS crychic_search_edit;
DROP TRIGGER IF EXISTS crychic_search_edit_decrypted;
DROP TRIGGER IF EXISTS crychic_search_delete;
DROP TABLE IF EXISTS crychic_search;

-- The triggers on event that fill event_search stay; they name the table only.
DROP TABLE event_search;
CREATE VIRTUAL TABLE event_search USING fts5 (
	"from",
	body,
	tokenize='porter chinese1',
	content='',
	contentless_delete=1,
	detail=full
);

INSERT INTO event_search(rowid, "from", body)
SELECT rowid, sender, b FROM (
	SELECT event.rowid, event.sender, COALESCE((SELECT COALESCE(edit.decrypted, edit.content) ->> '$."m.new_content".body' FROM event edit WHERE edit.rowid = event.last_edit_rowid), COALESCE(event.decrypted, event.content) ->> '$.body') AS b
	FROM event
	WHERE COALESCE(event.decrypted_type, event.type) IN ('m.room.message', 'm.sticker')
		AND event.state_key IS NULL
		AND (event.relation_type IS NULL OR event.relation_type <> 'm.replace')
) WHERE b <> '';
