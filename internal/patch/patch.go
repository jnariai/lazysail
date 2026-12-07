// Package patch makes the small, recognisable edits lazysail applies to
// bootstrap/app.php and vite.config.*. Each patcher either returns the new
// content or says why it left the file alone, so the caller can fall back to
// printing the manual step.
package patch

import (
	"errors"
	"regexp"
	"strings"
)

// Marker is placed on the Vite block so it is never inserted twice.
const Marker = "// lazysail"

var (
	ErrAlready  = errors.New("already configured")
	ErrNoAnchor = errors.New("could not find where to insert it")
	ErrHasKey   = errors.New("it already has a server: key")
)

var middlewareRe = regexp.MustCompile(`->withMiddleware\(\s*function\s*\(\s*Middleware\s+\$middleware\s*\)\s*(?::\s*void\s*)?\{`)

// TrustProxies inserts `$middleware->trustProxies(at: '*');` as the first
// statement of the withMiddleware closure.
func TrustProxies(src string) (string, error) {
	if strings.Contains(src, "trustProxies") {
		return src, ErrAlready
	}
	loc := middlewareRe.FindStringIndex(src)
	if loc == nil {
		return src, ErrNoAnchor
	}
	nl := newline(src)
	indent := bodyIndent(src[loc[1]:], lineIndent(src, loc[0])+"    ")
	insert := nl + indent + "$middleware->trustProxies(at: '*');"
	return src[:loc[1]] + insert + src[loc[1]:], nil
}

var (
	defineObjRe  = regexp.MustCompile(`defineConfig\(\s*\{`)
	serverKeyRe  = regexp.MustCompile(`(?m)^\s*server\s*:|[{,]\s*server\s*:`)
	viteImportRe = regexp.MustCompile(`import\s*\{([^}]*)\}\s*from\s*(['"])(vite|vite-plus)['"]\s*;?`)
	importLineRe = regexp.MustCompile(`(?m)^import\s.*$`)
)

// ViteServer inserts an env-driven server block right after
// `defineConfig({`, and adds loadEnv to the vite import. It refuses configs
// that already have a server key or don't pass an object literal.
func ViteServer(src string) (string, error) {
	if strings.Contains(src, Marker) {
		return src, ErrAlready
	}
	if serverKeyRe.MatchString(src) {
		return src, ErrHasKey
	}
	loc := defineObjRe.FindStringIndex(src)
	if loc == nil {
		return src, ErrNoAnchor
	}
	nl := newline(src)
	unit := bodyIndent(src[loc[1]:], lineIndent(src, loc[0])+"    ")
	block := strings.ReplaceAll(viteBlock, "\t", unit)
	block = strings.ReplaceAll(block, "\n", nl)
	out := src[:loc[1]] + nl + block + src[loc[1]:]
	return withLoadEnv(out, nl), nil
}

// The block is written with tabs for one indentation unit each; they are
// replaced with the file's own indentation.
const viteBlock = "\t" + Marker + `: dev server behind https://vite.<project>.test, values from .env
	server: (() => {
		const env = loadEnv(process.env.NODE_ENV ?? 'development', process.cwd(), '');
		const port = Number(env.VITE_PORT || 5173);
		if (!env.VITE_APP_URL) {
			return { host: '0.0.0.0', port, strictPort: true };
		}
		const vite = new URL(env.VITE_APP_URL);
		return {
			host: '0.0.0.0',
			port,
			strictPort: true,
			origin: vite.origin,
			allowedHosts: [vite.hostname],
			cors: { origin: env.APP_URL },
			hmr: { host: vite.hostname, protocol: 'wss', clientPort: 443 },
		};
	})(),`

func withLoadEnv(src, nl string) string {
	if m := viteImportRe.FindStringSubmatchIndex(src); m != nil {
		names := src[m[2]:m[3]]
		for _, n := range strings.Split(names, ",") {
			if strings.TrimSpace(n) == "loadEnv" {
				return src
			}
		}
		trimmed := strings.TrimRight(names, " \t\r\n")
		sep := ", "
		if strings.Contains(names, "\n") {
			sep = "," + nl + lineIndent(src, m[2]+strings.LastIndex(names, "\n")+1)
		}
		trimmed = strings.TrimRight(trimmed, ",")
		return src[:m[2]] + trimmed + sep + "loadEnv" + names[len(strings.TrimRight(names, " \t\r\n")):] + src[m[3]:]
	}
	line := "import { loadEnv } from 'vite';"
	if all := importLineRe.FindAllStringIndex(src, -1); len(all) > 0 {
		end := all[len(all)-1][1]
		return src[:end] + nl + line + src[end:]
	}
	return line + nl + src
}

func newline(src string) string {
	if strings.Contains(src, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// lineIndent returns the leading whitespace of the line containing pos.
func lineIndent(src string, pos int) string {
	start := strings.LastIndex(src[:pos], "\n") + 1
	end := start
	for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
		end++
	}
	return src[start:end]
}

// bodyIndent is the indentation of the first non-blank line in rest, or def.
func bodyIndent(rest, def string) string {
	for _, line := range strings.Split(rest, "\n")[1:] {
		t := strings.TrimRight(line, "\r")
		if strings.TrimSpace(t) == "" {
			continue
		}
		ind := t[:len(t)-len(strings.TrimLeft(t, " \t"))]
		if strings.HasPrefix(strings.TrimSpace(t), "}") {
			return def
		}
		return ind
	}
	return def
}
