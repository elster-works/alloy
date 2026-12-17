-- Every index on clip takes a new entry on each non-HOT update of a row,
-- and view_count updates are non-HOT. These two serve no query that another
-- index does not serve as well.

-- clip_author_listed_at_idx (author_id, listing time, id) leads with
-- author_id as well, so author lookups and the cascade from "user" use it.
DROP INDEX clip_author_idx;

-- Every query that filters on status also narrows by id, author_id or a
-- partial index's predicate, so a plain status index only feeds a BitmapAnd
-- the planner can do without.
DROP INDEX clip_status_idx;
