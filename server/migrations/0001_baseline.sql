CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE clip (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	media_kind text DEFAULT 'video' NOT NULL,
	author_id uuid NOT NULL,
	title text NOT NULL,
	description text,
	game text,
	game_id uuid,
	game_key text,
	privacy text DEFAULT 'public' NOT NULL,
	source_key text,
	source_content_type text,
	source_video_codec text,
	source_audio_codec text,
	source_codecs text,
	source_size_bytes bigint,
	source_duration_ms integer,
	waveform_key text,
	source_fps integer,
	duration_ms integer,
	width integer,
	height integer,
	thumb_key text,
	thumb_blur_hash text,
	thumb_failed_at timestamptz,
	thumb_time_ms integer,
	view_count integer DEFAULT 0 NOT NULL,
	trim_start_ms integer,
	trim_end_ms integer,
	cut_key text,
	cut_codecs text,
	status text DEFAULT 'pending' NOT NULL,
	upload_cleanup_at timestamptz,
	published_at timestamptz,
	queue_dismissed_at timestamptz,
	encode_fingerprint text,
	encode_failed_fingerprint text,
	encode_progress integer DEFAULT 0 NOT NULL,
	encode_stage text,
	encode_tier text,
	encode_tier_index integer,
	encode_tier_count integer,
	encode_run_id uuid,
	encode_locked_at timestamptz,
	encode_attempt integer DEFAULT 0 NOT NULL,
	encode_request_id uuid,
	encode_request_force boolean DEFAULT false NOT NULL,
	encode_requested_at timestamptz,
	encode_run_after timestamptz,
	encode_priority integer DEFAULT 90 NOT NULL,
	encode_claimed_request_id uuid,
	encode_generation integer DEFAULT 0 NOT NULL,
	encode_failed_generation integer,
	failure_reason text,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	upload_dedup_key text,
	upload_dedup_content_type text,
	upload_dedup_size_bytes bigint,
	defer_renditions boolean NOT NULL DEFAULT false,
	source_hdr boolean,
	CONSTRAINT clip_upload_dedup_fields_check CHECK (
		(upload_dedup_key IS NULL AND upload_dedup_content_type IS NULL AND upload_dedup_size_bytes IS NULL)
		OR (upload_dedup_key IS NOT NULL AND upload_dedup_content_type IS NOT NULL AND upload_dedup_size_bytes IS NOT NULL)
	),
	CONSTRAINT clip_media_kind_check CHECK (media_kind in ('video', 'image')),
	CONSTRAINT clip_image_timeline_check CHECK (media_kind = 'video' or (duration_ms is null and trim_start_ms is null and trim_end_ms is null)),
	CONSTRAINT clip_privacy_check CHECK (privacy in ('public', 'unlisted', 'private')),
	CONSTRAINT clip_status_check CHECK (status in ('pending', 'processing', 'ready', 'failed')),
	CONSTRAINT clip_encode_stage_check CHECK (encode_stage is null or encode_stage in ('downloading', 'processing', 'encoding', 'finalizing')),
	CONSTRAINT clip_source_size_bytes_safe_check CHECK (source_size_bytes is null or (source_size_bytes >= 0 and source_size_bytes <= 9007199254740991)),
	CONSTRAINT clip_game_key_check CHECK (game_id IS NULL OR game IS NULL OR game_key IS NOT NULL)
);

CREATE TABLE clip_mention (
	clip_id uuid NOT NULL,
	mentioned_user_id uuid NOT NULL,
	CONSTRAINT clip_mention_clip_id_mentioned_user_id_pk PRIMARY KEY(clip_id, mentioned_user_id)
);

CREATE TABLE clip_rendition (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	clip_id uuid NOT NULL,
	name text NOT NULL,
	is_og boolean DEFAULT false NOT NULL,
	height integer NOT NULL,
	width integer NOT NULL,
	fps integer NOT NULL,
	storage_key text NOT NULL,
	codecs text NOT NULL,
	size_bytes bigint NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT clip_rendition_size_bytes_safe_check CHECK (size_bytes >= 0 and size_bytes <= 9007199254740991),
	CONSTRAINT clip_rendition_height_check CHECK (height > 0)
);

CREATE TABLE clip_tag (
	clip_id uuid NOT NULL,
	tag text NOT NULL,
	CONSTRAINT clip_tag_clip_id_tag_pk PRIMARY KEY(clip_id, tag)
);

