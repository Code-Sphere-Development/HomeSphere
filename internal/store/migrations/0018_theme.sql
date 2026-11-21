-- Colour scheme (light/dark/auto) per user and per client. NULL inherits:
-- client -> user -> 'auto' (follow the system setting).
ALTER TABLE users ADD COLUMN theme TEXT NULL CHECK (theme IN ('light','dark','auto'));
ALTER TABLE clients ADD COLUMN theme TEXT NULL CHECK (theme IN ('light','dark','auto'));
