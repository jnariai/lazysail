package main

import (
	"context"
	"testing"
)

func TestDevBuildRefusesUpdateAndUninstall(t *testing.T) {
	// run() migrates the config dir; keep it away from the real one.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	old := channel
	channel = "dev"
	defer func() { channel = old }()
	for _, cmd := range []string{"update", "upgrade", "uninstall"} {
		if code := run(context.Background(), []string{cmd}); code != 2 {
			t.Errorf("%s: exit %d, want 2", cmd, code)
		}
	}
}
