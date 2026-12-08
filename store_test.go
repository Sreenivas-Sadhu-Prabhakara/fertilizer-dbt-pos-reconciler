package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sreenivas-sadhu-prabhakara/fertilizer-dbt-pos-reconciler/internal/recon"
)

func TestStoreStartsEmptyWithoutWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "data.json")
	s, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Read(func(b *recon.Book) {
		if len(b.Products) == 0 || len(b.Sales) != 0 {
			t.Errorf("new book: %+v", b)
		}
	})
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("opening should not create the file")
	}
	if err := s.Write(func(b *recon.Book) error { b.Dealer.Name = "X"; return nil }); err != nil {
		t.Fatal(err)
	}
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	again.Read(func(b *recon.Book) {
		if b.Dealer.Name != "X" {
			t.Errorf("reopened: %q", b.Dealer.Name)
		}
	})
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp-*"))
	if len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestStoreRefusesCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenStore(path); err == nil {
		t.Error("a corrupt data file should be refused, not silently replaced")
	}
	empty := filepath.Join(t.TempDir(), "empty.json")
	_ = os.WriteFile(empty, nil, 0o600)
	if _, err := OpenStore(empty); err != nil {
		t.Errorf("an empty file is a new book: %v", err)
	}
}

func TestFailedWriteLeavesBookUnchanged(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Write(func(b *recon.Book) error { b.Dealer.Name = "kept"; return nil })
	_ = s.Write(func(b *recon.Book) error { b.Dealer.Name = "lost"; return os.ErrInvalid })
	s.Read(func(b *recon.Book) {
		if b.Dealer.Name != "kept" {
			t.Errorf("a failed edit changed the book: %q", b.Dealer.Name)
		}
	})
}
