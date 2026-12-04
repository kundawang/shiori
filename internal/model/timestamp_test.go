package model

import (
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fixedDriverSamples are the fixed return values handed to the database-to-API
// boundary by each supported driver for a shared set of instants.
//
// Provenance:
//   - SQLite uses modernc.org/sqlite; a TEXT column is scanned as a Go string
//     containing the stored text verbatim. Shiori writes
//     "2006-01-02 15:04:05" in UTC.
//   - MySQL (go-sql-driver/mysql) with the documented DSN (no parseTime)
//     returns TIMESTAMP text-protocol values as []byte in the session
//     representation; sqlx scans them into the string field verbatim.
//   - PostgreSQL (lib/pq) decodes TIMESTAMP columns into time.Time (naive
//     values are fixed-offset UTC); database/sql's convertAssign formats a
//     time.Time destination source into *string with time.RFC3339Nano, so the
//     DTO field receives the RFC3339Nano string shown below.
var fixedDriverSamples = []struct {
	name    string
	value   any
	wantUTC string
}{
	{
		name:    "sqlite legacy canonical string",
		value:   "2024-03-31 02:30:00",
		wantUTC: "2024-03-31T02:30:00Z",
	},
	{
		name:    "mysql raw []byte without parseTime",
		value:   []byte("2024-03-31 02:30:00"),
		wantUTC: "2024-03-31T02:30:00Z",
	},
	{
		name:    "mysql raw string scanned into DTO",
		value:   "2024-03-31 02:30:00",
		wantUTC: "2024-03-31T02:30:00Z",
	},
	{
		name:    "postgres time.Time for naive timestamp",
		value:   time.Date(2024, 3, 31, 2, 30, 0, 0, time.UTC),
		wantUTC: "2024-03-31T02:30:00Z",
	},
	{
		name:    "postgres RFC3339Nano string after string scan",
		value:   "2024-03-31T02:30:00Z",
		wantUTC: "2024-03-31T02:30:00Z",
	},
	{
		name:    "postgres offset timestamp string",
		value:   "2024-11-03T01:30:00-05:00",
		wantUTC: "2024-11-03T06:30:00Z",
	},
	{
		name:    "postgres fractional RFC3339Nano",
		value:   "2024-01-15T10:30:00.123456Z",
		wantUTC: "2024-01-15T10:30:00.123456Z",
	},
}

func TestNormalizeTimestamp_DriverSamples(t *testing.T) {
	for _, tc := range fixedDriverSamples {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeTimestamp(tc.value)
			assert.Equal(t, tc.wantUTC, got)

			parsed, ok := ParseTimestamp(tc.value)
			require.True(t, ok, "sample must parse")
			assert.Equal(t, tc.wantUTC, parsed.UTC().Format(TimestampAPILayout))
		})
	}
}

// dstSamples pins the behavior around daylight-saving transitions. Explicit
// offsets must resolve to the correct unique UTC instant even when the local
// wall time is ambiguous (fall-back) or inside the spring-forward gap. Naive
// legacy strings keep the Shiori convention of being UTC wall time.
var dstSamples = []struct {
	name  string
	value string
	want  string
}{
	{
		name:  "US spring-forward gap with explicit -05:00 offset",
		value: "2024-03-10T02:30:00-05:00",
		want:  "2024-03-10T07:30:00Z",
	},
	{
		name:  "US fall-back ambiguous wall - EDT occurrence",
		value: "2024-11-03T01:30:00-04:00",
		want:  "2024-11-03T05:30:00Z",
	},
	{
		name:  "US fall-back ambiguous wall - EST occurrence",
		value: "2024-11-03T01:30:00-05:00",
		want:  "2024-11-03T06:30:00Z",
	},
	{
		name:  "EU spring-forward space-separated +02:00",
		value: "2024-03-31 03:30:00+02:00",
		want:  "2024-03-31T01:30:00Z",
	},
	{
		name:  "EU fall-back before transition +02:00",
		value: "2024-10-27T01:30:00+02:00",
		want:  "2024-10-26T23:30:00Z",
	},
	{
		name:  "EU fall-back after transition +01:00",
		value: "2024-10-27T01:30:00+01:00",
		want:  "2024-10-27T00:30:00Z",
	},
	{
		name:  "naive legacy string on EU DST day is UTC",
		value: "2024-03-31 02:30:00",
		want:  "2024-03-31T02:30:00Z",
	},
	{
		name:  "naive ISO string on US fall-back day is UTC",
		value: "2024-11-03T01:30:00",
		want:  "2024-11-03T01:30:00Z",
	},
}

