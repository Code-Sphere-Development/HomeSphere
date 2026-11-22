-- Web Push (Spec TP4 §7): the browsers that receive notifications and the
-- core's VAPID key pair. A subscription belongs to one client (device) of a
-- user and disappears with either. The endpoint is unique: the same browser
-- subscribing again as the same user updates the row's client and keys; an
-- endpoint of another user is refused, its owner is never replaced.
-- failures counts consecutive failed pushes, last_ok_at the last accepted
-- one.
CREATE TABLE push_subscriptions (
  id         TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id  TEXT NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
  endpoint   TEXT NOT NULL UNIQUE,
  p256dh     TEXT NOT NULL,
  auth       TEXT NOT NULL,
  created_at TEXT NOT NULL,
  last_ok_at TEXT,
  failures   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX push_subscriptions_user ON push_subscriptions(user_id, created_at, id);

-- The single VAPID key pair; the private key is sealed (internal/secrets).
CREATE TABLE push_vapid (
  id             INTEGER PRIMARY KEY CHECK (id = 1),
  public_key     TEXT NOT NULL,
  private_sealed TEXT NOT NULL
);
