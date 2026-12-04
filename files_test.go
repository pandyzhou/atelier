package main

import (
	"os"
	"path/filepath"
	"testing"

	"filippo.io/age"
	"github.com/egoist/mygo/ui"

	"github.com/pandyzhou/atelier/internal/features/crypt"
	"github.com/pandyzhou/atelier/internal/store"
)

// TestOpenFiles hands the app a file as the context menu's entry does, by a
// path relative to where it was started: the page that encrypts and
// decrypts shows, and the file is done.
func TestOpenFiles(t *testing.T) {
	a := newApp(store.Open(t.TempDir()))
	a.win = &fakeWindow{}
	tt := ui.NewTester(a.view, 1280, 800)
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	keys, work := t.TempDir(), t.TempDir()
	key := filepath.Join(keys, "k.key")
	os.WriteFile(key, []byte(id.String()+"\n"), 0o600)
	a.cryptPage().SetKeyFile(key)
	os.WriteFile(filepath.Join(work, "note.txt"), []byte("x"), 0o644)

	a.openFiles(crypt.FilesIn([]string{crypt.Flag, "note.txt"}), work)
	tt.Frame()
	if a.selected != "crypt" || !tt.HasText("文件加密") {
		t.Fatalf("the page does not show: %q", a.selected)
	}
	if _, err := os.Stat(filepath.Join(work, "note.txt.age")); err != nil {
		t.Fatalf("not encrypted: %v (texts %q)", err, tt.Texts())
	}
	if !tt.HasText("资源管理器右键菜单") {
		t.Fatalf("no switch for the context menu: %q", tt.Texts())
	}
}
