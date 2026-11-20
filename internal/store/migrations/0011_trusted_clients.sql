-- A trusted client (Endgerät) has completed a full login (password and,
-- if enrolled, the second factor). The account lock does not block sign-in
-- attempts from such a client of its own user, so an attacker cannot lock
-- the owner out; auth_failures.client_id lets the client lose that trust
-- after too many failures of its own.
ALTER TABLE clients ADD COLUMN trusted_at TEXT NULL;
ALTER TABLE auth_failures ADD COLUMN client_id TEXT NULL;
