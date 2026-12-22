UPDATE instance_setting
SET
	value = jsonb_set(
		value,
		'{model}',
		to_jsonb(
			'elster-works/funkbild-game-classifier-'
			|| substring(value->>'model' FROM length('zekurio/alloy-game-classifier-') + 1)
		)
	),
	updated_at = now()
WHERE
	key = 'gameIdentification'
	AND jsonb_typeof(value) = 'object'
	AND jsonb_typeof(value->'model') = 'string'
	AND value->>'model' ~ '^zekurio/alloy-game-classifier-(v1|v1-nano|v1-full|poc)(@[A-Za-z0-9][A-Za-z0-9._-]{0,63})?$';
