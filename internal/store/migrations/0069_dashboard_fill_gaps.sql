-- "Platz auffüllen" eines Dashboards: 1 = die Anzeige schiebt Widgets nach
-- oben, wenn darüber Platz frei ist (bisheriges Verhalten); 0 = jedes Widget
-- bleibt an seiner gespeicherten Stelle. Bestehende Dashboards behalten 1.
ALTER TABLE dashboards ADD COLUMN fill_gaps INTEGER NOT NULL DEFAULT 1;
