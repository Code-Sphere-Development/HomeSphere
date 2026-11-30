-- Zuwachs eines Zahlenwerts je Stunde: Summe der Anstiege, ein Rücksprung
-- (Zähler zurückgesetzt, getauscht, übergelaufen) zählt den neuen Stand.
-- Für Zähler (kWh, m³ …) ist das der Verbrauch, auch über Rücksetzungen.
ALTER TABLE statistics_hourly ADD COLUMN increase REAL;
