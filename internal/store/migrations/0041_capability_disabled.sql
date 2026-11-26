-- Deaktivierte Funktionen (Entitäten): nur noch in der Verwaltung (Gerätedetail,
-- Bereich „Deaktiviert“), sonst überall ausgeblendet.
ALTER TABLE capabilities ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;
