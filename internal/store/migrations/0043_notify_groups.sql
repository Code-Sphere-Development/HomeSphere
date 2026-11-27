-- Empfängergruppen für Mitteilungen (nicht die Gerätegruppen): Mitglieder
-- sind Benutzer oder Geräte. Gelöschte Benutzer/Geräte bleiben als Mitglied
-- stehen und werden beim Zustellen übergangen.
CREATE TABLE notify_groups (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
    created_at TEXT NOT NULL
);

CREATE TABLE notify_group_members (
    group_id  TEXT NOT NULL REFERENCES notify_groups(id) ON DELETE CASCADE,
    kind      TEXT NOT NULL CHECK (kind IN ('user', 'device')),
    member_id TEXT NOT NULL,
    PRIMARY KEY (group_id, kind, member_id)
);

-- Kanalauswahl einer Mitteilung (leer: alle Kanäle); gilt auch für die
-- Wiederholungen kritischer Mitteilungen.
ALTER TABLE notifications ADD COLUMN channels_json TEXT NOT NULL DEFAULT '[]';
