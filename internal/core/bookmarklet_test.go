package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsBookmarkletURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{"lowercase", "javascript:alert(1)", true},
		{"uppercase scheme", "JavaScript:alert(1)", true},
		{"mixed case scheme", "JaVaScRiPt:alert(1)", true},
		{"leading whitespace", "  javascript:alert(1)", true},
		{"trailing whitespace", "javascript:alert(1)  ", true},
		{"bookmarklet with quotes", `javascript:(function(){alert("hi")})()`, true},
		{"http", "https://example.com", false},
		{"http with javascript in path", "https://example.com/javascript:alert(1)", false},
		{"data url", "data:text/html,<script>alert(1)</script>", false},
		{"vbscript", "vbscript:msgbox(1)", false},
		{"empty", "", false},
		{"only scheme", "javascript:", true}, // classification only; validation rejects empty payload
		{"no colon", "javascriptalert(1)", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, IsBookmarkletURL(tt.raw))
		})
	}
}

func TestValidateBookmarklet(t *testing.T) {
	valid := []string{
		"javascript:alert(1)",
		`javascript:(function(){alert("hello")})();`,
		"javascript:fetch('https://example.com/api')",
		"JavaScript:document.title='x'",
		"  javascript:alert(1)  ",
		"javascript://comment%0Aalert(1)",
	}
	for _, raw := range valid {
		t.Run("valid/"+raw, func(t *testing.T) {
			got, err := ValidateBookmarklet(raw)
			require.NoError(t, err)
			// Outer whitespace is trimmed; script text is preserved verbatim.
			require.Equal(t, strings.TrimSpace(raw), got)
		})
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{"empty payload", "javascript:"},
		{"whitespace only payload", "javascript:   "},
		{"not a bookmarklet", "https://example.com"},
		{"data scheme", "data:text/html,abc"},
		{"newline control char", "javascript:alert(1)\nalert(2)"},
		{"tab control char in payload", "javascript:alert(1)\talert(2)"},
		{"nul control char", "javascript:alert\x00(1)"},
		{"delete control char", "javascript:alert(1)\x7f"},
		{"too long", "javascript:" + strings.Repeat("a", MaxBookmarkletLength)},
	}
	for _, tt := range invalid {
		t.Run("invalid/"+tt.name, func(t *testing.T) {
			_, err := ValidateBookmarklet(tt.raw)
			require.Error(t, err)
		})
	}
}

func TestPrepareImportURL(t *testing.T) {
	t.Run("ordinary url keeps legacy validation and UTM cleanup", func(t *testing.T) {
		got, err := PrepareImportURL("https://example.com/page?utm_source=twitter&q=1", false)
		require.NoError(t, err)
		require.Equal(t, "https://example.com/page?q=1", got)

		// Invalid ordinary URLs are still rejected exactly as before.
		_, err = PrepareImportURL("not-a-url", false)
		require.Error(t, err)

		_, err = PrepareImportURL("javascript:alert(1)", false)
		require.Error(t, err, "bookmarklets must be rejected when the opt-in is off")
	})

	t.Run("bookmarklet accepted only when enabled and preserved verbatim", func(t *testing.T) {
		raw := `javascript:(function(){alert("hi")})()`
		got, err := PrepareImportURL(raw, true)
		require.NoError(t, err)
		require.Equal(t, raw, got)

		// Enabling does not loosen ordinary URL validation.
		_, err = PrepareImportURL("not-a-url", true)
		require.Error(t, err)

		// Malformed bookmarklets are still rejected even when enabled.
		_, err = PrepareImportURL("javascript:", true)
		require.Error(t, err)
	})
}

func TestCleanBookmarkURL(t *testing.T) {
	got, err := CleanBookmarkURL("https://example.com/?utm_campaign=x&a=1")
	require.NoError(t, err)
	require.Equal(t, "https://example.com/?a=1", got)

	raw := "javascript:alert(1)"
	got, err = CleanBookmarkURL(raw)
	require.NoError(t, err)
	require.Equal(t, raw, got)

	_, err = CleanBookmarkURL("javascript:")
	require.Error(t, err)
}

func TestIsFetchableURL(t *testing.T) {
	require.True(t, IsFetchableURL("http://example.com"))
	require.True(t, IsFetchableURL("https://example.com/path"))
	require.True(t, IsFetchableURL("  https://example.com  "))
	require.False(t, IsFetchableURL("javascript:alert(1)"))
	require.False(t, IsFetchableURL("JavaScript:alert(1)"))
	require.False(t, IsFetchableURL("data:text/html,abc"))
	require.False(t, IsFetchableURL("file:///etc/passwd"))
	require.False(t, IsFetchableURL("not a url"))
	require.False(t, IsFetchableURL(""))
}
