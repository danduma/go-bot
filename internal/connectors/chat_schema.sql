CREATE TABLE IF NOT EXISTS connector_chat (
    session TEXT NOT NULL,
    call TEXT NOT NULL,
    delivery TEXT NOT NULL UNIQUE,
    service TEXT NOT NULL,
    continuation TEXT NOT NULL,
    connection TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    error TEXT NOT NULL DEFAULT '',
    -- What the owner ticked, whether Kami asked to make changes, and when the
    -- owner tapped, in Unix nanoseconds.
    parts TEXT NOT NULL DEFAULT '',
    changes INTEGER NOT NULL DEFAULT 0,
    started INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (session, call)
);

-- Only setup progress is durable; the temporary Cloud token and downloaded
-- credential document are discarded after checking.
CREATE TABLE IF NOT EXISTS connector_chat_setup (
    session TEXT NOT NULL,
    call TEXT NOT NULL,
    step TEXT NOT NULL,
    project TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (session, call)
);
