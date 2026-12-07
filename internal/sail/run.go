package sail

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// Service is one compose container as Docker reports it.
type Service struct {
	Name        string
	ContainerID string
	State       string // running, exited, created, restarting…
	Health      string // healthy, unhealthy, starting or ""
	Ports       []int  // published host ports
}

func (s Service) Running() bool { return s.State == "running" }

// Run is the observed state of one compose project.
type Run struct {
	Services []Service
}

type Status int

const (
	Stopped Status = iota
	Partial
	Running
)

func (r *Run) Status() Status {
	if r == nil || len(r.Services) == 0 {
		return Stopped
	}
	up := 0
	for _, s := range r.Services {
		if s.Running() {
			up++
		}
	}
	switch {
	case up == 0:
		return Stopped
	case up == len(r.Services):
		return Running
	default:
		return Partial
	}
}

func (r *Run) Service(name string) (Service, bool) {
	if r == nil {
		return Service{}, false
	}
	for _, s := range r.Services {
		if s.Name == name {
			return s, true
		}
	}
	return Service{}, false
}

// RestartNeeded lists port variables whose .env value isn't published by
// their running service, i.e. containers created before the last change.
func (r *Run) RestartNeeded(c Compose, ports map[string]int) []string {
	var out []string
	for _, v := range c.PortVars {
		want, ok := ports[v.Name]
		if !ok {
			continue
		}
		s, ok := r.Service(v.Service)
		if !ok || !s.Running() {
			continue
		}
		found := false
		for _, p := range s.Ports {
			if p == want {
				found = true
				break
			}
		}
		if !found {
			out = append(out, v.Name)
		}
	}
	return out
}

const psFormat = `{{.ID}}	{{.State}}	{{.Status}}	{{.Label "com.docker.compose.project.working_dir"}}	{{.Label "com.docker.compose.service"}}	{{.Ports}}`

// Observe lists every compose container once and groups them by project
// directory.
func Observe(ctx context.Context) (map[string]*Run, error) {
	cmd := exec.CommandContext(ctx, "docker", "ps", "-a", "--filter", "label=com.docker.compose.project", "--format", psFormat)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return ParsePS(stdout.String()), nil
}

var hostPortRe = regexp.MustCompile(`:(\d+)->`)

// ParsePS parses `docker ps` output in psFormat.
func ParsePS(out string) map[string]*Run {
	runs := map[string]*Run{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 6 || f[3] == "" {
			continue
		}
		s := Service{ContainerID: f[0], State: f[1], Name: f[4]}
		switch {
		case strings.Contains(f[2], "(healthy)"):
			s.Health = "healthy"
		case strings.Contains(f[2], "(unhealthy)"):
			s.Health = "unhealthy"
		case strings.Contains(f[2], "(health: starting)"):
			s.Health = "starting"
		}
		seen := map[int]bool{}
		for _, m := range hostPortRe.FindAllStringSubmatch(f[5], -1) {
			if p, err := strconv.Atoi(m[1]); err == nil && !seen[p] {
				seen[p] = true
				s.Ports = append(s.Ports, p)
			}
		}
		sort.Ints(s.Ports)
		dir := filepath.Clean(f[3])
		if runs[dir] == nil {
			runs[dir] = &Run{}
		}
		runs[dir].Services = append(runs[dir].Services, s)
	}
	for _, r := range runs {
		sort.Slice(r.Services, func(i, j int) bool { return r.Services[i].Name < r.Services[j].Name })
	}
	return runs
}

// Bin is the project's Sail script.
func Bin(dir string) string { return filepath.Join(dir, "vendor", "bin", "sail") }

// Command builds `vendor/bin/sail <args>` in dir, in its own process group so
// an interrupt reaches docker compose too.
func Command(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command(Bin(dir), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "COMPOSE_PROGRESS=plain", "COMPOSE_ANSI=never")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// Interrupt sends SIGINT to the command's whole process group.
func Interrupt(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
}

// Shell builds an interactive `vendor/bin/sail <line>` for the terminal.
// line is what the user typed (a leading "sail " is dropped) and is passed
// to sh so quoting works as in a shell.
func Shell(dir, line string) *exec.Cmd {
	line = strings.TrimSpace(line)
	line = strings.TrimSpace(strings.TrimPrefix(line, "sail "))
	script := `"$0" ` + line + `; status=$?; printf '\nPress Enter to return to lazysail…'; read _; exit $status`
	cmd := exec.Command("sh", "-c", script, Bin(dir))
	cmd.Dir = dir
	return cmd
}
