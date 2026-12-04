package handlers

import (
	"context"
	"net/http"
	"strconv"
	"testing"

	"github.com/go-shiori/shiori/internal/http/templates"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// TestBookmarkletSharePageInert verifies that the public share/content page
// renders a javascript: bookmarklet as escaped inert text instead of a
// navigable javascript: href, while ordinary links keep the normal
// "View Original" anchor.
func TestBookmarkletSharePageInert(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)
	require.NoError(t, templates.SetupTemplates(deps.Config()))

	bookmarkletURL := `javascript:(function(){alert("bookmarklet")})();`
	bookmarklet := model.BookmarkDTO{
		URL:    bookmarkletURL,
		Title:  "My Bookmarklet",
		Public: 1, // publicly shareable without login
	}
	saved, err := deps.Database().SaveBookmarks(context.Background(), true, bookmarklet)
	require.NoError(t, err)
	require.Len(t, saved, 1)

	t.Run("bookmarklet is rendered as inert text", func(t *testing.T) {
		c, w := testutil.NewTestWebContextWithMethod("GET", "/bookmark/"+strconv.Itoa(saved[0].ID)+"/content")
		testutil.SetRequestPathValue(c, "id", strconv.Itoa(saved[0].ID))

		HandleBookmarkContent(deps, c)

		require.Equal(t, http.StatusOK, w.Code)
		body := w.Body.String()

		// No live javascript: href may be emitted anywhere on the page.
		require.NotContains(t, body, `href="javascript:`)
		require.NotContains(t, body, `href='javascript:`)
		// The bookmarklet is shown as text, HTML-escaped (quotes encoded).
		require.Contains(t, body, `class="original-url bookmarklet-url"`)
		require.Contains(t, body, `javascript:(function(){alert(&#34;bookmarklet&#34;)})();`)
		// The raw unescaped script must not appear as executable markup.
		require.NotContains(t, body, `alert("bookmarklet")`)
	})

	t.Run("ordinary link keeps View Original anchor", func(t *testing.T) {
		normal := model.BookmarkDTO{
			URL:    "https://example.com/article?a=1&b=2",
			Title:  "Normal Article",
			Public: 1,
		}
		normalSaved, err := deps.Database().SaveBookmarks(context.Background(), true, normal)
		require.NoError(t, err)

		c, w := testutil.NewTestWebContextWithMethod("GET", "/bookmark/"+strconv.Itoa(normalSaved[0].ID)+"/content")
		testutil.SetRequestPathValue(c, "id", strconv.Itoa(normalSaved[0].ID))

		HandleBookmarkContent(deps, c)

		require.Equal(t, http.StatusOK, w.Code)
		body := w.Body.String()
		require.Contains(t, body, `href="https://example.com/article?a=1&amp;b=2"`)
		require.Contains(t, body, "View Original")
		require.NotContains(t, body, "bookmarklet-url")
	})
}
