package patch

import (
	"errors"
	"strings"
	"testing"
)

const bootstrap11 = `<?php

use Illuminate\Foundation\Application;
use Illuminate\Foundation\Configuration\Exceptions;
use Illuminate\Foundation\Configuration\Middleware;

return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        commands: __DIR__.'/../routes/console.php',
        health: '/up',
    )
    ->withMiddleware(function (Middleware $middleware) {
        //
    })
    ->withExceptions(function (Exceptions $exceptions) {
        //
    })->create();
`

func TestTrustProxies(t *testing.T) {
	got, err := TrustProxies(bootstrap11)
	if err != nil {
		t.Fatal(err)
	}
	want := "    ->withMiddleware(function (Middleware $middleware) {\n        $middleware->trustProxies(at: '*');\n        //\n    })"
	if !strings.Contains(got, want) {
		t.Errorf("got:\n%s", got)
	}
	if _, err := TrustProxies(got); !errors.Is(err, ErrAlready) {
		t.Errorf("second run err = %v", err)
	}

	l12 := strings.Replace(bootstrap11, "function (Middleware $middleware) {", "function (Middleware $middleware): void {", 1)
	if got, err := TrustProxies(l12); err != nil || !strings.Contains(got, "void {\n        $middleware->trustProxies") {
		t.Errorf("Laravel 12 form: %v\n%s", err, got)
	}
	if _, err := TrustProxies("<?php return 1;"); !errors.Is(err, ErrNoAnchor) {
		t.Errorf("custom file err = %v", err)
	}
}

const viteStock = `import { defineConfig } from 'vite';
import laravel from 'laravel-vite-plugin';

export default defineConfig({
    plugins: [
        laravel({
            input: ['resources/css/app.css', 'resources/js/app.js'],
            refresh: true,
        }),
    ],
});
`

func TestViteServer(t *testing.T) {
	got, err := ViteServer(viteStock)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "import { defineConfig, loadEnv } from 'vite';\n") {
		t.Errorf("import not updated:\n%s", got)
	}
	if !strings.Contains(got, "export default defineConfig({\n    "+Marker) ||
		!strings.Contains(got, "\n    server: (() => {\n        const env = loadEnv(") ||
		!strings.Contains(got, "\n    })(),\n    plugins: [") {
		t.Errorf("block not inserted as expected:\n%s", got)
	}
	if _, err := ViteServer(got); !errors.Is(err, ErrAlready) {
		t.Errorf("second run err = %v", err)
	}
}

func TestViteServerVariants(t *testing.T) {
	plus := strings.Replace(viteStock, "from 'vite'", "from 'vite-plus'", 1)
	if got, err := ViteServer(plus); err != nil || !strings.Contains(got, "import { defineConfig, loadEnv } from 'vite-plus';") {
		t.Errorf("vite-plus: %v\n%s", err, got)
	}

	noImport := strings.Replace(viteStock, "import { defineConfig } from 'vite';\n", "", 1)
	if got, err := ViteServer(noImport); err != nil || !strings.Contains(got, "import laravel from 'laravel-vite-plugin';\nimport { loadEnv } from 'vite';") {
		t.Errorf("no vite import: %v\n%s", err, got)
	}

	hasLoadEnv := strings.Replace(viteStock, "{ defineConfig }", "{ defineConfig, loadEnv }", 1)
	if got, err := ViteServer(hasLoadEnv); err != nil || strings.Count(got, "loadEnv }") != 1 {
		t.Errorf("existing loadEnv: %v\n%s", err, got)
	}

	withServer := strings.Replace(viteStock, "plugins: [", "server: { port: 5173 },\n    plugins: [", 1)
	if _, err := ViteServer(withServer); !errors.Is(err, ErrHasKey) {
		t.Errorf("server key err = %v", err)
	}

	fn := strings.Replace(viteStock, "defineConfig({", "defineConfig(({ mode }) => ({", 1)
	if _, err := ViteServer(fn); !errors.Is(err, ErrNoAnchor) {
		t.Errorf("function form err = %v", err)
	}
}
