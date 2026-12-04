package archive_test

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"

	"github.com/go-shiori/shiori/internal/archive"
	"github.com/go-shiori/warc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/bbolt"
)

// fixedHTML is the fixed page used by the tests: it references the same
// large image under three different URLs.
const fixedHTML = `<html>
<head><title>dedup test</title></head>
<body>
<p>This is an example article used to test archive deduplication.</p>
<img src="/img/one.png">
<img src="/img/two.png">
<img src="/img/three.png">
</body>
</html>`

var rxImgSrc = regexp.MustCompile(`<img src="([^"]+)"`)

// makeLargePNG creates a deterministic, noisy (poorly compressible) image
// so the archive size is dominated by the stored image payloads.
func makeLargePNG(t *testing.T) []byte {
	t.Helper()

	rng := rand.New(rand.NewSource(1))
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8(rng.Intn(256)),
				G: uint8(rng.Intn(256)),
				B: uint8(rng.Intn(256)),
				A: 255,
			})
		}
	}

	buf := bytes.NewBuffer(nil)
	require.NoError(t, png.Encode(buf, img))
	return buf.Bytes()
}

// requestCounter counts how many times each path was requested.
type requestCounter struct {
	sync.Mutex
	counts map[string]int
}

func (rc *requestCounter) inc(path string) {
	rc.Lock()
	defer rc.Unlock()
	rc.counts[path]++
}

func (rc *requestCounter) get(path string) int {
	rc.Lock()
	defer rc.Unlock()
	return rc.counts[path]
}

// newTestServer serves fixedHTML at / and the same image bytes under
// three different image URLs.
func newTestServer(t *testing.T, img []byte) (*httptest.Server, *requestCounter) {
	t.Helper()

	counter := &requestCounter{counts: make(map[string]int)}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		counter.inc(r.URL.Path)
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, fixedHTML)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(img)
	})

	return httptest.NewServer(mux), counter
}

func createArchive(t *testing.T, serverURL, dstPath string) {
	t.Helper()

	err := warc.NewArchive(warc.ArchivalRequest{
		URL:         serverURL,
		ContentType: "text/html",
	}, dstPath)
	require.NoError(t, err)
}

func gunzip(t *testing.T, data []byte) []byte {
	t.Helper()

	zr, err := gzip.NewReader(bytes.NewReader(data))
	require.NoError(t, err)
	raw, err := io.ReadAll(zr)
	require.NoError(t, err)
	return raw
}

// imageResourceNames reads the archived root document and returns the
// resource names the archived HTML references in its <img> tags, i.e.
// the requests an offline renderer would issue.
func imageResourceNames(t *testing.T, arc *archive.Archive) []string {
	t.Helper()

	root, contentType, err := arc.Read("")
	require.NoError(t, err)
	assert.Contains(t, contentType, "text/html")

	html := string(gunzip(t, root))
	matches := rxImgSrc.FindAllStringSubmatch(html, -1)
	require.Len(t, matches, 3, "archived HTML should reference three images")

	names := []string{}
	for _, m := range matches {
		names = append(names, m[1])
	}
	return names
}

