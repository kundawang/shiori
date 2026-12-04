package core

import (
	"bytes"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/go-shiori/go-readability"
	"github.com/go-shiori/shiori/internal/model"
)

// ReadableResult holds the readable article data extracted from a page.
type ReadableResult struct {
	Title   string
	Excerpt string
	Author  string
	Content string
	HTML    string
}

// ExtractReadable downloads the bookmarked URL and extracts its readable
// content. It performs no persistence at all: callers are responsible for
// saving the result only after this function returns without error, so a
// download or parsing failure can never wipe the previously stored content.
func ExtractReadable(book model.BookmarkDTO) (ReadableResult, string, error) {
	if book.ID == 0 {
		return ReadableResult{}, "", fmt.Errorf("bookmark ID is not valid")
	}

	content, contentType, err := DownloadBookmark(book.URL)
	if err != nil {
		return ReadableResult{}, "", fmt.Errorf("failed to download bookmark: %w", err)
	}
	defer content.Close()

	if !strings.Contains(contentType, "text/html") {
		return ReadableResult{}, contentType, fmt.Errorf("bookmark is not an HTML page (content type: %q)", contentType)
	}

	parsedURL, err := url.Parse(book.URL)
	if err != nil {
		return ReadableResult{}, contentType, fmt.Errorf("failed to parse url: %w", err)
	}

	// Buffer the body so it can be probed for readability before parsing.
	raw, err := io.ReadAll(content)
	if err != nil {
		return ReadableResult{}, contentType, fmt.Errorf("failed to read article: %w", err)
	}

	// Mirror the existing ProcessBookmark semantics: pages that do not pass
	// the readability probe are parsed for metadata (title/excerpt/html) but
	// carry no plain-text readable content.
	isReadable := readability.Check(bytes.NewReader(raw))

	article, err := readability.FromReader(bytes.NewReader(raw), parsedURL)
	if err != nil {
		return ReadableResult{}, contentType, fmt.Errorf("failed to parse article: %w", err)
	}

	title := article.Title
	if title == "" {
		title = book.URL
	}

	result := ReadableResult{
		Title:   title,
		Excerpt: article.Excerpt,
		Author:  article.Byline,
		Content: article.TextContent,
		HTML:    article.Content,
	}
	if !isReadable {
		result.Content = ""
	}

	return result, contentType, nil
}