CREATE TABLE clip_view (
	clip_id uuid NOT NULL,
	viewer_key text NOT NULL,
	user_id uuid,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT clip_view_clip_id_viewer_key_pk PRIMARY KEY(clip_id, viewer_key)
);

CREATE TABLE game (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	steamgriddb_id integer,
	source text DEFAULT 'steamgriddb' NOT NULL,
	name text NOT NULL,
	name_key text NOT NULL,
	slug text NOT NULL,
	release_date timestamptz,
	hero_url text,
	hero_blur_hash text,
	grid_url text,
	grid_blur_hash text,
	logo_url text,
	icon_url text,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	refresh_after timestamptz,
	refresh_failures integer DEFAULT 0 NOT NULL,
	CONSTRAINT game_steamgriddb_id_unique UNIQUE(steamgriddb_id),
	CONSTRAINT game_slug_unique UNIQUE(slug),
	CONSTRAINT game_source_check CHECK (source in ('steamgriddb', 'custom'))
);

CREATE TABLE instance_setting (
	key text PRIMARY KEY NOT NULL,
	value jsonb NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL
);

CREATE TABLE upload_ticket (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	owner_id uuid NOT NULL,
	target_id uuid NOT NULL,
	storage_key text NOT NULL,
	content_type text NOT NULL,
	expected_bytes bigint NOT NULL,
	expires_at timestamptz NOT NULL,
	used_at timestamptz,
	created_at timestamptz DEFAULT now() NOT NULL,
	preview_jpeg bytea CHECK (octet_length(preview_jpeg) <= 24576),
	CONSTRAINT upload_ticket_storage_key_unique UNIQUE(storage_key),
	CONSTRAINT upload_ticket_expected_bytes_safe_check CHECK (expected_bytes > 0 and expected_bytes <= 9007199254740991)
);

CREATE TABLE block (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	blocker_id uuid NOT NULL,
	blocked_id uuid NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL
);

CREATE TABLE storage_deletion (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	namespace text NOT NULL,
	storage_key text NOT NULL,
	abort_upload boolean DEFAULT false NOT NULL,
	reason text NOT NULL,
	source_type text NOT NULL,
	source_id text,
	next_attempt_at timestamptz DEFAULT now() NOT NULL,
	attempts integer DEFAULT 0 NOT NULL,
	revision integer DEFAULT 1 NOT NULL,
	last_error text,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT storage_deletion_namespace_check CHECK (namespace in ('clips', 'thumbnails', 'assets')),
	CONSTRAINT storage_deletion_attempts_check CHECK (attempts >= 0),
	CONSTRAINT storage_deletion_revision_check CHECK (revision > 0),
	CONSTRAINT storage_deletion_key_check CHECK (char_length(storage_key) between 1 and 2048),
	CONSTRAINT storage_deletion_reason_check CHECK (char_length(btrim(reason)) between 1 and 500),
	CONSTRAINT storage_deletion_source_type_check CHECK (char_length(btrim(source_type)) between 1 and 100),
	CONSTRAINT storage_deletion_source_id_check CHECK (source_id is null or char_length(btrim(source_id)) between 1 and 500)
);

CREATE TABLE user_theme (
	user_id uuid NOT NULL,
	id text NOT NULL,
	name text NOT NULL,
	variants jsonb NOT NULL,
	guided boolean DEFAULT false NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT user_theme_user_id_id_pk PRIMARY KEY(user_id, id),
	CONSTRAINT user_theme_variants_check CHECK (jsonb_typeof(variants) = 'array' and jsonb_array_length(variants) > 0)
);

CREATE TABLE webhook (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	name text NOT NULL,
	provider text NOT NULL,
	url text NOT NULL,
	secret text,
	enabled boolean DEFAULT true NOT NULL,
	last_delivery_at timestamptz,
	last_delivery_status integer,
	last_delivery_error text,
	consecutive_failures integer DEFAULT 0 NOT NULL,
	deliver_after timestamptz,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT webhook_provider_check CHECK (provider in ('discord', 'fluxer', 'generic'))
);

CREATE TABLE webhook_delivery (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	webhook_id uuid NOT NULL,
	clip_id uuid,
	event text NOT NULL,
	dedup_key text NOT NULL,
	status text DEFAULT 'pending' NOT NULL,
	attempts integer DEFAULT 0 NOT NULL,
	next_attempt_at timestamptz DEFAULT now() NOT NULL,
	response_status integer,
	discord_message_id text,
	error text,
	created_at timestamptz DEFAULT now() NOT NULL,
	delivered_at timestamptz,
	CONSTRAINT webhook_delivery_event_check CHECK (event in ('clip.published')),
	CONSTRAINT webhook_delivery_status_check CHECK (status in ('pending', 'succeeded', 'failed'))
);