func TestNormalizeTimestamp_DSTBoundaries(t *testing.T) {
	for _, tc := range dstSamples {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, NormalizeTimestamp(tc.value))

			parsed, ok := ParseTimestamp(tc.value)
			require.True(t, ok)
			// The normalized output must itself be parseable and denote the
			// same instant.
			reparsed, err := time.Parse(time.RFC3339Nano, NormalizeTimestamp(parsed))
			require.NoError(t, err)
			assert.True(t, parsed.Equal(reparsed), "normalization must preserve the instant")
		})
	}
}

func TestNormalizeTimestamp_MissingAndIllegalAreDeterministic(t *testing.T) {
	deterministic := ZeroTimestamp.Format(TimestampAPILayout)
	assert.Equal(t, "0001-01-01T00:00:00Z", deterministic)

	invalid := []any{
		nil,
		"",
		"   ",
		[]byte(nil),
		[]byte{},
		"not-a-timestamp",
		"2024-13-40 99:99:99",
		"2024/03/31 02:30:00",
	}

	for _, value := range invalid {
		t.Run("normalize", func(t *testing.T) {
			assert.Equal(t, deterministic, NormalizeTimestamp(value),
				"value %#v must map to the deterministic zero instant", value)

			parsed, ok := ParseTimestamp(value)
			assert.False(t, ok, "value %#v must report not-parsed", value)
			assert.True(t, parsed.Equal(ZeroTimestamp))
		})
	}
}

func TestCanonicalDatabaseTimestamp_WriteBackPreservesInstant(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "legacy canonical unchanged", input: "2024-01-15 10:30:00", want: "2024-01-15 10:30:00"},
		{name: "rfc3339 UTC canonicalized", input: "2024-01-15T10:30:00Z", want: "2024-01-15 10:30:00"},
		{name: "US fall-back EST offset converted to UTC wall", input: "2024-11-03T01:30:00-05:00", want: "2024-11-03 06:30:00"},
		{name: "US fall-back EDT offset converted to UTC wall", input: "2024-11-03T01:30:00-04:00", want: "2024-11-03 05:30:00"},
		{name: "EU spring offset converted to UTC wall", input: "2024-03-31 03:30:00+02:00", want: "2024-03-31 01:30:00"},
		{name: "empty stays empty for caller default", input: "", want: ""},
		{name: "whitespace stays empty", input: "   ", want: ""},
		{name: "unparseable text preserved verbatim", input: "not-a-timestamp", want: "not-a-timestamp"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, CanonicalDatabaseTimestamp(tc.input))
		})
	}

	// Round-trip property: every real DST sample written back in the database
	// format parses to the same instant at second precision.
	for _, tc := range dstSamples {
		dbValue := CanonicalDatabaseTimestamp(tc.value)
		if dbValue == tc.value || dbValue == "" {
			continue // naive canonical or passthrough cases are covered above
		}

		original, ok := ParseTimestamp(tc.value)
		require.True(t, ok)
		written, err := time.Parse(DatabaseDateFormat, dbValue)
		require.NoError(t, err)

		// Database columns keep second precision.
		assert.Equal(t,
			original.UTC().Truncate(time.Second),
			written.UTC(),
			"write-back of %s must not change the true instant (stored %q)", tc.value, dbValue)
	}
}

func TestBookmarkDTO_MarshalJSONEmitsUTCRFC3339(t *testing.T) {
	dto := BookmarkDTO{
		ID:         42,
		URL:        "https://example.com",
		Title:      "Example",
		CreatedAt:  "2024-03-31 02:30:00",       // legacy SQLite/Shiori format
		ModifiedAt: "2024-11-03T01:30:00-05:00", // offset-bearing driver/API form
		Content:    "must-not-be-serialized",
		HTML:       "<p>hello</p>",
		Tags:       []TagDTO{{Tag: Tag{ID: 7, Name: "golang"}}},
	}

	raw, err := json.Marshal(dto)
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))

	assert.Equal(t, float64(42), payload["id"])
	assert.Equal(t, "https://example.com", payload["url"])
	assert.Equal(t, "2024-03-31T02:30:00Z", payload["createdAt"])
	assert.Equal(t, "2024-11-03T06:30:00Z", payload["modifiedAt"])
	assert.Equal(t, "<p>hello</p>", payload["html"])
	_, hasContent := payload["content"]
	assert.False(t, hasContent, "Content has json:\"-\" and must be omitted")

	tags, ok := payload["tags"].([]any)
	require.True(t, ok)
	require.Len(t, tags, 1)
	assert.Equal(t, "golang", tags[0].(map[string]any)["name"])

	// The emitted strings must be valid timezone-aware RFC3339 UTC.
	for _, key := range []string{"createdAt", "modifiedAt"} {
		parsed, err := time.Parse(time.RFC3339Nano, payload[key].(string))
		require.NoError(t, err, "%s must be RFC3339", key)
		assert.Equal(t, time.UTC, parsed.Location())
	}
}

