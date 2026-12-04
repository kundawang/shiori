-- When their folder disappears the foreign key moves bookmarks back to the
-- root, including when an account and its folders are cascaded away.
ALTER TABLE bookmark
    ADD CONSTRAINT bookmark_folder_FK
    FOREIGN KEY(folder_id) REFERENCES folder(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_bookmark_folder_id ON bookmark(folder_id);
