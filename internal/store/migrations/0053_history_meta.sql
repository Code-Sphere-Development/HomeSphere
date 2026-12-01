-- Zeitpunkt des letzten erfolgreichen Prune des Rohverlaufs (store.TimeLayout):
-- nach einem Neustart weiß der Writer, ob die Aufbewahrung überfällig ist.
CREATE TABLE history_meta (
    id             INTEGER PRIMARY KEY CHECK (id = 1),
    last_pruned_at TEXT NOT NULL
);
