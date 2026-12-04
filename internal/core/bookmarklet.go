package core

import (
	"fmt"
	"strings"
)

// BookmarkletScheme is the URI scheme used by browser bookmarklets.
const BookmarkletScheme = "javascript"

// MaxBookmarkletLength is the maximum accepted length (in bytes) of an
// imported bookmarklet. It is a generous bound well above any real
// bookmarklet while keeping pathological input out of the database and the
// rendered pages.
const MaxBookmarkletLength = 1 << 20 // 1 MiB

// IsBookmarkletURL reports whether raw is a javascript: bookmarklet URL.
// The scheme is matched case-insensitively (URI schemes are case
// insensitive); the script payload after the colon is left untouched.
func IsBookmarkletURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 {
		return false
	}
	scheme := raw[:colon]
	return len(scheme) == len(BookmarkletScheme) && strings.EqualFold(scheme, BookmarkletScheme)
}

// ValidateBookmarklet validates a javascript: bookmarklet extracted from an
// imported Netscape Bookmark file.
//
// Bookmarklets are never fetched by the server and are rendered as inert
// text, so the check only guarantees that the value is a well-formed, safely
// storable script reference coming from the import file: a javascript:
// scheme, a non-empty script payload, no ASCII control characters and a
// bounded size. The original string (including the exact script text) is
// returned so that export -> re-import stays lossless.
func ValidateBookmarklet(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !IsBookmarkletURL(raw) {
		return "", fmt.Errorf("not a %s: URL", BookmarkletScheme)
	}

	colon := strings.IndexByte(raw, ':')
	script := raw[colon+1:]
	if strings.TrimSpace(script) == "" {
		return "", fmt.Errorf("bookmarklet script is empty")
	}

	if len(raw) > MaxBookmarkletLength {
		return "", fmt.Errorf("bookmarklet is too long (%d bytes, limit %d)", len(raw), MaxBookmarkletLength)
	}

	// Reject ASCII control characters (NUL, CR, LF, TAB, ...). Values are
	// read from an HTML attribute and may contain numeric character
	// references; control characters would corrupt terminal output, logs and
	// any later serialization. Legitimate bookmarklets are single-line
	// scripts and can percent-encode anything they need.
	for i := 0; i < len(raw); i++ {
		if b := raw[i]; b < 0x20 || b == 0x7f {
			return "", fmt.Errorf("bookmarklet contains invalid control character 0x%02x", b)
		}
	}

	return raw, nil
}

// PrepareImportURL normalizes a URL extracted from a Netscape Bookmark HTML
// file during import.
//
// Ordinary URLs keep the historical validation and UTM cleanup performed by
// RemoveUTMParams, so http/https (and any other scheme-with-host) behavior
// is unchanged. When allowBookmarklets is true, strictly validated
// javascript: bookmarklets are accepted and preserved verbatim as inert text.
// When it is false (the default), bookmarklets fall through the legacy
// validation and are skipped like any other invalid URL.
func PrepareImportURL(raw string, allowBookmarklets bool) (string, error) {
	if allowBookmarklets && IsBookmarkletURL(raw) {
		return ValidateBookmarklet(raw)
	}
	return RemoveUTMParams(raw)
}

// CleanBookmarkURL normalizes a URL written through the authenticated web
// API (add/edit bookmark). Regular URLs keep the historical UTM cleanup.
// javascript: bookmarklets are validated and preserved verbatim so a
// bookmarklet imported from an HTML file can still be opened and saved from
// the edit dialog instead of being rejected as an invalid URL.
func CleanBookmarkURL(raw string) (string, error) {
	if IsBookmarkletURL(raw) {
		return ValidateBookmarklet(raw)
	}
	return RemoveUTMParams(raw)
}

// IsFetchableURL reports whether the server is allowed to issue an HTTP(S)
// request for raw. Only http and https URLs are ever fetched by Shiori's
// archival, thumbnail and cache pipelines; javascript: and every other
// scheme are refused before any request is created.
func IsFetchableURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	colon := strings.IndexByte(trimmed, ':')
	if colon <= 0 {
		return false
	}
	scheme := strings.ToLower(trimmed[:colon])
	return scheme == "http" || scheme == "https"
}
