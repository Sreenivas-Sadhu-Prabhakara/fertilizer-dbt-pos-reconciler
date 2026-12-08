package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/fertilizer-dbt-pos-reconciler/internal/recon"
)

// Store keeps the book in memory and on disk in one plain JSON file. Writes go
// to a temporary file in the same directory and are renamed over the old one,
// so a crash or a full disk leaves the previous good file intact.
type Store struct {
	mu   sync.RWMutex
	path string
	book *recon.Book
}

// OpenStore loads the data file, or starts an empty book if there is none.
// Nothing is written until something is saved.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, book: recon.NewBook()}

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return s, nil
	}
	loaded := &recon.Book{}
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is not valid JSON: %w", absolute, err)
	}
	loaded.Normalise()
	s.book = loaded
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// Read runs fn against the book under a read lock. fn must not keep the
// pointer or change anything behind it.
func (s *Store) Read(fn func(b *recon.Book)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.book)
}

// Write runs fn against a copy of the book and, if fn succeeds, saves the
// copy and keeps it. A failed edit or a failed save leaves the book as it was.
func (s *Store) Write(fn func(b *recon.Book) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := clone(s.book)
	if err != nil {
		return err
	}
	if err := fn(next); err != nil {
		return err
	}
	next.Normalise()
	if err := save(s.path, next); err != nil {
		return err
	}
	s.book = next
	return nil
}

// Replace swaps the whole book, used to load the worked example.
func (s *Store) Replace(b *recon.Book) error {
	return s.Write(func(next *recon.Book) error { *next = *b; return nil })
}

func clone(b *recon.Book) (*recon.Book, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, fmt.Errorf("could not copy the book: %w", err)
	}
	out := &recon.Book{}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("could not copy the book: %w", err)
	}
	return out, nil
}

// save writes the data file atomically: a temporary file in the same
// directory, flushed, then renamed over the target.
func save(path string, b *recon.Book) error {
	raw, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the book: %w", err)
	}
	raw = append(raw, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", path, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	// Stock and sales figures are the dealer's business; owner-only.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("could not replace %s: %w", path, err)
	}
	return nil
}
