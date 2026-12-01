-- Deaktivierte Geräte: nur noch in der Verwaltung (Geräteliste, Gerätedetail,
-- Kennzeichnung „Deaktiviert“); in Health, Dashboards, Steuerung, Automationen
-- und Verlauf ausgeblendet. Der Zustand wird weiter gespeichert.
ALTER TABLE devices ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;
