CREATE TABLE IF NOT EXISTS login_attempt (
    username       TEXT        NOT NULL,
    ip             TEXT        NOT NULL,
    failures       INTEGER     NOT NULL DEFAULT 0,
    last_failed_at TIMESTAMP   NOT NULL,
    PRIMARY KEY (username, ip)
);
