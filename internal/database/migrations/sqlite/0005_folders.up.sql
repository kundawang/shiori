-- Nested, per-user folders and bookmark ownership.
-- SQL NULL on parent_id means the folder is at the root of the user's tree
-- (exposed as parentId = 0 by the application).
CREATE TABLE IF NOT EXISTS folder(
    id        INTEGER NOT NULL,
    user_id   INTEGER NOT NULL,
    parent_id INTEGER,
    name      TEXT    NOT NULL,
    CONSTRAINT folder_PK PRIMARY KEY(id),
    CONSTRAINT folder_owner_FK FOREIGN KEY(user_id) REFERENCES account(id) ON DELETE CASCADE,
    CONSTRAINT folder_parent_FK FOREIGN KEY(parent_id) REFERENCES folder(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_folder_user_id ON folder(user_id);
CREATE INDEX IF NOT EXISTS idx_folder_parent_id ON folder(parent_id);

-- Bookmarks gain an optional owning folder; NULL means root (exposed as
-- folderId = 0 by the application). The inline foreign key is allowed by
-- ALTER TABLE ADD COLUMN because the column is nullable and defaults to
-- NULL; it makes bookmarks fall back to the root when their folder is
-- removed, including when an account and its folders are cascaded away.
ALTER TABLE bookmark ADD COLUMN folder_id INTEGER
    REFERENCES folder(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_bookmark_folder_id ON bookmark(folder_id);
