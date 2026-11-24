package sites

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jnariai/lazysail/internal/state"
)

const testCompose = `services:
    laravel.test:
        ports:
            - '${APP_PORT:-80}:80'
            - '${VITE_PORT:-5173}:${VITE_PORT:-5173}'
    pgsql:
        ports:
            - '${FORWARD_DB_PORT:-5432}:5432'
    mailpit:
        ports:
            - '${FORWARD_MAILPIT_PORT:-1025}:1025'
            - '${FORWARD_MAILPIT_DASHBOARD_PORT:-8025}:8025'
`

const testBootstrap = `<?php
return Application::configure(basePath: dirname(__DIR__))
    ->withMiddleware(function (Middleware $middleware): void {
        //
    })->create();
`

func sailProject(t *testing.T, root, name, env string) string {
	t.Helper()
	dir := project(t, root, name, env)
	write(t, filepath.Join(dir, "composer.json"), `{"require":{"laravel/framework":"^13"},"require-dev":{"laravel/sail":"^1"}}`)
	write(t, filepath.Join(dir, "vendor", "bin", "sail"), "")
	write(t, filepath.Join(dir, "compose.yaml"), testCompose)
	write(t, filepath.Join(dir, "bootstrap", "app.php"), testBootstrap)
	write(t, filepath.Join(dir, "vite.config.js"), "import { defineConfig } from 'vite';\n\nexport default defineConfig({\n    plugins: [],\n});\n")
	return dir
}

func TestSailAddPlanAndRemoveRoundTrip(t *testing.T) {
	listening = func(int) bool { return false }
	defer func() { listening = Listening }()

	root := t.TempDir()
	env := "APP_NAME=Shop\nAPP_URL=http://localhost\nAPP_PORT=8080\n"
	dir := sailProject(t, root, "shop", env)
	st := &state.State{Sites: []state.Site{{Label: "other", Dir: "/x/other", AppPort: 8001, VitePort: 5174, Slot: 1,
		Ports: map[string]int{"APP_PORT": 8001, "VITE_PORT": 5174}}}}

	plan, err := PlanAdd(st, dir)
	if err != nil {
		t.Fatal(err)
	}
	s := plan.Site
	if s.Slot != 2 || s.AppPort != 8080 || s.VitePort != 5175 || s.Ports["FORWARD_DB_PORT"] != 5434 {
		t.Errorf("site = %+v", s)
	}
	if s.Services["mailpit"] != 8027 {
		t.Errorf("services = %v", s.Services)
	}
	if !plan.PortsChanged {
		t.Error("VITE_PORT moved, so a restart is needed")
	}
	if len(plan.Changes) != 3 || len(plan.Manual) != 0 {
		t.Fatalf("changes = %d, manual = %v", len(plan.Changes), plan.Manual)
	}
	d := Diffs(plan.Changes)
	for _, want := range []string{"+APP_URL=https://shop.test", "+VITE_APP_URL=https://vite.shop.test", "+        $middleware->trustProxies(at: '*');", "+    server: (() => {"} {
		if !strings.Contains(d, want) {
			t.Errorf("diff misses %q:\n%s", want, d)
		}
	}

	if err := WriteChanges(plan.Changes); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, EnvBackup)); string(b) != env {
		t.Errorf("backup = %q", b)
	}
	if err := WriteChanges(plan.Changes); err == nil {
		t.Error("a stale plan must be refused")
	}

	// Re-planning an applied project changes nothing.
	again, err := PlanAdd(plan.Next, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Changes) != 0 || again.Site.Slot != 2 || again.PortsChanged {
		t.Errorf("second plan: changes=%d slot=%d portsChanged=%v\n%s", len(again.Changes), again.Site.Slot, again.PortsChanged, Diffs(again.Changes))
	}

	site, _ := plan.Next.ByDir(dir)
	rm, err := PlanRemoveFull(plan.Next, site)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteChanges(rm.Changes); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".env")); string(b) != env {
		t.Errorf(".env after remove:\n%s\nwant:\n%s", b, env)
	}
}

func TestSailAddKeepsManualStepForCustomVite(t *testing.T) {
	listening = func(int) bool { return false }
	defer func() { listening = Listening }()

	dir := sailProject(t, t.TempDir(), "shop", "")
	write(t, filepath.Join(dir, "vite.config.js"), "export default defineConfig(({ mode }) => ({ server: { port: 1 } }));\n")
	plan, err := PlanAdd(&state.State{}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Changes) != 2 || len(plan.Manual) != 1 || !strings.HasPrefix(plan.Manual[0].Title, "vite.config.js") {
		t.Errorf("changes=%d manual=%v", len(plan.Changes), titles(plan.Manual))
	}
}

func TestEnvDiffMasksContext(t *testing.T) {
	c := FileChange{Rel: ".env", Old: "SECRET=hunter2\nAPP_URL=http://localhost\n# note=x\n", New: "SECRET=hunter2\nAPP_URL=https://shop.test\n# note=x\n"}
	d := c.Diff()
	if strings.Contains(d, "hunter2") || !strings.Contains(d, " SECRET=…") || !strings.Contains(d, "+APP_URL=https://shop.test") || !strings.Contains(d, " # note=x") {
		t.Errorf("diff:\n%s", d)
	}
}
