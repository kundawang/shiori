package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/stretchr/testify/require"
)

// longParagraph returns an HTML paragraph long enough to pass the
// readability.Check thresholds (single text node well above 540 chars).
func longParagraph(marker string) string {
	filler := "Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. "
	return "<p>" + strings.Repeat(filler, 8) + marker + "</p>"
}

func TestExtractReadableSuccess(t *testing.T) {
	html := `<html><head><title>Hello world</title></head>
		<body><article><h1>Hello world</h1>` + longParagraph("DISTINCT-SUCCESS-MARKER") + `</article></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	book := model.BookmarkDTO{ID: 42, URL: server.URL}
	result, contentType, err := ExtractReadable(book)
	require.NoError(t, err)
	require.Contains(t, contentType, "text/html")
	require.Equal(t, "Hello world", result.Title)
	require.Contains(t, result.Content, "DISTINCT-SUCCESS-MARKER")
	require.NotEmpty(t, result.HTML)
}

func TestExtractReadableRequiresBookmarkID(t *testing.T) {
	_, _, err := ExtractReadable(model.BookmarkDTO{URL: "https://example.com"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "bookmark ID is not valid")
}

func TestExtractReadableDownloadFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := server.URL
	server.Close()

	book := model.BookmarkDTO{ID: 7, URL: deadURL}
	_, _, err := ExtractReadable(book)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to download bookmark")
}

func TestExtractReadableRejectsNonHTML(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.4"))
	}))
	defer server.Close()

	book := model.BookmarkDTO{ID: 9, URL: server.URL}
	_, contentType, err := ExtractReadable(book)
	require.Error(t, err)
	require.Contains(t, contentType, "application/pdf")
	require.Contains(t, err.Error(), "not an HTML page")
}

func TestExtractReadableNotReadablePageKeepsHTMLButEmptiesContent(t *testing.T) {
	// A valid HTML page whose text is too short to pass the readability
	// probe: metadata and html survive, plain text content is empty, exactly
	// like ProcessBookmark behaves.
	html := `<html><head><title>Tiny note</title></head>
		<body><article><p>Too short to be readable.</p></article></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	book := model.BookmarkDTO{ID: 13, URL: server.URL}
	result, _, err := ExtractReadable(book)
	require.NoError(t, err)
	require.Equal(t, "Tiny note", result.Title)
	require.Empty(t, result.Content, "non-readable page must not produce text content")
	require.NotEmpty(t, result.HTML, "raw article html must still be available")
}

func TestExtractReadableHasNoPersistenceSideEffects(t *testing.T) {
	// ExtractReadable only consumes the HTTP response. There is no storage
	// or database handle in its signature, which structurally guarantees it
	// cannot delete or overwrite any existing content.
	html := `<html><head><title>No side effects</title></head>
		<body><article>` + longParagraph("SIDE-EFFECT-MARKER") + `</article></body></html>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}))
	defer server.Close()

	book := model.BookmarkDTO{ID: 11, URL: server.URL}
	result, _, err := ExtractReadable(book)
	require.NoError(t, err)
	require.NotEmpty(t, result.Content)

	// The input bookmark is passed by value and must not be mutated.
	require.Empty(t, book.Content)
	require.Empty(t, book.HTML)
}
