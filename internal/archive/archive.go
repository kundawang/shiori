// Package archive reads and compacts the bbolt-based offline archives
// created by github.com/go-shiori/warc. It adds content-addressed
// deduplication: resources with identical payloads inside a single
// archive are stored only once, while every original URL keeps its
// own bucket that references the shared payload.
package archive

import (
	"fmt"
	"os"

	"go.etcd.io/bbolt"
)

const (
	// rootResourceName is the bucket name used by warc for the archived
	// root document.
	rootResourceName = "archive-root"

	// contentKey holds the gzipped resource payload inside a bucket.
	contentKey = "content"
	// typeKey holds the resource content type inside a bucket.
	typeKey = "type"
	// refKey marks a bucket whose payload is stored in another bucket.
	// Its value is the name of the canonical bucket holding the content.
	refKey = "ref"

	// maxRefDepth bounds reference chasing to guard against cycles in
	// corrupted archives.
	maxRefDepth = 10
)

// Archive is the storage for an archived web page. It is a drop-in
// replacement for warc.Archive that additionally resolves content
// references created by Deduplicate. Archives without references
// (created before deduplication existed) read exactly as before.
type Archive struct {
	db *bbolt.DB
}

// Open opens the archive from specified path.
func Open(path string) (*Archive, error) {
	// Make sure archive exists
	info, err := os.Stat(path)
	if os.IsNotExist(err) || info.IsDir() {
		return nil, fmt.Errorf("archive doesn't exist")
	}

	// Open database
	options := &bbolt.Options{
		ReadOnly: true,
	}

	db, err := bbolt.Open(path, os.ModePerm, options)
	if err != nil {
		return nil, err
	}

	return &Archive{db: db}, nil
}

// Close closes the storage.
func (arc *Archive) Close() {
	arc.db.Close()
}

// Read fetches the resource with specified name from archive, following
// content references if the resource shares its payload with another one.
// The returned content is still gzipped, as stored in the archive.
func (arc *Archive) Read(name string) ([]byte, string, error) {
	// Make sure name exists
	if name == "" {
		name = rootResourceName
	}

	var content []byte
	var strContentType string

	err := arc.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket([]byte(name))
		if bucket == nil {
			return fmt.Errorf("%s doesn't exist", name)
		}

		contentType := bucket.Get([]byte(typeKey))
		if contentType == nil {
			return fmt.Errorf("%s doesn't exist", name)
		}
		strContentType = string(contentType)

		content = bucket.Get([]byte(contentKey))

		// Follow content references created by Deduplicate. The content
		// type always comes from the originally requested resource.
		for depth := 0; content == nil && depth < maxRefDepth; depth++ {
			ref := bucket.Get([]byte(refKey))
			if ref == nil {
				break
			}

			bucket = tx.Bucket(ref)
			if bucket == nil {
				return fmt.Errorf("%s references missing resource %s", name, ref)
			}

			content = bucket.Get([]byte(contentKey))
		}

		if content == nil {
			return fmt.Errorf("%s doesn't exist", name)
		}

		return nil
	})

	if err != nil {
		return nil, "", err
	}

	return content, strContentType, nil
}

// HasResource checks if the resource exists in archive.
func (arc *Archive) HasResource(name string) bool {
	// Make sure name exists
	if name == "" {
		name = rootResourceName
	}

	var exists bool
	arc.db.View(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket([]byte(name))
		exists = bucket != nil
		return nil
	})

	return exists
}
