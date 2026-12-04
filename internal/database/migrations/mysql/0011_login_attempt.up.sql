CREATE TABLE IF NOT EXISTS login_attempt (
    username       VARCHAR(100) NOT NULL,
    ip             VARCHAR(64)  NOT NULL,
    failures       INT          NOT NULL DEFAULT 0,
    last_failed_at TIMESTAMP    NOT NULL,
    PRIMARY KEY (username, ip)
);
