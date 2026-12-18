ALTER TABLE permission_group
	ADD COLUMN storage_quota_mode text NOT NULL DEFAULT 'inherit',
	ADD COLUMN storage_quota_bytes bigint,
	ADD CONSTRAINT permission_group_storage_quota_mode_check CHECK (storage_quota_mode IN ('inherit', 'limit', 'unlimited')),
	ADD CONSTRAINT permission_group_storage_quota_check CHECK (
		(storage_quota_mode = 'limit' AND storage_quota_bytes > 0 AND storage_quota_bytes <= 9007199254740991)
		OR (storage_quota_mode <> 'limit' AND storage_quota_bytes IS NULL)
	);

UPDATE permission_group
SET storage_quota_mode = 'unlimited'
WHERE slug = 'admin';

ALTER TABLE "user"
	ADD COLUMN storage_quota_mode text NOT NULL DEFAULT 'inherit',
	ADD CONSTRAINT user_storage_quota_mode_check CHECK (storage_quota_mode IN ('inherit', 'limit', 'unlimited')),
	DROP CONSTRAINT user_storage_quota_bytes_safe_check;

UPDATE "user"
SET storage_quota_mode = 'limit'
WHERE storage_quota_bytes IS NOT NULL;

ALTER TABLE "user"
	ADD CONSTRAINT user_storage_quota_check CHECK (
		(storage_quota_mode = 'limit' AND storage_quota_bytes > 0 AND storage_quota_bytes <= 9007199254740991)
		OR (storage_quota_mode <> 'limit' AND storage_quota_bytes IS NULL)
	);