CREATE TABLE auth_account (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	user_id uuid NOT NULL,
	provider_id text NOT NULL,
	issuer text NOT NULL,
	uid_claim text DEFAULT 'sub' NOT NULL,
	provider_account_id text NOT NULL,
	account_label text,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT auth_account_issuer_check CHECK (issuer <> ''),
	CONSTRAINT auth_account_uid_claim_check CHECK (uid_claim <> '')
);

CREATE TABLE auth_challenge (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	user_id uuid,
	purpose text NOT NULL,
	identifier text NOT NULL,
	challenge text NOT NULL,
	payload jsonb DEFAULT '{}'::jsonb NOT NULL,
	expires_at timestamptz NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL
);

CREATE TABLE auth_session (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	token_hash text NOT NULL,
	user_id uuid NOT NULL,
	expires_at timestamptz NOT NULL,
	ip_address text,
	user_agent text,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	last_seen_at timestamptz DEFAULT now() NOT NULL,
	client_kind text DEFAULT 'web' NOT NULL,
	device_name text,
	permissions text[] DEFAULT '{}'::text[] NOT NULL,
	CONSTRAINT auth_session_permissions_valid_check CHECK (
		permissions <@ ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write', 'clips:moderate', 'games:manage', 'users:manage', 'instance:manage'
		]::text[]
	),
	CONSTRAINT auth_session_device_permissions_check CHECK (
		(client_kind = 'web' AND cardinality(permissions) = 0)
		OR (client_kind = 'device' AND cardinality(permissions) > 0)
	),
	CONSTRAINT auth_session_token_hash_unique UNIQUE(token_hash),
	CONSTRAINT auth_session_client_kind_check CHECK (client_kind in ('web', 'device')),
	CONSTRAINT auth_session_device_name_check CHECK (device_name is null or (client_kind = 'device' and char_length(device_name) between 1 and 64))
);

CREATE TABLE "user" (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	username text NOT NULL,
	display_name text,
	image text,
	banner text,
	status text DEFAULT 'active' NOT NULL,
	disabled_at timestamptz,
	admin_suspended_at timestamptz,
	deletion_requested_at timestamptz,
	storage_quota_mode text DEFAULT 'inherit' NOT NULL,
	storage_quota_bytes bigint,
	clip_announcements_enabled boolean DEFAULT true NOT NULL,
	theme_preferences jsonb,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT user_status_check CHECK (status in ('active', 'disabled')),
	CONSTRAINT user_deletion_check CHECK (deletion_requested_at is null or status = 'disabled'),
	CONSTRAINT user_admin_suspension_check CHECK (admin_suspended_at is null or status = 'disabled'),
	CONSTRAINT user_storage_quota_mode_check CHECK (storage_quota_mode IN ('inherit', 'limit', 'unlimited')),
	CONSTRAINT user_storage_quota_check CHECK (
		(storage_quota_mode = 'limit' AND storage_quota_bytes IS NOT NULL
			AND storage_quota_bytes > 0 AND storage_quota_bytes <= 9007199254740991)
		OR (storage_quota_mode <> 'limit' AND storage_quota_bytes IS NULL)
	)
);

CREATE TABLE user_passkey (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	user_id uuid NOT NULL,
	credential_id text NOT NULL,
	public_key text NOT NULL,
	counter bigint DEFAULT 0 NOT NULL,
	name text,
	device_type text NOT NULL,
	backed_up boolean DEFAULT false NOT NULL,
	transports text,
	aaguid text,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	last_used_at timestamptz,
	CONSTRAINT user_passkey_credential_id_unique UNIQUE(credential_id)
);

CREATE TABLE user_recovery_key (
	user_id uuid PRIMARY KEY NOT NULL,
	secret_hash text NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL
);

