-- Encodes are set by bitrate alone, so the transcoding quality goes away: the
-- copy that admin saves stored, and the "q" in the summary of the settings each
-- clip was encoded with. Without the second step every clip would look outdated
-- and be encoded again.
UPDATE instance_setting
SET
	value = value - 'quality',
	updated_at = now()
WHERE
	key = 'transcoding'
	AND jsonb_typeof(value) = 'object'
	AND value ? 'quality';

UPDATE clip
SET
	encode_fingerprint = regexp_replace(encode_fingerprint, '^(\{("hdr":true,)?)"q":[0-9]+,', '\1'),
	encode_failed_fingerprint = regexp_replace(encode_failed_fingerprint, '^(\{("hdr":true,)?)"q":[0-9]+,', '\1')
WHERE
	encode_fingerprint LIKE '{%"q":%'
	OR encode_failed_fingerprint LIKE '{%"q":%';

-- Without the quality the settings count as new. That starts the next encode
-- generation, which retries every encode that failed for good. Date those
-- failures after any generation: the queue then looks at each clip once more,
-- leaves it alone if its bitrates are the same, and stores a real one again.
UPDATE clip
SET encode_failed_generation = 2147483647
FROM instance_setting stored
WHERE
	stored.key = 'mediaEncodeGeneration'
	AND clip.encode_failed_generation
		>= jsonb_path_query_first(stored.value, '$.retryFailuresGeneration ? (@.type() == "number")')::int;
