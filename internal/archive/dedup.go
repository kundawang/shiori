package archive

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"time"

	"go.etcd.io/bbolt"
)

// Deduplicate finds resources with identical payloads inside the archive
// at path and stores each distinct payload only once. Duplicate buckets
// keep their name and content type, but their payload is replaced by a
// reference to the canonical bucket, so every original URL still resolves
// to the correct bytes when the archive is read back.
//
// The archive is rewritten in a single bbolt transaction and then
// compacted into a new file that atomically replaces the original, so an
// interrupted run never leaves a partially rewritten archive behind.
// Archives without duplicates are left untouched.
//
// It returns the number of resources that were deduplicated.
func Deduplicate(path string) (int, error) {
	db, err := bbolt.Open(path, os.ModePerm, &bbolt.Options{Timeout: 10 * time.Second})
	if err != nil {
		return 0, fmt.Errorf("failed to open archive: %w", err)
	}

	deduplicated := 0
	err = db.Update(func(tx *bbolt.Tx) error {
		canonical := make(map[[sha256.Size]byte]string)

		return tx.ForEach(func(name []byte, bucket *bbolt.Bucket) error {
			content := bucket.Get([]byte(contentKey))
			if content == nil {
				// No payload stored (already a reference); nothing to do.
				return nil
			}

			digest := digestContent(content)
			canonicalName, seen := canonical[digest]
			if !seen {
				canonical[digest] = string(name)
				return nil
			}

			// An identical payload is already stored under canonicalName;
			// replace this bucket's payload by a reference to it.
			if err := bucket.Put([]byte(refKey), []byte(canonicalName)); err != nil {
				return err
			}
			if err := bucket.Delete([]byte(contentKey)); err != nil {
				return err
			}

			deduplicated++
			return nil
		})
	})
	if err != nil {
		db.Close()
		return 0, fmt.Errorf("failed to deduplicate archive: %w", err)
	}

	if deduplicated == 0 {
		return 0, db.Close()
	}

	// bbolt never shrinks its file, so compact the database into a new
	// file to actually reclaim the space of the removed payloads.
	tmpPath := path + ".compact"
	defer os.Remove(tmpPath)

	tmpDB, err := bbolt.Open(tmpPath, os.ModePerm, nil)
	if err != nil {
		db.Close()
		return 0, fmt.Errorf("failed to create compacted archive: %w", err)
	}

	err = bbolt.Compact(tmpDB, db, 0)
	closeErr := tmpDB.Close()
	if err != nil {
		db.Close()
		return 0, fmt.Errorf("failed to compact archive: %w", err)
	}
	if closeErr != nil {
		db.Close()
		return 0, fmt.Errorf("failed to close compacted archive: %w", closeErr)
	}

	if err := db.Close(); err != nil {
		return 0, fmt.Errorf("failed to close archive: %w", err)
	}

	// Atomically replace the original archive with the compacted one.
	if err := os.Rename(tmpPath, path); err != nil {
		return 0, fmt.Errorf("failed to replace archive with compacted one: %w", err)
	}

	return deduplicated, nil
}

// digestContent hashes the payload of a stored resource. Payloads are
// stored gzipped; the digest is computed over the decompressed bytes so
// identical payloads match even if their gzip streams differ.
func digestContent(gzipped []byte) [sha256.Size]byte {
	if zr, err := gzip.NewReader(bytes.NewReader(gzipped)); err == nil {
		if raw, err := io.ReadAll(zr); err == nil {
			return sha256.Sum256(raw)
		}
	}

	// Not a (valid) gzip stream: fall back to the stored bytes.
	return sha256.Sum256(gzipped)
}
