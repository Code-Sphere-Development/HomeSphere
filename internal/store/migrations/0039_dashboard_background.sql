-- Hintergrund eines Dashboards als JSON: {"kind":"none"}, {"kind":"preset",
-- "preset":"<id>"} oder {"kind":"image","dim":40}. '{}' gilt als "none".
-- Das Bild liegt als Datei unter <data>/core/dashboards/backgrounds/<id>.
ALTER TABLE dashboards ADD COLUMN background TEXT NOT NULL DEFAULT '{}';
