package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/xDarkOne/krot/internal/inventory"
)

func TestDeleteOldBackups(t *testing.T) {
	t.Setenv("KROT_HOME", t.TempDir())
	app := &App{inv: &inventory.Inventory{Nodes: map[string]*inventory.Node{
		"ru": {Name: "ru"}, "eu": {Name: "eu"},
	}}}
	const newest = "ru-20261128-150000.tar.gz.age"
	const older = "old-name-20261127-150000.tar.gz.age"
	const oldest = "ru-20261126-150000.tar.gz.age"
	write := func(node, name string) string {
		t.Helper()
		dir := backupDir(node)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("archive fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	other := write("eu", oldest)
	unrelated := write("ru", "notes.txt")
	newestPath := write("ru", newest)
	olderPath := write("ru", older)
	oldestPath := write("ru", oldest)

	if _, err := app.DeleteOldBackups("ru", newest, []string{older}); err == nil {
		t.Fatal("stale confirmation was accepted")
	}
	if _, err := os.Stat(olderPath); err != nil {
		t.Fatalf("stale confirmation removed an archive: %v", err)
	}
	count, err := app.DeleteOldBackups("ru", newest, []string{older, oldest})
	if err != nil || count != 2 {
		t.Fatalf("deleted %d, error %v", count, err)
	}
	for _, path := range []string{olderPath, oldestPath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("old archive remains: %s, %v", path, err)
		}
	}
	for _, path := range []string{newestPath, other, unrelated} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unexpected removal: %s, %v", path, err)
		}
	}
	if _, err := app.DeleteOldBackups("ru", newest, []string{newest}); err == nil {
		t.Fatal("accepted deletion of the last archive")
	}
}
