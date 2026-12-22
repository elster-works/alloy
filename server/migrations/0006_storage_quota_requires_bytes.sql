-- With NULL bytes the old checks evaluated to unknown, which passes. Existing
-- limits without bytes become what the server has read them as: no rule of
-- the group's own, and no limit for a user.
UPDATE permission_group
SET storage_quota_mode = 'inherit'
WHERE storage_quota_mode = 'limit' AND storage_quota_bytes IS NULL;

UPDATE "user"
SET storage_quota_mode = 'unlimited'
WHERE storage_quota_mode = 'limit' AND storage_quota_bytes IS NULL;

ALTER TABLE permission_group
	DROP CONSTRAINT permission_group_storage_quota_check,
	ADD CONSTRAINT permission_group_storage_quota_check CHECK (
		(storage_quota_mode = 'limit' AND storage_quota_bytes IS NOT NULL
			AND storage_quota_bytes > 0 AND storage_quota_bytes <= 9007199254740991)
		OR (storage_quota_mode <> 'limit' AND storage_quota_bytes IS NULL)
	);

ALTER TABLE "user"
	DROP CONSTRAINT user_storage_quota_check,
	ADD CONSTRAINT user_storage_quota_check CHECK (
		(storage_quota_mode = 'limit' AND storage_quota_bytes IS NOT NULL
			AND storage_quota_bytes > 0 AND storage_quota_bytes <= 9007199254740991)
		OR (storage_quota_mode <> 'limit' AND storage_quota_bytes IS NULL)
	);
