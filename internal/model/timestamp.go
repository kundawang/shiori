package model

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// TimestampAPILayout is the canonical representation of bookmark timestamps on
// the API boundary: timezone-aware UTC, RFC3339. Whole-second values are
// rendered without a fractional part (e.g. "2024-03-31T02:30:00Z"); sub-second
// precision is preserved when the source value carries it because
// time.RFC3339Nano omits trailing zeroes.
const TimestampAPILayout = time.RFC3339Nano

// ZeroTimestamp is the deterministic instant assigned to bookmark timestamps
// that are missing (NULL/empty) or cannot be parsed. It is the Go zero time,
// serialized as "0001-01-01T00:00:00Z".
var ZeroTimestamp = time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)

// timestampLayouts lists every textual representation that can reach the
// database-to-API boundary:
//
//   - RFC3339/RFC3339Nano strings produced by drivers that scan temporal
//     columns into time.Time and then into a Go string (notably lib/pq with
//     PostgreSQL TIMESTAMP columns, via database/sql's RFC3339Nano
//     conversion), including offsets and fractional seconds;
//   - the legacy DatabaseDateFormat ("2006-01-02 15:04:05") written by Shiori
//     itself and by SQLite's CURRENT_TIMESTAMP default. Those values are naive
//     but always represent UTC (the writers format time.Now().UTC());
//   - space-separated variants carrying explicit offsets, fractional seconds
//     or minute/date-only precision found in migrated or imported data.
//
// Naive layouts (without a zone token) are interpreted as UTC, matching both
// Shiori's writer convention and SQLite's datetime() normalization.
var timestampLayouts = []string{
	time.RFC3339Nano, // 2024-03-31T02:30:00Z / .123456Z / 2024-11-03T01:30:00-05:00
	time.RFC3339,
	"2006-01-02 15:04:05Z07:00",           // space separator with Z or offset
	"2006-01-02 15:04:05-07:00",           // space separator with numeric offset
	"2006-01-02 15:04:05.999999999Z07:00", // fractional + zone
	"2006-01-02 15:04:05.999999999-07:00", // fractional + numeric offset
	DatabaseDateFormat,                    // legacy canonical UTC wall time
	"2006-01-02 15:04:05.999999999",       // legacy with fractional seconds
	"2006-01-02T15:04:05",                 // ISO separator, naive
	"2006-01-02T15:04:05.999999999",       // ISO separator, fractional, naive
	"2006-01-02 15:04",                    // minute precision
	"2006-01-02",                          // date only
}

// ParseTimestamp converts a timestamp value as returned by a database driver
// or stored as a legacy string into its true instant in UTC.
//
// It accepts the fixed return shapes of the supported drivers:
//   - SQLite (modernc) returns TEXT columns as Go strings;
//   - MySQL with the default DSN (no parseTime) returns TIMESTAMP values as
//     []byte containing the session-wall representation;
//   - PostgreSQL (lib/pq) returns TIMESTAMP columns as time.Time, which
//     database/sql converts to an RFC3339Nano string when scanning into a
//     string field.
//
// It also accepts time.Time, []byte, sql.NullString/sql.NullTime and pointers.
//
// The boolean reports whether a real timestamp was parsed. Missing (nil,
// NULL, empty) or unparseable values return ZeroTimestamp and false; callers
// that need a deterministic API representation should use NormalizeTimestamp.
// Values carrying an explicit timezone offset are converted to the equivalent
// UTC instant, so daylight-saving ambiguity and spring-forward gaps resolve
// to a single unambiguous instant.
func ParseTimestamp(value any) (time.Time, bool) {
	switch v := value.(type) {
	case nil:
		return ZeroTimestamp, false
	case time.Time:
		return v.UTC(), true
	case *time.Time:
		if v == nil {
			return ZeroTimestamp, false
		}
		return v.UTC(), true
	case string:
		return parseTimestampString(v)
	case []byte:
		return parseTimestampString(string(v))
	case *string:
		if v == nil {
			return ZeroTimestamp, false
		}
		return parseTimestampString(*v)
	case sql.NullString:
		if !v.Valid {
			return ZeroTimestamp, false
		}
		return parseTimestampString(v.String)
	case sql.NullTime:
		if !v.Valid {
			return ZeroTimestamp, false
		}
		return v.Time.UTC(), true
	default:
		return ZeroTimestamp, false
	}
}

