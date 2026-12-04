-- MySQL automatically indexes the foreign key column. The ON DELETE action
-- moves bookmarks back to the root when their folder disappears, including
-- when an account and its folders are cascaded away.
ALTER TABLE bookmark
    ADD CONSTRAINT bookmark_folder_FK
    FOREIGN KEY(folder_id) REFERENCES folder(id) ON DELETE SET NULL;
