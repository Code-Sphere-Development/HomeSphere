-- Kiosk mode per client (wall displays): hides the navigation, shows the start
-- dashboard fitted, returns to it after kiosk_idle_minutes of inactivity and
-- optionally dims between kiosk_dim_from and kiosk_dim_to (local time, HH:MM;
-- both NULL = no dimming; the window may cross midnight).
ALTER TABLE clients ADD COLUMN kiosk INTEGER NOT NULL DEFAULT 0 CHECK (kiosk IN (0,1));
ALTER TABLE clients ADD COLUMN kiosk_idle_minutes INTEGER NOT NULL DEFAULT 5 CHECK (kiosk_idle_minutes BETWEEN 1 AND 120);
ALTER TABLE clients ADD COLUMN kiosk_dim_from TEXT NULL;
ALTER TABLE clients ADD COLUMN kiosk_dim_to TEXT NULL;
