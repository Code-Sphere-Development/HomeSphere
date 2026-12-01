-- Systemsprache: der zuletzt vom Plugin gemeldete Name eines Geräts bzw. einer
-- Funktion. Ist name == plugin_name, folgt der Name dem Plugin (z. B. nach
-- einem Wechsel der Systemsprache); weicht er ab, hat ihn der Benutzer selbst
-- vergeben und er bleibt erhalten. NULL (vorhandene Zeilen, Import): noch
-- unbekannt, der Name bleibt, bis er mit der Meldung des Plugins übereinstimmt.
ALTER TABLE devices ADD COLUMN plugin_name TEXT NULL;
ALTER TABLE capabilities ADD COLUMN plugin_name TEXT NULL;
