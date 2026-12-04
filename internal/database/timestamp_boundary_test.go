package database

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/huandu/go-sqlbuilder"
	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mixedTimestampFixtures are fixed samples of the timestamp representations
// that can end up in the bookmark table after migrating the same bookmark
// between SQLite, MySQL and PostgreSQL instances:
//
//   - legacy Shiori/SQLite TEXT wall time (naive UTC);
//   - ISO-8601 strings carrying explicit DST offsets (imported/migrated data
//     or driver RFC3339Nano output);
//   - canonical UTC RFC3339 ("...Z");
//   - missing ("") and illegal ("garbage") values.
//
// wantAPI is the canonical timezone-aware UTC value the API boundary must
// produce for each row. The expected ByLastModified ordering (instant DESC,
// id DESC tie-break) is pinned by expectedMixedOrder below.
var mixedTimestampFixtures = []struct {
	id      int
	raw     string
	wantAPI string
}{
	{id: 10, raw: "2024-01-15 10:30:00", wantAPI: "2024-01-15T10:30:00Z"},
	{id: 11, raw: "2024-11-03T01:30:00-04:00", wantAPI: "2024-11-03T05:30:00Z"}, // US fall-back EDT
	{id: 12, raw: "2024-11-03T01:30:00-05:00", wantAPI: "2024-11-03T06:30:00Z"}, // US fall-back EST
	{id: 13, raw: "2024-11-03 01:30:00", wantAPI: "2024-11-03T01:30:00Z"},       // naive wall -> UTC
	{id: 14, raw: "2024-03-10T02:30:00-05:00", wantAPI: "2024-03-10T07:30:00Z"}, // US spring gap
	{id: 15, raw: "2024-03-31 03:30:00+02:00", wantAPI: "2024-03-31T01:30:00Z"}, // EU spring forward
	{id: 16, raw: "2024-11-03T05:30:00Z", wantAPI: "2024-11-03T05:30:00Z"},      // same instant as id 11
	{id: 17, raw: "", wantAPI: "0001-01-01T00:00:00Z"},                          // missing
	{id: 18, raw: "garbage", wantAPI: "0001-01-01T00:00:00Z"},                   // illegal
}

// expectedOrder is the total order produced by
// ORDER BY datetime(modified_at) DESC, id DESC on SQLite. The tie at
// 2024-11-03T05:30:00Z between ids 11 and 16 breaks by id descending
// (16 before 11); NULL/illegal instants sort last with id descending
// (18 before 17).
var expectedMixedOrder = []int{12, 16, 11, 13, 15, 14, 10, 18, 17}

// insertMixedFixtures writes the fixed mixed-format samples directly into the
// bookmark table (plus the FTS content rows that SaveBookmarks would normally
// create) so every historical/driver representation is present at once.
func insertMixedFixtures(t *testing.T, ctx context.Context, db model.DB, urlPrefix string) {
	t.Helper()

	for _, fx := range mixedTimestampFixtures {
		_, err := db.WriterDB().ExecContext(ctx, `
			INSERT INTO bookmark
				(id, url, title, excerpt, author, public, created_at, modified_at, has_content)
			VALUES (?, ?, ?, '', '', 0, '2024-01-01 00:00:00', ?, 0)`,
			fx.id,
			urlPrefix+"-"+strconv.Itoa(fx.id),
			"fixture-"+strconv.Itoa(fx.id),
			fx.raw,
		)
		require.NoError(t, err, "insert bookmark fixture %d", fx.id)

		// GetBookmark LEFT JOINs bookmark_content and scans content/html into
		// string fields, so mirror the row the save path creates.
		_, err = db.WriterDB().ExecContext(ctx, `
			INSERT OR REPLACE INTO bookmark_content (docid, title, content, html)
			VALUES (?, ?, '', '')`,
			fx.id, "fixture-"+strconv.Itoa(fx.id),
		)
		require.NoError(t, err, "insert content fixture %d", fx.id)
	}
}

