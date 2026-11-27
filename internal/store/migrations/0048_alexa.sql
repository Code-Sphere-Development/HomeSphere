-- Alexa als Mitteilungskanal über den Skill „Notify Me“: je Benutzer der
-- Zugangscode des Skills (versiegelt).
CREATE TABLE alexa_links (
    user_id     TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    code_sealed TEXT NOT NULL,
    linked_at   TEXT NOT NULL
);
