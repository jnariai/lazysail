// Package sail detects Laravel Sail projects and drives their containers.
package sail

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DefaultAppService is Sail's app container when APP_SERVICE is unset.
const DefaultAppService = "laravel.test"

var composeNames = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

// ComposeFile returns the compose file Sail would use in dir, or "".
func ComposeFile(dir string) string {
	for _, n := range composeNames {
		p := filepath.Join(dir, n)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// Detect reports whether dir is a Sail project: laravel/sail required in
// composer.json, vendor/bin/sail installed and a compose file present.
func Detect(dir string) (composeFile string, ok bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "composer.json"))
	if err != nil {
		return "", false
	}
	var c struct {
		Require    map[string]string `json:"require"`
		RequireDev map[string]string `json:"require-dev"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return "", false
	}
	_, a := c.Require["laravel/sail"]
	_, b := c.RequireDev["laravel/sail"]
	if !a && !b {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(dir, "vendor", "bin", "sail")); err != nil {
		return "", false
	}
	f := ComposeFile(dir)
	return f, f != ""
}

// PortVar is a `${NAME:-default}` reference in a compose file's ports.
type PortVar struct {
	Name    string
	Default int
	Service string
}

// Compose is what lazysail needs from a compose file.
type Compose struct {
	Services []string
	PortVars []PortVar // sorted by name, one per variable
}

func (c Compose) HasService(name string) bool {
	for _, s := range c.Services {
		if s == name {
			return true
		}
	}
	return false
}

func (c Compose) Var(name string) (PortVar, bool) {
	for _, v := range c.PortVars {
		if v.Name == name {
			return v, true
		}
	}
	return PortVar{}, false
}

var portVarRe = regexp.MustCompile(`\$\{((?:APP|VITE|FORWARD_[A-Z0-9_]+)_PORT):-(\d+)\}`)

// ParseCompose reads services and managed port variables without a YAML
// dependency: services are the keys one level under `services:`, and
// variables are taken from lines in a `ports:` list of a service. Only the
// host side of a mapping counts (`${VITE_PORT:-5173}:${VITE_PORT:-5173}`
// yields one VITE_PORT).
func ParseCompose(path string) (Compose, error) {
	f, err := os.Open(path)
	if err != nil {
		return Compose{}, err
	}
	defer f.Close()

	var c Compose
	vars := map[string]PortVar{}
	inServices, serviceIndent, current := false, -1, ""
	inPorts, portsIndent := false, 0

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		raw := strings.TrimRight(sc.Text(), " \t\r")
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))

		if indent == 0 {
			inServices = trimmed == "services:"
			serviceIndent, current, inPorts = -1, "", false
			continue
		}
		if !inServices {
			continue
		}
		if serviceIndent < 0 {
			serviceIndent = indent
		}
		if indent == serviceIndent && strings.HasSuffix(trimmed, ":") {
			current = strings.Trim(strings.TrimSuffix(trimmed, ":"), `'"`)
			c.Services = append(c.Services, current)
			inPorts = false
			continue
		}
		if current == "" {
			continue
		}
		if inPorts && indent <= portsIndent {
			inPorts = false
		}
		if !inPorts && trimmed == "ports:" {
			inPorts, portsIndent = true, indent
			continue
		}
		if !inPorts {
			continue
		}
		// Long syntax (`published: '${X:-1}'`) or short (`- '${X:-1}:80'`).
		if strings.HasPrefix(trimmed, "target:") || strings.HasPrefix(trimmed, "protocol:") {
			continue
		}
		m := portVarRe.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		def, _ := strconv.Atoi(m[2])
		if _, dup := vars[m[1]]; !dup {
			vars[m[1]] = PortVar{Name: m[1], Default: def, Service: current}
		}
	}
	if err := sc.Err(); err != nil {
		return Compose{}, err
	}
	for _, v := range vars {
		c.PortVars = append(c.PortVars, v)
	}
	sort.Slice(c.PortVars, func(i, j int) bool { return c.PortVars[i].Name < c.PortVars[j].Name })
	return c, nil
}

// AppService is the compose service Sail execs into.
func AppService(env map[string]string) string {
	if s := strings.TrimSpace(env["APP_SERVICE"]); s != "" {
		return s
	}
	return DefaultAppService
}

// HasDevScript reports whether package.json defines scripts.dev.
func HasDevScript(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var p struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return false
	}
	_, ok := p.Scripts["dev"]
	return ok
}