func TestSQLiteMixedTimestamps_BoundarySerialization(t *testing.T) {
	ctx := context.Background()
	db, err := sqliteTestDatabaseFactory(t, ctx)
	require.NoError(t, err)

	insertMixedFixtures(t, ctx, db, "https://example.com/bookmark")

	// Every row scanned through GetBookmark must be normalized at the
	// database-to-model boundary to the canonical UTC representation.
	for _, fx := range mixedTimestampFixtures {
		book, exists, err := db.GetBookmark(ctx, fx.id, "")
		require.NoError(t, err)
		require.True(t, exists, "fixture %d should exist", fx.id)
		assert.Equal(t, fx.wantAPI, book.ModifiedAt, "fixture %d modifiedAt", fx.id)
		assert.Equal(t, "2024-01-01T00:00:00Z", book.CreatedAt)

		// JSON serialization (the actual API boundary) repeats the contract.
		raw, err := json.Marshal(book)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(raw, &payload))
		assert.Equal(t, fx.wantAPI, payload["modifiedAt"], "json fixture %d", fx.id)
	}
}

func TestSQLiteMixedTimestamps_PaginationByInstantThenID(t *testing.T) {
	ctx := context.Background()
	db, err := sqliteTestDatabaseFactory(t, ctx)
	require.NoError(t, err)

	insertMixedFixtures(t, ctx, db, "https://example.com/page")

	const pageSize = 3
	var collected []int
	for offset := 0; offset < len(mixedTimestampFixtures); offset += pageSize {
		books, err := db.GetBookmarks(ctx, model.DBGetBookmarksOptions{
			OrderMethod: model.ByLastModified,
			Limit:       pageSize,
			Offset:      offset,
		})
		require.NoError(t, err)

		pageIDs := make([]int, 0, len(books))
		for _, book := range books {
			pageIDs = append(pageIDs, book.ID)
		}

		wantPage := expectedMixedOrder[offset : offset+pageSize]
		// The final page may be shorter; slice bounds are safe here because
		// the fixture count is a multiple of the page size.
		require.Len(t, pageIDs, len(wantPage), "page at offset %d", offset)
		assert.Equal(t, wantPage, pageIDs, "page at offset %d has wrong order", offset)

		collected = append(collected, pageIDs...)
	}

	// The paginated walk must cover every row exactly once: no item lost or
	// duplicated due to the format/order change.
	assert.Equal(t, expectedMixedOrder, collected)
	assert.Len(t, collected, len(mixedTimestampFixtures))

	seen := map[int]struct{}{}
	for _, id := range collected {
		_, dup := seen[id]
		assert.False(t, dup, "bookmark %d appeared more than once across pages", id)
		seen[id] = struct{}{}
	}
}

func TestSQLiteTimestamp_WriteBackPreservesInstant(t *testing.T) {
	ctx := context.Background()
	db, err := sqliteTestDatabaseFactory(t, ctx)
	require.NoError(t, err)

	// Create with an offset-bearing API-style modified timestamp; the save
	// path must canonicalize it to the UTC database format without moving
	// the instant.
	created, err := db.SaveBookmarks(ctx, true, model.BookmarkDTO{
		URL:        "https://example.com/write-back-create",
		Title:      "write-back create",
		ModifiedAt: "2024-11-03T01:30:00-05:00", // -> 2024-11-03 06:30:00 UTC
	})
	require.NoError(t, err)
	require.Len(t, created, 1)
	assert.Equal(t, "2024-11-03 06:30:00", created[0].ModifiedAt)

	book, exists, err := db.GetBookmark(ctx, created[0].ID, "")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, "2024-11-03T06:30:00Z", book.ModifiedAt)

	// Update through the same save path with a different DST offset sample
	// that arrives as canonical RFC3339 from the API.
	updated := book
	updated.Title = "write-back update"
	updated.ModifiedAt = "2024-03-31T03:30:00+02:00" // -> 2024-03-31 01:30:00 UTC
	saved, err := db.SaveBookmarks(ctx, false, updated)
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.Equal(t, "2024-03-31 01:30:00", saved[0].ModifiedAt)

	book, exists, err = db.GetBookmark(ctx, created[0].ID, "")
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, "2024-03-31T01:30:00Z", book.ModifiedAt)
}

