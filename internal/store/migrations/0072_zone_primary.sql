-- Primärer Bereich: höchstens ein Bereich ist "Primär" und ersetzt das
-- künstliche Zuhause aus den Standort-Einstellungen. Primär setzt einen Ort
-- voraus und schließt "zählt als Zuhause" (is_home) ein; beides prüft der
-- Kern beim Speichern. Bestehende Bereiche bleiben unverändert (0 = nicht
-- primär); die einmalige Umstellung der Bestandsdaten (welcher Bereich
-- primär wird) macht der Kern beim Start (mobile.Service.MigrateHome).
ALTER TABLE zones ADD COLUMN is_primary INTEGER NOT NULL DEFAULT 0;

-- Als zweite Sicherung höchstens ein primärer Bereich.
CREATE UNIQUE INDEX zones_one_primary ON zones(is_primary) WHERE is_primary = 1;
