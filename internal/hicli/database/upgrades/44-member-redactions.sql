-- v44 (compatible with v44+): Redact events by the kick or ban that ended the sender's stay
-- crychic_search's triggers call crychic_search_text, which no build registers
-- any more, and the redactions below can update last_edit_rowid.
DROP TRIGGER IF EXISTS crychic_search_insert;
DROP TRIGGER IF EXISTS crychic_search_decrypted;
DROP TRIGGER IF EXISTS crychic_search_edit;
DROP TRIGGER IF EXISTS crychic_search_edit_decrypted;
DROP TRIGGER IF EXISTS crychic_search_delete;
DROP TABLE IF EXISTS crychic_search;

CREATE INDEX IF NOT EXISTS event_member_idx ON event (room_id, state_key, timestamp) WHERE type = 'm.room.member';

UPDATE event
SET redacted_by = unsigned -> 'redacted_because' ->> 'event_id'
WHERE redacted_by IS NULL
  AND unsigned -> 'redacted_because' ->> 'type' = 'm.room.member';
