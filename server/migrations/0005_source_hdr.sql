-- NULL identifies older sources whose transfer function has yet to be probed.
ALTER TABLE clip ADD COLUMN source_hdr boolean;
