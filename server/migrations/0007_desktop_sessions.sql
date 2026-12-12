ALTER TABLE "auth_session"
  ADD COLUMN "client_kind" text NOT NULL DEFAULT 'web',
  ADD COLUMN "device_name" text,
  ADD CONSTRAINT "auth_session_client_kind_check" CHECK ("client_kind" IN ('web', 'desktop')),
  ADD CONSTRAINT "auth_session_device_name_check" CHECK (
    "device_name" IS NULL OR ("client_kind" = 'desktop' AND char_length("device_name") BETWEEN 1 AND 64)
  );
