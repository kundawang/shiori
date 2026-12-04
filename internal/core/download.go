package core

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

var httpClient = &http.Client{Timeout: time.Minute}

// DownloadBookmark downloads bookmarked page from specified URL.
// Return response body, make sure to close it later.
//
// Only http and https URLs are fetched. Bookmarklets (javascript: URLs) and
// any other non-web scheme are rejected before an HTTP request is created,
// so importing or storing them can never trigger a server-side request.
func DownloadBookmark(url string) (io.ReadCloser, string, error) {
	if !IsFetchableURL(url) {
		return nil, "", fmt.Errorf("refusing to download URL with non-http(s) scheme: %q", url)
	}

	// Prepare download request
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, "", err
	}

	// Send download request
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}

	// Get content type
	contentType := resp.Header.Get("Content-Type")

	return resp.Body, contentType, nil
}