// parseTimestampString tries every known layout and returns the parsed instant
// in UTC. time.Parse returns UTC for layouts without a zone token.
func parseTimestampString(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ZeroTimestamp, false
	}

	for _, layout := range timestampLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}

	return ZeroTimestamp, false
}

// NormalizeTimestamp returns the canonical, timezone-aware UTC RFC3339
// representation of value for the API boundary. Missing or illegal values
// deterministically render as the zero instant ("0001-01-01T00:00:00Z"), so
// clients always receive a parseable, orderable timestamp instead of the
// driver-dependent raw representation.
func NormalizeTimestamp(value any) string {
	t, ok := ParseTimestamp(value)
	if !ok {
		return ZeroTimestamp.Format(TimestampAPILayout)
	}
	return t.Format(TimestampAPILayout)
}

// CanonicalDatabaseTimestamp converts a timestamp into the on-disk
// DatabaseDateFormat ("2006-01-02 15:04:05") in UTC, so writing an
// API-normalized RFC3339/offset value back never shifts the true instant and
// every driver stores the same representation.
//
// An empty input returns an empty string, letting callers apply their
// "stamp now" default. A non-empty value that cannot be parsed is returned
// unchanged to preserve historical/foreign text instead of inventing a
// timestamp; the read boundary maps such values to the deterministic zero
// instant.
func CanonicalDatabaseTimestamp(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}

	t, ok := ParseTimestamp(value)
	if !ok {
		return value
	}

	return t.Format(DatabaseDateFormat)
}

// TimestampInstant returns the normalized UTC instant of a driver/legacy
// timestamp value. Missing or invalid values resolve to ZeroTimestamp, which
// gives them a deterministic position in time ordering.
func TimestampInstant(value any) time.Time {
	t, _ := ParseTimestamp(value)
	return t
}

// CompareTimestampValues compares two timestamp values by their normalized
// true instant. It returns -1 when a precedes b, 0 when they denote the same
// instant and +1 when a follows b, matching the contract of strings.Compare.
// It is the Go-side counterpart of the dialect ORDER BY instant, id clauses
// used by the database layer.
func CompareTimestampValues(a, b any) int {
	return TimestampInstant(a).Compare(TimestampInstant(b))
}

// NormalizeBookmarkTimestamps canonicalizes the creation and modification
// timestamps of a bookmark DTO in place. It is used at the database-to-model
// boundary after a row is scanned, so every in-process consumer and every JSON
// response sees the same timezone-aware UTC representation.
func NormalizeBookmarkTimestamps(bookmark *BookmarkDTO) {
	if bookmark == nil {
		return
	}

	bookmark.CreatedAt = NormalizeTimestamp(bookmark.CreatedAt)
	bookmark.ModifiedAt = NormalizeTimestamp(bookmark.ModifiedAt)
}

// MarshalJSON implements json.Marshaler for BookmarkDTO so the API always
// emits createdAt/modifiedAt as timezone-aware UTC RFC3339 strings, even when
// the DTO was built from a driver scan that produced a legacy or
// driver-specific representation (for example the RFC3339Nano string produced
// by lib/pq through database/sql, or a raw MySQL []byte value).
//
// The alias type preserves all struct tags and the exact JSON shape (including
// html,omitempty and the json:"-" content field) while avoiding recursion.
func (b BookmarkDTO) MarshalJSON() ([]byte, error) {
	type bookmarkDTOAlias BookmarkDTO

	out := bookmarkDTOAlias(b)
	out.CreatedAt = NormalizeTimestamp(b.CreatedAt)
	out.ModifiedAt = NormalizeTimestamp(b.ModifiedAt)

	return json.Marshal(out)
}
