CREATE TABLE permission_group (
	id uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	slug text NOT NULL,
	name text NOT NULL,
	permissions text[] DEFAULT '{}'::text[] NOT NULL,
	is_system boolean DEFAULT false NOT NULL,
	is_default boolean DEFAULT false NOT NULL,
	oidc_claim_value text,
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
	)
);

INSERT INTO permission_group (slug, name, permissions, is_system, is_default) VALUES
	(
		'admin',
		'Admin',
		ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write', 'clips:moderate', 'games:manage', 'users:manage', 'instance:manage'
		]::text[],
		true,
		false
	),
	(
		'moderator',
		'Moderator',
		ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write', 'clips:moderate', 'games:manage'
		]::text[],
		false,
		false
	),
	(
		'member',
		'Member',
		ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write'
		]::text[],
		false,
		true
	),
	(
		'viewer',
		'Viewer',
		ARRAY['clips:read', 'profile:write']::text[],
		false,
		false
	);

CREATE TABLE user_group (
	user_id uuid NOT NULL REFERENCES public."user"(id) ON DELETE CASCADE,
	group_id uuid NOT NULL REFERENCES public.permission_group(id) ON DELETE CASCADE,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT user_group_pk PRIMARY KEY (user_id, group_id)
);

CREATE INDEX user_group_group_id_idx ON user_group (group_id);

INSERT INTO user_group (user_id, group_id)
SELECT u.id, g.id
FROM public."user" u
JOIN permission_group g ON g.slug = CASE WHEN u.role = 'admin' THEN 'admin' ELSE 'member' END;

ALTER TABLE public."user"
	DROP CONSTRAINT user_role_check,
	DROP COLUMN role;

-- The OIDC role claim became the groups claim. A saved claim name carries
-- over, and where accounts are already linked to the provider the claim keeps
-- applying on every sign-in, as the role claim always did.
UPDATE instance_setting
SET value = (value - 'roleClaim') || jsonb_build_object('groupsClaim', value -> 'roleClaim')
WHERE key = 'oidc' AND jsonb_typeof(value) = 'object' AND value ? 'roleClaim';

INSERT INTO instance_setting (key, value)
SELECT 'oidc', '{"manageGroups": true}'::jsonb
WHERE EXISTS (SELECT 1 FROM auth_account WHERE provider_id = 'oidc')
ON CONFLICT (key) DO UPDATE
	SET value = instance_setting.value || EXCLUDED.value
	WHERE jsonb_typeof(instance_setting.value) = 'object';

ALTER TABLE auth_session
	ADD COLUMN permissions text[] DEFAULT '{}'::text[] NOT NULL;

UPDATE auth_session
SET permissions = CASE
	WHEN client_kind = 'device' AND scope = 'upload_draft' THEN ARRAY['clips:upload_draft']::text[]
	WHEN client_kind = 'device' THEN ARRAY[
		'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
		'profile:write', 'clips:moderate', 'games:manage', 'users:manage', 'instance:manage'
	]::text[]
	ELSE '{}'::text[]
END;

ALTER TABLE auth_session
	DROP CONSTRAINT auth_session_scope_check,
	DROP CONSTRAINT auth_session_device_scope_check,
	DROP COLUMN scope,
	ADD CONSTRAINT auth_session_permissions_valid_check CHECK (
		permissions <@ ARRAY[
			'clips:read', 'clips:upload_draft', 'clips:upload', 'clips:write', 'clips:delete',
			'profile:write', 'clips:moderate', 'games:manage', 'users:manage', 'instance:manage'
		]::text[]
	),
	ADD CONSTRAINT auth_session_device_permissions_check CHECK (
		(client_kind = 'web' AND cardinality(permissions) = 0)
		OR (client_kind = 'device' AND cardinality(permissions) > 0)
	);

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
