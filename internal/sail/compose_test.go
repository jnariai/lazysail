package sail

import (
	"os"
	"path/filepath"
	"testing"
)

const sailCompose = `services:
    laravel.test:
        build:
            context: './vendor/laravel/sail/runtimes/8.4'
        image: 'sail-8.4/app'
        ports:
            - '${APP_PORT:-80}:80'
            - '${VITE_PORT:-5173}:${VITE_PORT:-5173}'
        environment:
            WWWUSER: '${WWWUSER}'
            XDEBUG_CONFIG: '${SAIL_XDEBUG_CONFIG:-client_host=host.docker.internal}'
    pgsql:
        image: 'postgres:18-alpine'
        ports:
            - '${FORWARD_DB_PORT:-5432}:5432'
        environment:
            PGPASSWORD: '${DB_PASSWORD:-secret}'
    mailpit:
        image: 'axllent/mailpit:latest'
        ports:
            -
                published: '${FORWARD_MAILPIT_PORT:-1025}'
                target: 1025
            - '${FORWARD_MAILPIT_DASHBOARD_PORT:-8025}:8025'
networks:
    sail:
        driver: bridge
volumes:
    sail-pgsql:
        driver: local
`

func TestParseCompose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "compose.yaml")
	if err := os.WriteFile(path, []byte(sailCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := ParseCompose(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(c.Services); got != 3 || !c.HasService("mailpit") || c.HasService("sail") {
		t.Errorf("services = %v", c.Services)
	}
	want := map[string]PortVar{
		"APP_PORT":                       {"APP_PORT", 80, "laravel.test"},
		"VITE_PORT":                      {"VITE_PORT", 5173, "laravel.test"},
		"FORWARD_DB_PORT":                {"FORWARD_DB_PORT", 5432, "pgsql"},
		"FORWARD_MAILPIT_PORT":           {"FORWARD_MAILPIT_PORT", 1025, "mailpit"},
		"FORWARD_MAILPIT_DASHBOARD_PORT": {"FORWARD_MAILPIT_DASHBOARD_PORT", 8025, "mailpit"},
	}
	if len(c.PortVars) != len(want) {
		t.Fatalf("vars = %+v", c.PortVars)
	}
	for _, v := range c.PortVars {
		if want[v.Name] != v {
			t.Errorf("%s = %+v, want %+v", v.Name, v, want[v.Name])
		}
	}
}

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("composer.json", `{"require-dev":{"laravel/sail":"^1.4"}}`)
	if _, ok := Detect(dir); ok {
		t.Error("no vendor/bin/sail yet")
	}
	write("vendor/bin/sail", "")
	if _, ok := Detect(dir); ok {
		t.Error("no compose file yet")
	}
	write("docker-compose.yml", "services:\n")
	if f, ok := Detect(dir); !ok || filepath.Base(f) != "docker-compose.yml" {
		t.Errorf("Detect = %q, %v", f, ok)
	}
}
