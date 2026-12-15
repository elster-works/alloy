ALTER TABLE upload_ticket ADD COLUMN preview_jpeg bytea
    CHECK (octet_length(preview_jpeg) <= 24576);
