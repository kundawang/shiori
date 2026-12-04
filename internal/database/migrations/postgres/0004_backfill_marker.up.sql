-- Marker that the has_archive/has_ebook columns have been backfilled from the
-- actual storage state. The application performs the backfill once after this
-- migration and flips the flag, so normal startups never scan the storage.
ALTER TABLE shiori_system
ADD COLUMN availability_backfilled BOOLEAN NOT NULL DEFAULT FALSE;
