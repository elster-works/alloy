-- These slugs name something else, so the game pages could not be opened:
-- /games/search is the game search, the other two are the Uncategorised group
-- by slug and by id. Give such games the first free variant, as the server
-- does for a taken slug.
UPDATE game g
SET slug = (
	SELECT candidate.slug
	FROM (
		SELECT 1 AS suffix, g.slug || '-variant' AS slug
		UNION ALL
		SELECT n, g.slug || '-variant-' || n FROM generate_series(2, 9999) AS n
	) candidate
	WHERE NOT EXISTS (SELECT 1 FROM game taken WHERE taken.slug = candidate.slug)
	ORDER BY candidate.suffix
	LIMIT 1
)
WHERE g.slug IN ('search', 'uncategorised', '00000000-0000-4000-8000-000000000000');
