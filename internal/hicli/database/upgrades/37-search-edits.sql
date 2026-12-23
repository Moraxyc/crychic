-- v37 (compatible with v37+): Index the latest edit instead of the original body
DROP TRIGGER IF EXISTS event_insert_add_search_index;
DROP TRIGGER IF EXISTS event_decrypted_add_search_index;
DROP TRIGGER IF EXISTS event_edit_update_search_index;
DROP TRIGGER IF EXISTS event_edit_decrypted_update_search_index;

CREATE TRIGGER event_insert_add_search_index
	AFTER INSERT
	ON event
	WHEN COALESCE(NEW.decrypted_type, NEW.type) IN ('m.room.message', 'm.sticker')
		AND NEW.state_key IS NULL
		AND (NEW.relation_type IS NULL OR NEW.relation_type <> 'm.replace')
BEGIN
	DELETE FROM event_search WHERE rowid = NEW.rowid;
	INSERT INTO event_search(rowid, "from", body)
	SELECT NEW.rowid, NEW.sender, b FROM (SELECT COALESCE((SELECT COALESCE(edit.decrypted, edit.content) ->> '$."m.new_content".body' FROM event edit WHERE edit.rowid = NEW.last_edit_rowid), COALESCE(NEW.decrypted, NEW.content) ->> '$.body') AS b) WHERE b <> '';
END;

CREATE TRIGGER event_decrypted_add_search_index
	AFTER UPDATE
	ON event
	WHEN NEW.type = 'm.room.encrypted'
		AND OLD.decrypted IS NULL
		AND OLD.decrypted_type IS NULL
		AND NEW.decrypted_type IN ('m.room.message', 'm.sticker')
		AND NEW.state_key IS NULL
		AND (NEW.relation_type IS NULL OR NEW.relation_type <> 'm.replace')
BEGIN
	DELETE FROM event_search WHERE rowid = NEW.rowid;
	INSERT INTO event_search(rowid, "from", body)
	SELECT NEW.rowid, NEW.sender, b FROM (SELECT COALESCE((SELECT COALESCE(edit.decrypted, edit.content) ->> '$."m.new_content".body' FROM event edit WHERE edit.rowid = NEW.last_edit_rowid), COALESCE(NEW.decrypted, NEW.content) ->> '$.body') AS b) WHERE b <> '';
END;

-- The index holds the body the timeline shows, so pre-edit text is unsearchable.
CREATE TRIGGER event_edit_update_search_index
	AFTER UPDATE OF last_edit_rowid
	ON event
	WHEN OLD.last_edit_rowid IS NOT NEW.last_edit_rowid
		AND COALESCE(NEW.decrypted_type, NEW.type) IN ('m.room.message', 'm.sticker')
		AND NEW.state_key IS NULL
		AND (NEW.relation_type IS NULL OR NEW.relation_type <> 'm.replace')
BEGIN
	DELETE FROM event_search WHERE rowid = NEW.rowid;
	INSERT INTO event_search(rowid, "from", body)
	SELECT NEW.rowid, NEW.sender, b FROM (SELECT COALESCE((SELECT COALESCE(edit.decrypted, edit.content) ->> '$."m.new_content".body' FROM event edit WHERE edit.rowid = NEW.last_edit_rowid), COALESCE(NEW.decrypted, NEW.content) ->> '$.body') AS b) WHERE b <> '';
END;

CREATE TRIGGER event_edit_decrypted_update_search_index
	AFTER UPDATE
	ON event
	WHEN NEW.relation_type = 'm.replace'
		AND OLD.decrypted IS NULL
		AND NEW.decrypted IS NOT NULL
BEGIN
	DELETE FROM event_search WHERE rowid IN (
		SELECT rowid FROM event target
		WHERE target.room_id = NEW.room_id AND target.event_id = NEW.relates_to AND target.last_edit_rowid = NEW.rowid
	);
	INSERT INTO event_search(rowid, "from", body)
	SELECT target.rowid, target.sender, b FROM (
		SELECT target.rowid, target.sender, COALESCE(NEW.decrypted ->> '$."m.new_content".body', COALESCE(target.decrypted, target.content) ->> '$.body') AS b
		FROM event target
		WHERE target.room_id = NEW.room_id AND target.event_id = NEW.relates_to AND target.last_edit_rowid = NEW.rowid
			AND COALESCE(target.decrypted_type, target.type) IN ('m.room.message', 'm.sticker')
			AND target.state_key IS NULL
	) target WHERE b <> '';
END;

DELETE FROM event_search WHERE rowid IN (SELECT rowid FROM event WHERE relation_type = 'm.replace' OR last_edit_rowid IS NOT NULL);
INSERT INTO event_search(rowid, "from", body)
SELECT e.rowid, e.sender, b FROM (
	SELECT event.rowid, event.sender, COALESCE((SELECT COALESCE(edit.decrypted, edit.content) ->> '$."m.new_content".body' FROM event edit WHERE edit.rowid = event.last_edit_rowid), COALESCE(event.decrypted, event.content) ->> '$.body') AS b
	FROM event
	WHERE last_edit_rowid IS NOT NULL
		AND COALESCE(decrypted_type, type) IN ('m.room.message', 'm.sticker')
		AND state_key IS NULL
		AND (event.relation_type IS NULL OR event.relation_type <> 'm.replace')
) e WHERE b <> '';
