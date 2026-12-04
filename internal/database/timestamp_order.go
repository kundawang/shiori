package database

import (
	"fmt"

	"github.com/huandu/go-sqlbuilder"
)

// bookmarkModifiedOrderClause builds the ORDER BY clause used when listing
// bookmarks ordered by last modification (model.ByLastModified).
//
// The primary sort key is the true instant represented by modified_at rather
// than the raw stored text:
//
//   - SQLite stores the column as TEXT and historical rows may use the legacy
//     "2006-01-02 15:04:05" format (naive UTC), ISO-8601 with "T", explicit
//     offsets or fractional seconds. datetime() understands all of them and
//     normalizes to UTC; unparseable/empty values yield NULL and sort last in
//     descending order.
//   - MySQL TIMESTAMP columns are stored as UTC and PostgreSQL TIMESTAMP(0)
//     columns hold the UTC wall time written by Shiori, so ordering the
//     native column already ranks by the same instant.
//
// The bookmark primary key is appended as a descending tie-breaker. This makes
// the ordering a total order even when several rows share the same instant
// (common at second precision or after format normalization), so LIMIT/OFFSET
// pagination never skips or duplicates a row because of a format change. The
// descending ID tie-break matches the newest-first direction of the
// modification ordering.
//
// The returned string starts with "ORDER BY" and expects the caller to append
// it after the query body (with a separating space).
func bookmarkModifiedOrderClause(flavor sqlbuilder.Flavor, modifiedColumn, idColumn string) string {
	switch flavor {
	case sqlbuilder.SQLite:
		return fmt.Sprintf("ORDER BY datetime(%s) DESC, %s DESC", modifiedColumn, idColumn)
	default:
		return fmt.Sprintf("ORDER BY %s DESC, %s DESC", modifiedColumn, idColumn)
	}
}
