package envfile

import (
	"sort"
	"strings"
)

// AppendComment heads the block of keys Update appends to a file.
const AppendComment = "# lazysail"

// Update returns src with every key in set given its new value and every key
// in unset removed. Existing lines keep their position, `export ` prefix and
// quoting; keys that are missing are appended under AppendComment. Line
// endings follow src (LF or CRLF).
func Update(src string, set map[string]string, unset []string) string {
	nl := "\n"
	if strings.Contains(src, "\r\n") {
		nl = "\r\n"
	}
	body := strings.TrimSuffix(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var lines []string
	if body != "" {
		lines = strings.Split(body, "\n")
	}

	drop := map[string]bool{}
	for _, k := range unset {
		drop[k] = true
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(lines)+len(set)+2)
	for _, line := range lines {
		key, export, oldVal, ok := splitLine(line)
		if !ok {
			out = append(out, line)
			continue
		}
		if drop[key] {
			continue
		}
		val, want := set[key]
		if !want {
			out = append(out, line)
			continue
		}
		seen[key] = true
		prefix := ""
		if export {
			prefix = "export "
		}
		out = append(out, prefix+key+"="+quote(val, oldVal))
	}

	var missing []string
	for k := range set {
		if !seen[k] {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		hasComment := false
		for _, l := range out {
			if strings.TrimSpace(l) == AppendComment {
				hasComment = true
				break
			}
		}
		if !hasComment {
			if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
				out = append(out, "")
			}
			out = append(out, AppendComment)
		}
		for _, k := range missing {
			out = append(out, k+"="+quote(set[k], ""))
		}
	}
	// Drop a lazysail comment that no longer heads anything.
	if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) == AppendComment {
		out = out[:n-1]
		for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
			out = out[:len(out)-1]
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, nl) + nl
}

// splitLine parses KEY=value lines; comments and blanks report ok=false.
func splitLine(line string) (key string, export bool, rawVal string, ok bool) {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, "#") {
		return "", false, "", false
	}
	if strings.HasPrefix(t, "export ") {
		export = true
		t = strings.TrimSpace(strings.TrimPrefix(t, "export "))
	}
	k, v, found := strings.Cut(t, "=")
	k = strings.TrimSpace(k)
	if !found || k == "" || strings.ContainsAny(k, " \t") {
		return "", false, "", false
	}
	return k, export, strings.TrimSpace(v), true
}

// quote keeps the old quoting style, and quotes values that need it.
func quote(val, old string) string {
	switch {
	case strings.HasPrefix(old, `"`):
		return `"` + strings.ReplaceAll(val, `"`, `\"`) + `"`
	case strings.HasPrefix(old, `'`) && !strings.Contains(val, "'"):
		return "'" + val + "'"
	case val == "" || !strings.ContainsAny(val, " \t#\"'$\\"):
		return val
	default:
		return `"` + strings.ReplaceAll(val, `"`, `\"`) + `"`
	}
}
