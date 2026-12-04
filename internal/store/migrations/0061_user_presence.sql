-- Anwesenheit gehört zu Benutzern: Eine Person (helper_persons) mit user_id ist
-- die Anwesenheit dieses Benutzers (Quellen und Entprellzeit bleiben, die
-- Fähigkeit "person:<id>" behält ihre ID). Ein Benutzer hat höchstens eine
-- Anwesenheit. Hatten bisher mehrere Personen denselben Benutzer, behält die
-- älteste die Zuordnung; die übrigen werden "nicht zugeordnet" (user_id NULL),
-- laufen weiter und können in der Verwaltung einem Benutzer zugewiesen oder
-- gelöscht werden. Es geht keine Person und keine Quelle verloren.
UPDATE helper_persons SET user_id = NULL
 WHERE user_id IS NOT NULL
   AND id <> (SELECT p2.id FROM helper_persons p2
               WHERE p2.user_id = helper_persons.user_id
               ORDER BY p2.created_at, p2.id LIMIT 1);

CREATE UNIQUE INDEX idx_helper_persons_user ON helper_persons(user_id) WHERE user_id IS NOT NULL;
