-- Embedded MQTT broker: accounts of external clients (Zigbee2MQTT on another
-- host, other tools) and the broker's retained messages.
CREATE TABLE mqtt_accounts (
    id            TEXT PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    acl_json      TEXT NOT NULL,
    created_at    TEXT NOT NULL
);

CREATE TABLE mqtt_retained (
    topic      TEXT PRIMARY KEY,
    payload    BLOB NOT NULL,
    qos        INTEGER NOT NULL,
    updated_at TEXT NOT NULL
);