func TestBookmarkDTO_MarshalJSONFallbackAndIdempotence(t *testing.T) {
	// Missing/illegal values get the deterministic zero instant.
	broken := BookmarkDTO{ID: 1, CreatedAt: "", ModifiedAt: "garbage"}
	raw, err := json.Marshal(broken)
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	assert.Equal(t, "0001-01-01T00:00:00Z", payload["createdAt"])
	assert.Equal(t, "0001-01-01T00:00:00Z", payload["modifiedAt"])

	// Already-canonical output is stable across repeated marshaling.
	canonical := BookmarkDTO{
		ID:         2,
		CreatedAt:  "2024-03-31T02:30:00Z",
		ModifiedAt: "2024-11-03T06:30:00Z",
	}
	first, err := json.Marshal(canonical)
	require.NoError(t, err)
	second, err := json.Marshal(BookmarkDTO{
		ID:         2,
		CreatedAt:  NormalizeTimestamp(canonical.CreatedAt),
		ModifiedAt: NormalizeTimestamp(canonical.ModifiedAt),
	})
	require.NoError(t, err)
	assert.JSONEq(t, string(first), string(second))

	// Slices (as encoded by the list handler's response map) normalize every
	// element.
	list := []BookmarkDTO{
		{ID: 1, CreatedAt: "2024-01-01 00:00:00", ModifiedAt: "2024-01-02 00:00:00"},
		{ID: 2, CreatedAt: "", ModifiedAt: "2024-01-04T00:00:00Z"},
	}
	rawList, err := json.Marshal(list)
	require.NoError(t, err)
	var decoded []map[string]any
	require.NoError(t, json.Unmarshal(rawList, &decoded))
	require.Len(t, decoded, 2)
	assert.Equal(t, "2024-01-01T00:00:00Z", decoded[0]["createdAt"])
	assert.Equal(t, "2024-01-02T00:00:00Z", decoded[0]["modifiedAt"])
	assert.Equal(t, "0001-01-01T00:00:00Z", decoded[1]["createdAt"])
	assert.Equal(t, "2024-01-04T00:00:00Z", decoded[1]["modifiedAt"])
}

// sortFixture mirrors the mixed-format rows used by the database pagination
// test. Sorting by normalized instant descending with ID descending as the
// tie-break must produce a total, stable order.
type sortFixture struct {
	ID  int
	Raw string
}

func TestCompareTimestampValues_SortInstantThenID(t *testing.T) {
	rows := []sortFixture{
		{ID: 1, Raw: "2024-11-03 01:30:00"},       // naive UTC wall -> 01:30Z
		{ID: 2, Raw: "2024-11-03T01:30:00-04:00"}, // EDT -> 05:30Z
		{ID: 3, Raw: "2024-11-03T01:30:00-05:00"}, // EST -> 06:30Z
		{ID: 4, Raw: "2024-11-03T05:30:00Z"},      // same instant as ID 2
		{ID: 5, Raw: "garbage"},                   // deterministic zero
		{ID: 6, Raw: ""},                          // missing -> zero, tie with 5
	}

	sort.SliceStable(rows, func(i, j int) bool {
		if cmp := CompareTimestampValues(rows[i].Raw, rows[j].Raw); cmp != 0 {
			return cmp > 0 // newest instant first
		}
		return rows[i].ID > rows[j].ID // ID tie-break, newest ID first
	})

	gotIDs := make([]int, len(rows))
	for i, row := range rows {
		gotIDs[i] = row.ID
	}
	assert.Equal(t, []int{3, 4, 2, 1, 6, 5}, gotIDs)
}

func TestNormalizeBookmarkTimestamps_InPlace(t *testing.T) {
	b := &BookmarkDTO{
		CreatedAt:  "2024-01-01 00:00:00",
		ModifiedAt: "bad",
	}
	NormalizeBookmarkTimestamps(b)
	assert.Equal(t, "2024-01-01T00:00:00Z", b.CreatedAt)
	assert.Equal(t, "0001-01-01T00:00:00Z", b.ModifiedAt)

	// Nil must not panic.
	assert.NotPanics(t, func() { NormalizeBookmarkTimestamps(nil) })
}
