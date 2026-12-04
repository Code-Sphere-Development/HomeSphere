-- Benutzer erhalten eine optionale E-Mail-Adresse (Profilfeld). Sie dient der
-- automatischen Zuweisung von Aufgaben aus Plugin-Quellen (Verantwortlicher
-- mit E-Mail). Leer = NULL; gesetzte Adressen sind ohne Groß-/Kleinschreibung
-- eindeutig. Bestehende Benutzer bleiben unverändert (NULL).
ALTER TABLE users ADD COLUMN email TEXT;
CREATE UNIQUE INDEX idx_users_email ON users(lower(email)) WHERE email IS NOT NULL;
