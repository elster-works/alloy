-- A subject identifies a person only at the issuer that assigned it. Nothing
-- stored says which issuer an existing link came from, so its issuer stays
-- NULL and matches no sign-in until the operator fills it in (docs/oidc.md).
ALTER TABLE auth_account ADD COLUMN issuer text;

-- The same goes for the claim the subject was read from. That one is 'sub'
-- unless the instance was set up to use another.
ALTER TABLE auth_account ADD COLUMN uid_claim text NOT NULL DEFAULT 'sub';

DROP INDEX auth_account_provider_account_idx;
CREATE UNIQUE INDEX auth_account_identity_idx ON auth_account (provider_id, issuer, uid_claim, provider_account_id);
