package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// TestSqliteAvailabilityMigration simulates an old library (schema without the
// availability columns) and verifies the migration adds the columns with safe
// defaults and the backfill marker starts unset.
func TestSqliteAvailabilityMigration(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "shiori-old.db")

	// Build a database at the pre-feature schema (0.6.0): bookmark without
	// has_archive/has_ebook, shiori_system without the backfill marker.
	raw, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err)
	_, err = raw.Exec(`CREATE TABLE shiori_system(database_schema_version TEXT NOT NULL DEFAULT '0.0.0');
INSERT INTO shiori_system(database_schema_version) VALUES('0.6.0');
CREATE TABLE bookmark(
	id INTEGER NOT NULL PRIMARY KEY,
	url TEXT NOT NULL,
	title TEXT NOT NULL,
	excerpt TEXT NOT NULL DEFAULT "",
	author TEXT NOT NULL DEFAULT "",
	public INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
	modified_at TEXT NULL,
	has_content BOOLEAN DEFAULT FALSE NOT NULL,
	CONSTRAINT bookmark_url_UNIQUE UNIQUE(url)
);
CREATE VIRTUAL TABLE bookmark_content USING fts5(title, content, html, docid);
CREATE TABLE tag(id INTEGER NOT NULL PRIMARY KEY, name TEXT NOT NULL UNIQUE);
CREATE TABLE bookmark_tag(
	bookmark_id INTEGER NOT NULL,
	tag_id INTEGER NOT NULL,
	PRIMARY KEY(bookmark_id, tag_id)
);
INSERT INTO bookmark(id, url, title, created_at, modified_at)
	VALUES(1, 'https://example.com/one', 'One', '2024-01-01 00:00:00', '2024-01-01 00:00:00');
INSERT INTO bookmark_content(docid, title, content, html) VALUES(1, 'One', '', '');
`)
	require.NoError(t, err)
	require.NoError(t, raw.Close())

	// Opening and migrating must bring the old schema up safely.
	db, err := OpenSQLiteDatabase(ctx, dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { db.WriterDB().Close() })
	require.NoError(t, db.Migrate(ctx))

	version, err := db.GetDatabaseSchemaVersion(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.8.0", version)

	// The marker exists and starts unset, so the startup backfill will run.
	backfilled, err := db.IsBookmarkAvailabilityBackfilled(ctx)
	require.NoError(t, err)
	assert.False(t, backfilled)

	// Existing rows default to false instead of failing the migration.
	stored, ok, err := db.GetBookmark(ctx, 1, "")
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, stored.HasArchive)
	assert.False(t, stored.HasEbook)

	// The flags round-trip through the new columns.
	require.NoError(t, db.UpdateBookmarkAvailability(ctx, 1, true, false))
	stored, ok, err = db.GetBookmark(ctx, 1, "")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, stored.HasArchive)
	assert.False(t, stored.HasEbook)

	// SaveBookmarks must persist the flags on update too.
	stored.Title = "One updated"
	saved, err := db.SaveBookmarks(ctx, false, stored)
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.True(t, saved[0].HasArchive)

	listed, err := db.GetBookmarks(ctx, model.DBGetBookmarksOptions{})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.True(t, listed[0].HasArchive)
	assert.False(t, listed[0].HasEbook)

	// Flipping the marker persists.
	require.NoError(t, db.SetBookmarkAvailabilityBackfilled(ctx))
	backfilled, err = db.IsBookmarkAvailabilityBackfilled(ctx)
	require.NoError(t, err)
	assert.True(t, backfilled)

	// Re-running migrations on an up-to-date database is a no-op.
	require.NoError(t, db.Migrate(ctx))
	version, err = db.GetDatabaseSchemaVersion(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0.8.0", version)
}

// TestSqliteAvailabilityDefaultsOnFreshDB verifies a brand new database has
// the columns and marker ready, with false defaults for new bookmarks.
func TestSqliteAvailabilityDefaultsOnFreshDB(t *testing.T) {
	ctx := context.Background()
	db, err := sqliteTestDatabaseFactory(t, ctx)
	require.NoError(t, err)

	saved, err := db.SaveBookmarks(ctx, true, model.BookmarkDTO{
		URL:   "https://example.com/fresh",
		Title: "Fresh",
	})
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.False(t, saved[0].HasArchive)
	assert.False(t, saved[0].HasEbook)

	require.NoError(t, db.UpdateBookmarkAvailability(ctx, saved[0].ID, true, true))
	got, ok, err := db.GetBookmark(ctx, saved[0].ID, "")
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, got.HasArchive)
	assert.True(t, got.HasEbook)

	// Sanity: marker column exists on fresh schema.
	backfilled, err := db.IsBookmarkAvailabilityBackfilled(ctx)
	require.NoError(t, err)
	assert.False(t, backfilled)
}
