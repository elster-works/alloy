ALTER TABLE auth_session
	ADD COLUMN scope text DEFAULT 'full' NOT NULL,
	ADD CONSTRAINT auth_session_scope_check CHECK (scope in ('full', 'upload_draft')),
	ADD CONSTRAINT auth_session_device_scope_check CHECK (scope = 'full' or client_kind = 'device');

ALTER TABLE clip
	ADD COLUMN upload_dedup_key text,
	ADD COLUMN upload_dedup_content_type text,
	ADD COLUMN upload_dedup_size_bytes bigint,
	ADD CONSTRAINT clip_upload_dedup_fields_check CHECK (
		(upload_dedup_key IS NULL AND upload_dedup_content_type IS NULL AND upload_dedup_size_bytes IS NULL)
		OR (upload_dedup_key IS NOT NULL AND upload_dedup_content_type IS NOT NULL AND upload_dedup_size_bytes IS NOT NULL)
	);

CREATE UNIQUE INDEX clip_author_upload_dedup_idx
	ON clip (author_id, upload_dedup_key)
	WHERE upload_dedup_key IS NOT NULL AND status IN ('pending', 'processing', 'ready');
