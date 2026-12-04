-- Nested, per-user folders and bookmark ownership.
-- SQL NULL on parent_id means the folder is at the root of the user's tree
-- (exposed as parentId = 0 by the application).
CREATE TABLE IF NOT EXISTS folder(
    id        SERIAL,
    user_id   INTEGER      NOT NULL,
    parent_id INTEGER,
    name      VARCHAR(250) NOT NULL,
    PRIMARY KEY(id),
    CONSTRAINT folder_owner_FK FOREIGN KEY(user_id) REFERENCES account(id) ON DELETE CASCADE,
    CONSTRAINT folder_parent_FK FOREIGN KEY(parent_id) REFERENCES folder(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_folder_user_id ON folder(user_id);
CREATE INDEX IF NOT EXISTS idx_folder_parent_id ON folder(parent_id);