func TestDeduplicate(t *testing.T) {
	img := makeLargePNG(t)
	server, counter := newTestServer(t, img)
	defer server.Close()

	tmpDir := t.TempDir()
	legacyPath := filepath.Join(tmpDir, "archive-legacy")
	dedupPath := filepath.Join(tmpDir, "archive-dedup")

	// Archive the same page twice: once kept as-is (legacy layout) and
	// once deduplicated.
	createArchive(t, server.URL, legacyPath)
	createArchive(t, server.URL, dedupPath)

	legacySize, err := os.Stat(legacyPath)
	require.NoError(t, err)

	t.Run("reduces archive size", func(t *testing.T) {
		n, err := archive.Deduplicate(dedupPath)
		require.NoError(t, err)
		assert.Equal(t, 2, n, "three identical images should collapse into one stored payload")

		dedupSize, err := os.Stat(dedupPath)
		require.NoError(t, err)

		t.Logf("archive size: legacy=%d deduplicated=%d (image payload=%d)",
			legacySize.Size(), dedupSize.Size(), len(img))

		// Two of the three payload copies (each roughly len(img) once
		// gzipped, since the noise image barely compresses) must be gone.
		assert.Less(t, dedupSize.Size(), legacySize.Size()-int64(len(img)),
			"deduplicated archive should be smaller than the legacy one")
	})

	t.Run("offline render resolves every original URL", func(t *testing.T) {
		arc, err := archive.Open(dedupPath)
		require.NoError(t, err)
		defer arc.Close()

		// The archived HTML still references three distinct resources,
		// so an offline renderer issues three resource requests.
		names := imageResourceNames(t, arc)
		assert.Len(t, names, 3)
		assert.NotEqual(t, names[0], names[1])
		assert.NotEqual(t, names[1], names[2])

		served := 0
		for _, name := range names {
			require.True(t, arc.HasResource(name), "resource %s should exist", name)

			content, contentType, err := arc.Read(name)
			require.NoError(t, err)
			assert.Contains(t, contentType, "image/png")
			assert.Equal(t, img, gunzip(t, content),
				"resource %s must serve the original image bytes", name)
			served++
		}
		assert.Equal(t, 3, served, "all three resource requests must be served offline")
	})

	t.Run("stores the payload only once", func(t *testing.T) {
		arc, err := archive.Open(dedupPath)
		require.NoError(t, err)
		names := imageResourceNames(t, arc)
		arc.Close()

		db, err := bbolt.Open(dedupPath, 0o600, &bbolt.Options{ReadOnly: true})
		require.NoError(t, err)
		defer db.Close()

		withContent, withRef := 0, 0
		err = db.View(func(tx *bbolt.Tx) error {
			for _, name := range names {
				bucket := tx.Bucket([]byte(name))
				require.NotNil(t, bucket, "bucket %s should exist", name)
				if bucket.Get([]byte("content")) != nil {
					withContent++
				}
				if ref := bucket.Get([]byte("ref")); ref != nil {
					withRef++
					// The reference must point at the bucket that kept
					// the payload.
					assert.NotNil(t, tx.Bucket(ref), "ref target should exist")
				}
			}
			return nil
		})
		require.NoError(t, err)
		assert.Equal(t, 1, withContent, "exactly one bucket should keep the payload")
		assert.Equal(t, 2, withRef, "the other two buckets should reference it")
	})

	t.Run("does not fetch resources again", func(t *testing.T) {
		// Archival fetched each distinct URL exactly once; deduplication
		// only reuses storage and must not issue new requests.
		for _, path := range []string{"/img/one.png", "/img/two.png", "/img/three.png"} {
			assert.Equal(t, 2, counter.get(path),
				"%s should be fetched once per archival run", path)
		}
	})

	t.Run("legacy archive stays readable", func(t *testing.T) {
		arc, err := archive.Open(legacyPath)
		require.NoError(t, err)
		defer arc.Close()

		names := imageResourceNames(t, arc)
		for _, name := range names {
			content, _, err := arc.Read(name)
			require.NoError(t, err)
			assert.Equal(t, img, gunzip(t, content))
		}
	})

	t.Run("is idempotent", func(t *testing.T) {
		n, err := archive.Deduplicate(dedupPath)
		require.NoError(t, err)
		assert.Equal(t, 0, n, "second run should find nothing to deduplicate")

		arc, err := archive.Open(dedupPath)
		require.NoError(t, err)
		defer arc.Close()

		for _, name := range imageResourceNames(t, arc) {
			content, _, err := arc.Read(name)
			require.NoError(t, err)
			assert.Equal(t, img, gunzip(t, content))
		}
	})
}

func TestOpenMissingArchive(t *testing.T) {
	_, err := archive.Open(filepath.Join(t.TempDir(), "does-not-exist"))
	assert.Error(t, err)
}
