-- Bookmarks gain an optional owning folder; NULL means root (exposed as
-- folderId = 0 by the application).
ALTER TABLE bookmark ADD COLUMN folder_id INT(11);
