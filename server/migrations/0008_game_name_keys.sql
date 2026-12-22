-- The normalised name that lookups match by. The server computes it, because
-- SQL has no equivalent of its Unicode rules that works in every database
-- encoding. NULL means "not computed yet": the server fills existing rows in
-- after it starts and checks them by name until then.
ALTER TABLE game ADD COLUMN name_key text;
ALTER TABLE clip ADD COLUMN game_key text;

CREATE INDEX game_name_key_idx ON game (name_key);
CREATE INDEX clip_game_key_idx ON clip (game_key, game_id) WHERE game_id IS NOT NULL AND game IS NOT NULL;
-- Only the lookup used it.
DROP INDEX game_name_lower_idx;
