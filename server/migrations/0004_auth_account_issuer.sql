-- A subject identifies a person only at the issuer that assigned it. A link
-- whose issuer is NULL matches no sign-in.
ALTER TABLE auth_account ADD COLUMN issuer text;

-- The same goes for the claim the subject was read from. That one is 'sub'
-- unless the instance was set up to use another.
ALTER TABLE auth_account ADD COLUMN uid_claim text NOT NULL DEFAULT 'sub';

DROP INDEX auth_account_provider_account_idx;
CREATE UNIQUE INDEX auth_account_identity_idx ON auth_account (provider_id, issuer, uid_claim, provider_account_id);
