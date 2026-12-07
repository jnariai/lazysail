package legacy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateDir(t *testing.T) {
	root := t.TempDir()
	oldDir, newDir := filepath.Join(root, "lazydomain"), filepath.Join(root, "lazysail")

	if moved, err := migrateDir(oldDir, newDir); moved || err != nil {
		t.Fatalf("nothing to move: moved=%v err=%v", moved, err)
	}

	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, "state.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if moved, err := migrateDir(oldDir, newDir); !moved || err != nil {
		t.Fatalf("moved=%v err=%v", moved, err)
	}
	if _, err := os.Stat(filepath.Join(newDir, "state.json")); err != nil {
		t.Errorf("state.json not moved: %v", err)
	}

	// Both present: never overwrite the new dir.
	_ = os.MkdirAll(oldDir, 0o755)
	if moved, err := migrateDir(oldDir, newDir); moved || err != nil {
		t.Errorf("must not move over an existing dir: moved=%v err=%v", moved, err)
	}
}
