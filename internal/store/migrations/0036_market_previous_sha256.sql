-- Prüfsumme der vorigen Version eines Marktplatz-Pakets: Ein Rollback
-- übernimmt sie als Prüfsumme der dann installierten Version, so dass die
-- Wiederherstellung nach einem Datenbank-Restore die Bytes auch dann
-- festhält, wenn die Quelle diese Version inzwischen nicht mehr anbietet.
ALTER TABLE market_installed ADD COLUMN previous_sha256 TEXT NOT NULL DEFAULT '';
