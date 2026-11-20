-- Trust of a client is proven by a dedicated random secret (the sh_trust
-- cookie), not by the client ID, which is visible in client lists and the
-- audit log. Only its SHA-256 is stored; NULL = not trusted. Trust given
-- before this migration (proven by the client ID alone) is withdrawn.
ALTER TABLE clients ADD COLUMN trust_hash TEXT NULL;
UPDATE clients SET trusted_at = NULL;
