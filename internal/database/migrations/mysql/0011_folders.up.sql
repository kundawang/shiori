-- Nested, per-user folders and bookmark ownership.
-- SQL NULL on parent_id means the folder is at the root of the user's tree
-- (exposed as parentId = 0 by the application).
CREATE TABLE IF NOT EXISTS folder(
    id        INT(11)      NOT NULL AUTO_INCREMENT,
    user_id   INT(11)      NOT NULL,
    parent_id INT(11),
    name      VARCHAR(250) NOT NULL,
    PRIMARY KEY(id),
    KEY idx_folder_user_id (user_id),
    KEY idx_folder_parent_id (parent_id),
    CONSTRAINT folder_owner_FK FOREIGN KEY(user_id) REFERENCES account(id) ON DELETE CASCADE,
    CONSTRAINT folder_parent_FK FOREIGN KEY(parent_id) REFERENCES folder(id) ON DELETE CASCADE
) CHARACTER SET utf8mb4;
