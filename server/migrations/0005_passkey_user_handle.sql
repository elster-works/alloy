-- The WebAuthn user handle the passkey was registered with, base64url. NULL
-- where only the authenticator knows it: until now the first passkey of an
-- account got a random handle that was never stored.
ALTER TABLE user_passkey ADD COLUMN user_handle text;
