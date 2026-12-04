package cmd

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/go-shiori/shiori/internal/core"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/spf13/cobra"
)

// allowBookmarkletsEnv explicitly enables javascript: bookmarklet import via
// the environment. The --allow-bookmarklets flag is the primary, documented
// opt-in; the environment variable is provided for scripted/container usage.
const allowBookmarkletsEnv = "SHIORI_IMPORT_ALLOW_BOOKMARKLETS"

func importCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "import source-file",
		Short: "Import bookmarks from HTML file in Netscape Bookmark format",
		Args:  cobra.ExactArgs(1),
		Run:   importHandler,
	}

	cmd.Flags().BoolP("generate-tag", "t", false, "Auto generate tag from bookmark's category")
	cmd.Flags().Bool("allow-bookmarklets", false,
		"Import javascript: bookmarklets from the file and store them as inert text (disabled by default)")
	// bookmarklets is a short alias for --allow-bookmarklets.
	cmd.Flags().Bool("bookmarklets", false,
		"Alias for --allow-bookmarklets: import javascript: bookmarklets as inert text")

	return cmd
}

func importHandler(cmd *cobra.Command, args []string) {
	_, deps := initShiori(cmd.Context(), cmd)

	// Parse flags
	generateTag := cmd.Flags().Changed("generate-tag")

	// If user doesn't specify, ask if tag need to be generated
	if !generateTag {
		var submit string
		fmt.Print("Add parents folder as tag? (y/N): ")
		fmt.Scanln(&submit)

		generateTag = submit == "y"
	}

	allowBookmarklets, _ := cmd.Flags().GetBool("allow-bookmarklets")
	if !allowBookmarklets {
		bookmarkletsFlag, _ := cmd.Flags().GetBool("bookmarklets")
		allowBookmarklets = bookmarkletsFlag
	}
	if !allowBookmarklets {
		allowBookmarklets = envBool(os.Getenv(allowBookmarkletsEnv))
	}

	// Open bookmark's file
	srcFile, err := os.Open(args[0])
	if err != nil {
		cError.Printf("Failed to open %s: %v\n", args[0], err)
		os.Exit(1)
	}
	defer srcFile.Close()

	// Parse bookmark's file
	bookmarks, err := parseNetscapeBookmarks(cmd.Context(), deps.Database(), srcFile, generateTag, allowBookmarklets)
	if err != nil {
		cError.Printf("Failed to parse bookmark: %v\n", err)
		os.Exit(1)
	}

	// Save bookmark to database
	bookmarks, err = deps.Database().SaveBookmarks(cmd.Context(), true, bookmarks...)
	if err != nil {
		cError.Printf("Failed to save bookmarks: %v\n", err)
		os.Exit(1)
	}

	// Print imported bookmark
	fmt.Println()
	printBookmarks(bookmarks...)
}

// envBool reports whether an environment variable holds an affirmative
// boolean value (1, t, true, y, yes, case-insensitive).
func envBool(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "t", "true", "y", "yes", "on":
		return true
	default:
		return false
	}
}

// parseNetscapeBookmarks reads a Netscape Bookmark HTML document and returns
// the bookmarks that are eligible to be persisted.
//
// When allowBookmarklets is false (the default) javascript: bookmarklets are
// rejected by the same URL validation as before and skipped. When it is true,
// strictly validated bookmarklets are accepted and preserved verbatim as
// inert text. Rows that cannot be imported are reported and skipped, never
// aborting the whole file.
func parseNetscapeBookmarks(ctx context.Context, db model.DB, reader io.Reader, generateTag, allowBookmarklets bool) ([]model.BookmarkDTO, error) {
	bookmarks := []model.BookmarkDTO{}
	mapURL := make(map[string]struct{})

	doc, err := goquery.NewDocumentFromReader(reader)
	if err != nil {
		return nil, err
	}

	doc.Find("dt>a").Each(func(_ int, a *goquery.Selection) {
		// Get related elements
		dt := a.Parent()
		dl := dt.Parent()
		h3 := dl.Parent().Find("h3").First()

		// Get metadata
		title := a.Text()
		rawURL, _ := a.Attr("href")
		strTags, _ := a.Attr("tags")

		dateStr, fieldExists := a.Attr("last_modified")
		if !fieldExists {
			dateStr, _ = a.Attr("add_date")
		}

		// Using now as default date in case no last_modified nor add_date are present
		modifiedDate := time.Now()
		if dateStr != "" {
			modifiedTsInt, err := strconv.Atoi(dateStr)
			if err != nil {
				cError.Printf("Skip %s: date field is not valid: %s", rawURL, err)
				return
			}

			modifiedDate = time.Unix(int64(modifiedTsInt), 0)
		}

		// Clean up URL. Ordinary URLs keep the historical validation;
		// bookmarklets are only accepted when explicitly enabled and then
		// stored verbatim as inert text.
		url, err := core.PrepareImportURL(rawURL, allowBookmarklets)
		if err != nil {
			cError.Printf("Skip %s: URL is not valid\n", rawURL)
			return
		}

		// Make sure title is valid Utf-8
		title = validateTitle(title, url)

		// Check if the URL already exist before, both in bookmark
		// file or in database
		if _, exist := mapURL[url]; exist {
			cError.Printf("Skip %s: URL already exists\n", url)
			return
		}

		_, exist, err := db.GetBookmark(ctx, 0, url)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			cError.Printf("Skip %s: Get Bookmark fail, %v", url, err)
			return
		}

		if exist {
			cError.Printf("Skip %s: URL already exists\n", url)
			mapURL[url] = struct{}{}
			return
		}

		// Get bookmark tags
		tags := []model.TagDTO{}
		for _, strTag := range strings.Split(strTags, ",") {
			strTag = normalizeSpace(strTag)
			if strTag != "" {
				tags = append(tags, model.TagDTO{
					Tag: model.Tag{Name: strTag},
				})
			}
		}

		// Get category name for this bookmark
		// and add it as tags (if necessary)
		category := normalizeSpace(h3.Text())
		if category != "" && generateTag {
			tags = append(tags, model.TagDTO{
				Tag: model.Tag{Name: category},
			})
		}

		// Add item to list
		bookmark := model.BookmarkDTO{
			URL:        url,
			Title:      title,
			Tags:       tags,
			ModifiedAt: modifiedDate.Format(model.DatabaseDateFormat),
		}

		mapURL[url] = struct{}{}
		bookmarks = append(bookmarks, bookmark)
	})

	return bookmarks, nil
}