CREATE TABLE permission_group (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	slug text NOT NULL,
	name text NOT NULL,
	permissions text[] DEFAULT '{}'::text[] NOT NULL,
	is_system boolean DEFAULT false NOT NULL,
	is_default boolean DEFAULT false NOT NULL,
	oidc_claim_value text,
	storage_quota_mode text DEFAULT 'inherit' NOT NULL,
	storage_quota_bytes bigint,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT permission_group_slug_unique UNIQUE (slug),
	CONSTRAINT permission_group_slug_check CHECK (slug ~ '^[a-z0-9][a-z0-9_-]{0,63}$'),
	CONSTRAINT permission_group_name_check CHECK (char_length(btrim(name)) between 1 and 64),
	CONSTRAINT permission_group_oidc_claim_value_check CHECK (oidc_claim_value is null or char_length(btrim(oidc_claim_value)) between 1 and 128),
	CONSTRAINT permission_group_permissions_valid_check CHECK (
		permissions <@ ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write', 'clips:moderate', 'games:manage', 'users:manage', 'instance:manage'
		]::text[]
	),
	CONSTRAINT permission_group_storage_quota_mode_check CHECK (storage_quota_mode IN ('inherit', 'limit', 'unlimited')),
	CONSTRAINT permission_group_storage_quota_check CHECK (
		(storage_quota_mode = 'limit' AND storage_quota_bytes IS NOT NULL
			AND storage_quota_bytes > 0 AND storage_quota_bytes <= 9007199254740991)
		OR (storage_quota_mode <> 'limit' AND storage_quota_bytes IS NULL)
	)
);

INSERT INTO permission_group (slug, name, permissions, is_system, is_default, storage_quota_mode) VALUES
	(
		'admin',
		'Admin',
		ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write', 'clips:moderate', 'games:manage', 'users:manage', 'instance:manage'
		]::text[],
		true,
		false,
		'unlimited'
	),
	(
		'moderator',
		'Moderator',
		ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write', 'clips:moderate', 'games:manage'
		]::text[],
		false,
		false,
		'inherit'
	),
	(
		'member',
		'Member',
		ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write'
		]::text[],
		false,
		true,
		'inherit'
	),
	(
		'viewer',
		'Viewer',
		ARRAY['clips:read', 'profile:write']::text[],
		false,
		false,
		'inherit'
	);

CREATE TABLE user_group (
	user_id uuid NOT NULL REFERENCES public."user"(id) ON DELETE CASCADE,
	group_id uuid NOT NULL REFERENCES public.permission_group(id) ON DELETE CASCADE,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT user_group_pk PRIMARY KEY (user_id, group_id)
);

CREATE INDEX user_group_group_id_idx ON user_group (group_id);

CREATE TABLE api_token (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	user_id uuid NOT NULL REFERENCES public."user"(id) ON DELETE CASCADE,
	name text NOT NULL,
	token_prefix text NOT NULL,
	token_hash text NOT NULL,
	permissions text[] NOT NULL,
	expires_at timestamptz,
	last_used_at timestamptz,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT api_token_token_hash_unique UNIQUE (token_hash),
	CONSTRAINT api_token_name_check CHECK (char_length(btrim(name)) between 1 and 64),
	CONSTRAINT api_token_prefix_check CHECK (char_length(token_prefix) between 8 and 24),
	CONSTRAINT api_token_permissions_nonempty_check CHECK (cardinality(permissions) > 0),
	CONSTRAINT api_token_permissions_valid_check CHECK (
		permissions <@ ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write', 'clips:moderate', 'games:manage', 'users:manage', 'instance:manage'
		]::text[]
	)
);

CREATE INDEX api_token_user_id_idx ON api_token (user_id, created_at DESC);

