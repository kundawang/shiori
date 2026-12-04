package cmd

import (
	"fmt"
	"html"
	"io"
	"os"
	fp "path/filepath"
	"strings"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/spf13/cobra"
)

// netscapeExportHeader is the preamble of a Netscape Bookmark file.
const netscapeExportHeader = `<!DOCTYPE NETSCAPE-Bookmark-file-1>` +
	`<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=UTF-8">` +
	`<TITLE>Bookmarks</TITLE>` +
	`<H1>Bookmarks</H1>` +
	`<DL>`

func exportCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "export target-file",
		Short: "Export bookmarks into HTML file in Netscape Bookmark format",
		Args:  cobra.ExactArgs(1),
		Run:   exportHandler,
	}

	return cmd
}

func exportHandler(cmd *cobra.Command, args []string) {
	_, deps := initShiori(cmd.Context(), cmd)

	// Fetch bookmarks from database
	bookmarks, err := deps.Database().GetBookmarks(cmd.Context(), model.DBGetBookmarksOptions{})
	if err != nil {
		cError.Printf("Failed to get bookmarks: %v\n", err)
		os.Exit(1)
	}

	if len(bookmarks) == 0 {
		cError.Println("No saved bookmarks yet")
		return
	}

	// Make sure destination directory exist
	dstDir := fp.Dir(args[0])
	if err := os.MkdirAll(dstDir, model.DataDirPerm); err != nil {
		cError.Printf("Error crating destination directory: %s", err)
	}

	// Create destination file
	dstFile, err := os.Create(args[0])
	if err != nil {
		cError.Printf("Failed to create destination file: %v\n", err)
		os.Exit(1)
	}
	defer dstFile.Close()

	// Write exported bookmark to file
	if err := writeNetscapeExport(dstFile, bookmarks); err != nil {
		cError.Printf("Failed to export the bookmarks: %v\n", err)
		os.Exit(1)
	}

	// Flush data to storage
	err = dstFile.Sync()
	if err != nil {
		cError.Printf("Failed to export the bookmarks: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("Export finished")
}

// writeNetscapeExport writes bookmarks in the Netscape Bookmark HTML format.
//
// Every dynamic value is HTML-escaped before being placed in an attribute or
// text node. This keeps the document well-formed when a URL (for example a
// javascript: bookmarklet containing quotes) or a title contains characters
// that would otherwise break out of the markup, and guarantees that parsing the
// exported file with the importer yields the exact stored values again.
func writeNetscapeExport(w io.Writer, bookmarks []model.BookmarkDTO) error {
	if _, err := fmt.Fprintln(w, netscapeExportHeader); err != nil {
		return err
	}

	for _, book := range bookmarks {
		// Create Unix timestamp for bookmark
		modifiedTime, err := time.Parse(model.DatabaseDateFormat, book.ModifiedAt)
		if err != nil {
			modifiedTime = time.Now()
		}
		unixTimestamp := modifiedTime.Unix()

		// Create tags for bookmarks
		tags := []string{}
		for _, tag := range book.Tags {
			tags = append(tags, tag.Name)
		}
		strTags := strings.Join(tags, ",")

		// Make sure title is valid
		book.Title = validateTitle(book.Title, book.URL)

		// Write to file. Escape all dynamic values so attribute injection
		// via imported data (including malicious HTML attributes carried in
		// bookmark metadata) cannot alter the exported document structure.
		exportLine := fmt.Sprintf(`<DT><A HREF="%s" ADD_DATE="%d" LAST_MODIFIED="%d" TAGS="%s">%s</A>`,
			html.EscapeString(book.URL),
			unixTimestamp, unixTimestamp,
			html.EscapeString(strTags),
			html.EscapeString(book.Title),
		)
		if _, err := fmt.Fprintln(w, exportLine); err != nil {
			return err
		}
	}

	_, err := fmt.Fprintln(w, "</DL>")
	return err
}
