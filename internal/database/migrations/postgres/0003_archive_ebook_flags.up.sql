-- Persist the availability of the offline archive and ebook so listing
-- bookmarks does not need to stat every file on (potentially slow) storage.
-- The columns are backfilled from the actual storage state after the
-- migration has finished (see BookmarksDomain.ReconcileBookmarkAvailability).
ALTER TABLE bookmark
ADD COLUMN has_archive BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE bookmark
ADD COLUMN has_ebook BOOLEAN NOT NULL DEFAULT FALSE;