ALTER TABLE user_recovery_key ADD CONSTRAINT user_recovery_key_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE clip ADD CONSTRAINT clip_author_id_user_id_fk FOREIGN KEY (author_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE clip ADD CONSTRAINT clip_game_id_game_id_fk FOREIGN KEY (game_id) REFERENCES public.game(id) ON DELETE set null;
ALTER TABLE clip_mention ADD CONSTRAINT clip_mention_clip_id_clip_id_fk FOREIGN KEY (clip_id) REFERENCES public.clip(id) ON DELETE cascade;
ALTER TABLE clip_mention ADD CONSTRAINT clip_mention_mentioned_user_id_user_id_fk FOREIGN KEY (mentioned_user_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE clip_rendition ADD CONSTRAINT clip_rendition_clip_id_clip_id_fk FOREIGN KEY (clip_id) REFERENCES public.clip(id) ON DELETE cascade;
ALTER TABLE clip_tag ADD CONSTRAINT clip_tag_clip_id_clip_id_fk FOREIGN KEY (clip_id) REFERENCES public.clip(id) ON DELETE cascade;
ALTER TABLE clip_view ADD CONSTRAINT clip_view_clip_id_clip_id_fk FOREIGN KEY (clip_id) REFERENCES public.clip(id) ON DELETE cascade;
ALTER TABLE clip_view ADD CONSTRAINT clip_view_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE set null;
ALTER TABLE upload_ticket ADD CONSTRAINT upload_ticket_target_id_clip_id_fk FOREIGN KEY (target_id) REFERENCES public.clip(id) ON DELETE cascade;
ALTER TABLE upload_ticket ADD CONSTRAINT upload_ticket_owner_id_user_id_fk FOREIGN KEY (owner_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE block ADD CONSTRAINT block_blocker_id_user_id_fk FOREIGN KEY (blocker_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE block ADD CONSTRAINT block_blocked_id_user_id_fk FOREIGN KEY (blocked_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE user_theme ADD CONSTRAINT user_theme_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE webhook_delivery ADD CONSTRAINT webhook_delivery_webhook_id_webhook_id_fk FOREIGN KEY (webhook_id) REFERENCES public.webhook(id) ON DELETE cascade;
ALTER TABLE webhook_delivery ADD CONSTRAINT webhook_delivery_clip_id_clip_id_fk FOREIGN KEY (clip_id) REFERENCES public.clip(id) ON DELETE cascade;
ALTER TABLE auth_account ADD CONSTRAINT auth_account_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE auth_challenge ADD CONSTRAINT auth_challenge_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE auth_session ADD CONSTRAINT auth_session_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE cascade;
ALTER TABLE user_passkey ADD CONSTRAINT user_passkey_user_id_user_id_fk FOREIGN KEY (user_id) REFERENCES public."user"(id) ON DELETE cascade;

CREATE UNIQUE INDEX clip_author_upload_dedup_idx
	ON clip (author_id, upload_dedup_key)
	WHERE upload_dedup_key IS NOT NULL AND status IN ('pending', 'processing', 'ready');
CREATE INDEX clip_author_listed_at_idx ON clip (author_id, coalesce(published_at, created_at) DESC, id);
CREATE INDEX clip_privacy_published_idx ON clip (privacy, published_at);
CREATE INDEX clip_ready_visible_recent_idx ON clip (media_kind, published_at DESC, id) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX clip_ready_visible_top_idx ON clip (media_kind, view_count DESC NULLS LAST, published_at DESC NULLS LAST, id) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX clip_pending_upload_cleanup_idx ON clip (upload_cleanup_at, id) WHERE status = 'pending' and upload_cleanup_at is not null;
CREATE INDEX clip_ready_fingerprint_idx ON clip (id) WHERE status = 'ready' and source_key is not null;
CREATE INDEX clip_thumbnail_sweep_idx ON clip (id) WHERE status = 'ready' and source_key is not null and thumb_key is null and thumb_failed_at is null;
CREATE INDEX clip_trim_cut_mismatch_idx ON clip (id) WHERE status = 'ready' and media_kind = 'video' and source_key is not null and ((trim_start_ms is not null and trim_end_ms is not null) <> (cut_key is not null));
CREATE INDEX clip_encode_request_claim_idx ON clip (encode_priority, encode_run_after, encode_requested_at, id) WHERE encode_request_id is not null;
CREATE INDEX clip_encode_generation_claim_idx ON clip (encode_generation, id) WHERE status = 'ready' and source_key is not null;
CREATE INDEX clip_encode_active_idx ON clip (encode_locked_at) WHERE encode_run_id is not null;
CREATE INDEX clip_game_published_idx ON clip (game_id, published_at);
CREATE INDEX clip_game_key_idx ON clip (game_key, game_id) WHERE game_id IS NOT NULL AND game IS NOT NULL;
CREATE INDEX clip_ready_visible_game_recent_idx ON clip (game_id, media_kind, published_at DESC, id) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX clip_ready_visible_game_top_idx ON clip (game_id, media_kind, view_count DESC NULLS LAST, published_at DESC NULLS LAST, id) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX clip_source_key_lower_idx ON clip (lower(source_key)) WHERE source_key is not null;
CREATE INDEX clip_waveform_key_lower_idx ON clip (lower(waveform_key)) WHERE waveform_key is not null;
CREATE INDEX clip_cut_key_lower_idx ON clip (lower(cut_key)) WHERE cut_key is not null;
CREATE INDEX clip_thumb_key_lower_idx ON clip (lower(thumb_key)) WHERE thumb_key is not null;
CREATE INDEX clip_mention_user_idx ON clip_mention (mentioned_user_id);
CREATE UNIQUE INDEX clip_rendition_clip_name_idx ON clip_rendition (clip_id, name);
CREATE INDEX clip_rendition_storage_key_lower_idx ON clip_rendition (lower(storage_key));
CREATE INDEX clip_tag_tag_idx ON clip_tag (tag text_pattern_ops, clip_id);
CREATE INDEX clip_view_user_clip_idx ON clip_view (user_id, clip_id);
CREATE INDEX game_name_idx ON game (name);
CREATE INDEX game_name_key_idx ON game (name_key);
CREATE INDEX game_hero_url_base_lower_idx ON game (lower(split_part(coalesce(hero_url, ''), '?', 1))) WHERE hero_url is not null;
CREATE INDEX game_grid_url_base_lower_idx ON game (lower(split_part(coalesce(grid_url, ''), '?', 1))) WHERE grid_url is not null;
CREATE INDEX game_logo_url_base_lower_idx ON game (lower(split_part(coalesce(logo_url, ''), '?', 1))) WHERE logo_url is not null;
CREATE INDEX game_icon_url_base_lower_idx ON game (lower(split_part(coalesce(icon_url, ''), '?', 1))) WHERE icon_url is not null;
CREATE INDEX upload_ticket_target_idx ON upload_ticket (target_id);
CREATE INDEX upload_ticket_owner_idx ON upload_ticket (owner_id);
CREATE INDEX upload_ticket_storage_key_lower_idx ON upload_ticket (lower(storage_key));
CREATE UNIQUE INDEX block_pair_idx ON block (blocker_id, blocked_id);
CREATE INDEX block_blocked_idx ON block (blocked_id);
CREATE UNIQUE INDEX storage_deletion_object_idx ON storage_deletion (namespace, storage_key);
CREATE INDEX storage_deletion_next_attempt_idx ON storage_deletion (next_attempt_at, created_at);
CREATE UNIQUE INDEX webhook_delivery_dedup_idx ON webhook_delivery (webhook_id, dedup_key);
CREATE INDEX webhook_delivery_clip_idx ON webhook_delivery (clip_id);
CREATE INDEX webhook_delivery_next_idx ON webhook_delivery (webhook_id, next_attempt_at, created_at) WHERE status = 'pending';
CREATE UNIQUE INDEX auth_account_identity_idx ON auth_account (provider_id, issuer, uid_claim, provider_account_id);
CREATE INDEX auth_account_user_idx ON auth_account (user_id);
CREATE INDEX auth_challenge_user_idx ON auth_challenge (user_id);
CREATE INDEX auth_challenge_expires_at_idx ON auth_challenge (expires_at);
CREATE INDEX auth_challenge_purpose_identifier_idx ON auth_challenge (purpose, identifier);
CREATE INDEX auth_session_user_idx ON auth_session (user_id);
CREATE INDEX auth_session_expires_at_idx ON auth_session (expires_at);
CREATE INDEX user_pending_deletion_idx ON "user" (deletion_requested_at, id) WHERE deletion_requested_at IS NOT NULL;
CREATE INDEX user_disabled_idx ON "user" (id) WHERE disabled_at IS NOT NULL;
CREATE UNIQUE INDEX user_username_lower_unique ON "user" (lower(username));
CREATE INDEX user_image_base_lower_idx ON "user" (lower(split_part(coalesce(image, ''), '?', 1))) WHERE image is not null;
CREATE INDEX user_banner_base_lower_idx ON "user" (lower(split_part(coalesce(banner, ''), '?', 1))) WHERE banner is not null;
CREATE INDEX user_passkey_user_idx ON user_passkey (user_id);
CREATE INDEX clip_listed_title_trgm_idx ON clip USING gin (title gin_trgm_ops) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX clip_listed_description_trgm_idx ON clip USING gin (description gin_trgm_ops) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX clip_listed_game_trgm_idx ON clip USING gin (game gin_trgm_ops) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX clip_listed_author_idx ON clip (author_id) INCLUDE (media_kind, game_id) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX clip_listed_game_idx ON clip (game_id, game, media_kind, author_id) WHERE status = 'ready' and privacy = 'public';
CREATE INDEX game_name_trgm_idx ON game USING gin (name gin_trgm_ops);
CREATE INDEX game_slug_trgm_idx ON game USING gin (slug gin_trgm_ops);
CREATE INDEX user_username_trgm_idx ON "user" USING gin (username gin_trgm_ops);
