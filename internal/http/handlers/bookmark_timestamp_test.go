package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// httpTimestampFixtures mirrors the fixed three-driver/DST samples used in
// internal/model and internal/database tests, but here they are seeded through
// the real SQLite database and read back through the legacy
// GET /api/bookmarks handler, exercising the full database -> handler ->
// JSON encoder boundary.
var httpTimestampFixtures = []struct {
	id      int
	raw     string
	wantAPI string
}{
	{id: 101, raw: "2024-01-15 10:30:00", wantAPI: "2024-01-15T10:30:00Z"},
	{id: 102, raw: "2024-11-03T01:30:00-04:00", wantAPI: "2024-11-03T05:30:00Z"},
	{id: 103, raw: "2024-11-03T01:30:00-05:00", wantAPI: "2024-11-03T06:30:00Z"},
	{id: 104, raw: "2024-03-10T02:30:00-05:00", wantAPI: "2024-03-10T07:30:00Z"},
	{id: 105, raw: "2024-03-31 03:30:00+02:00", wantAPI: "2024-03-31T01:30:00Z"},
	{id: 106, raw: "", wantAPI: "0001-01-01T00:00:00Z"},
	{id: 107, raw: "garbage", wantAPI: "0001-01-01T00:00:00Z"},
}

func TestLegacyGetBookmarks_TimestampsAreUTC(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)
	handler := NewLegacyHandler(deps)

	// Seed the mixed samples directly. The list endpoint does not join the
	// FTS content table, so no bookmark_content rows are required.
	for _, fx := range httpTimestampFixtures {
		_, err := deps.Database().WriterDB().ExecContext(context.Background(), `
			INSERT INTO bookmark
				(id, url, title, excerpt, author, public, created_at, modified_at, has_content)
			VALUES (?, ?, ?, '', '', 0, '2024-01-01 00:00:00', ?, 0)`,
			fx.id,
			"https://example.com/http-timestamp-"+itoaTest(fx.id),
			"http-fixture-"+itoaTest(fx.id),
			fx.raw,
		)
		require.NoError(t, err)
	}

	c, w := testutil.NewTestWebContextWithMethod(http.MethodGet, "/api/bookmarks?page=1")
	testutil.SetFakeUser(c)
	SetFakeAuthorizationHeader(t, deps, c)

	handler.HandleGetBookmarks(deps, c)

	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())

	// The raw wire body must contain the canonical UTC forms (this is what
	// clients sort and parse).
	body := w.Body.String()
	for _, fx := range httpTimestampFixtures {
		assert.Contains(t, body, `"modifiedAt":"`+fx.wantAPI+`"`,
			"wire body for fixture %d", fx.id)
	}
	assert.NotContains(t, body, "2024-11-03T01:30:00-05:00")
	assert.NotContains(t, body, "2024-03-31 03:30:00+02:00")

	// Decode the response envelope exactly as the web client would.
	var resp struct {
		Page      int                 `json:"page"`
		MaxPage   int                 `json:"maxPage"`
		Bookmarks []model.BookmarkDTO `json:"bookmarks"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, 1, resp.Page)
	require.Len(t, resp.Bookmarks, len(httpTimestampFixtures))

	byID := map[int]model.BookmarkDTO{}
	for _, book := range resp.Bookmarks {
		byID[book.ID] = book
	}
	for _, fx := range httpTimestampFixtures {
		book, ok := byID[fx.id]
		require.True(t, ok, "fixture %d present in response", fx.id)
		assert.Equal(t, fx.wantAPI, book.ModifiedAt, "decoded modifiedAt for %d", fx.id)
		assert.Equal(t, "2024-01-01T00:00:00Z", book.CreatedAt)
	}

	// The endpoint lists newest IDs first (ByLastAdded); the response is a
	// stable total order and every seeded row is present exactly once.
	gotIDs := make([]int, 0, len(resp.Bookmarks))
	for _, book := range resp.Bookmarks {
		gotIDs = append(gotIDs, book.ID)
	}
	assert.Equal(t, []int{107, 106, 105, 104, 103, 102, 101}, gotIDs)
}

// itoaTest avoids pulling strconv into the test's import block for a single
// use; strconv is already available in the package's other test files but
// imports are per-file.
func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