// TestThreeDriverFixedSamples verifies the normalizer against the exact values
// produced by the real PostgreSQL driver parser for its fixed samples and the
// raw []byte shape of the MySQL driver with the default DSN. The SQLite side
// is covered end-to-end by the fixtures above.
func TestThreeDriverFixedSamples(t *testing.T) {
	// lib/pq ParseTimestamp is the decoder used for PostgreSQL TIMESTAMP
	// columns; for a string destination database/sql then formats the returned
	// time.Time with time.RFC3339Nano.
	postgresSamples := []struct {
		driverText string
		wantUTC    string
	}{
		{"2024-01-15 10:30:00", "2024-01-15T10:30:00Z"},
		{"2024-03-31 02:30:00", "2024-03-31T02:30:00Z"},
		{"2024-11-03 01:30:00-04:00", "2024-11-03T05:30:00Z"},
		{"2024-11-03 01:30:00-05:00", "2024-11-03T06:30:00Z"},
		{"2024-03-10 02:30:00-05:00", "2024-03-10T07:30:00Z"},
	}
	for _, sample := range postgresSamples {
		pqTime, err := pq.ParseTimestamp(nil, sample.driverText)
		require.NoError(t, err)

		// Direct time.Time scan result.
		assert.Equal(t, sample.wantUTC, model.NormalizeTimestamp(pqTime),
			"postgres time.Time for %q", sample.driverText)

		// The RFC3339Nano string that lands in the string DTO field.
		scannedString := pqTime.Format(time.RFC3339Nano)
		assert.Equal(t, sample.wantUTC, model.NormalizeTimestamp(scannedString),
			"postgres string scan for %q (got %q)", sample.driverText, scannedString)
	}

	// MySQL go-sql-driver/mysql with parseTime=false (the Shiori documented
	// DSN has no parseTime parameter) returns TIMESTAMP values as raw bytes
	// of the session-wall text, e.g. "2024-03-31 02:30:00".
	mysqlSamples := [][]byte{
		[]byte("2024-01-15 10:30:00"),
		[]byte("2024-03-31 02:30:00"),
		[]byte("2024-11-03 01:30:00"),
	}
	for _, raw := range mysqlSamples {
		assert.Equal(t, model.NormalizeTimestamp(string(raw)), model.NormalizeTimestamp(raw),
			"mysql []byte vs string for %q", raw)
	}
	assert.Equal(t, "2024-03-31T02:30:00Z",
		model.NormalizeTimestamp([]byte("2024-03-31 02:30:00")))

	// SQLite modernc returns the TEXT verbatim as a string; same contract.
	assert.Equal(t, "2024-03-31T02:30:00Z",
		model.NormalizeTimestamp("2024-03-31 02:30:00"))
}

func TestBookmarkModifiedOrderClause_Dialects(t *testing.T) {
	assert.Equal(t,
		"ORDER BY datetime(b.modified_at) DESC, b.id DESC",
		bookmarkModifiedOrderClause(sqlbuilder.SQLite, "b.modified_at", "b.id"),
	)
	assert.Equal(t,
		"ORDER BY modified_at DESC, id DESC",
		bookmarkModifiedOrderClause(sqlbuilder.MySQL, "modified_at", "id"),
	)
	assert.Equal(t,
		"ORDER BY modified_at DESC, id DESC",
		bookmarkModifiedOrderClause(sqlbuilder.PostgreSQL, "modified_at", "id"),
	)
}
