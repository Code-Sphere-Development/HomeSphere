-- Ein Bereich kann zum Zuhause gehören: Wer sich darin aufhält, gilt als
-- anwesend (zusätzlich zum Zuhause aus den Einstellungen). Bestehende
-- Bereiche bleiben unverändert (0 = zählt nicht als Zuhause).
ALTER TABLE zones ADD COLUMN is_home INTEGER NOT NULL DEFAULT 0;
