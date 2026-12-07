package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jnariai/lazysail/internal/laravel"
	"github.com/jnariai/lazysail/internal/sail"
	"github.com/jnariai/lazysail/internal/state"
)

const outputCap = 1000

// output keeps the last lines of a project's lifecycle commands.
type output struct {
	lines []string
}

func (o *output) add(lines ...string) {
	o.lines = append(o.lines, lines...)
	if over := len(o.lines) - outputCap; over > 0 {
		o.lines = append([]string(nil), o.lines[over:]...)
	}
}

// job is a running lifecycle command (up, down, restart) for one project.
// Its goroutine streams merged stdout/stderr into lines and closes it when
// done; err is set before the close.
type job struct {
	dir   string
	label string
	lines chan string
	err   error

	mu  sync.Mutex
	cmd *exec.Cmd
}

func (j *job) interrupt() {
	j.mu.Lock()
	defer j.mu.Unlock()
	sail.Interrupt(j.cmd)
}

type jobOutputMsg struct {
	dir   string
	lines []string
}

type jobDoneMsg struct {
	dir   string
	label string
	err   error
}

// startJob runs each step (sail arguments) in order, stopping at the first
// failure. With devAfter, npm run dev is started once the steps succeed.
func startJob(ctx context.Context, p *laravel.Project, label string, devAfter bool, steps ...[]string) *job {
	j := &job{dir: p.Dir, label: label, lines: make(chan string, 512)}
	go func() {
		defer close(j.lines)
		for _, args := range steps {
			j.lines <- "$ sail " + strings.Join(args, " ")
			if err := j.run(args); err != nil {
				j.err = err
				return
			}
		}
		if devAfter && sail.HasDevScript(p.Dir) {
			id := ""
			if runs, err := sail.Observe(ctx); err == nil {
				if s, ok := runs[filepath.Clean(p.Dir)].Service(sail.AppService(p.Env)); ok && s.Running() {
					id = s.ContainerID
				}
			}
			if err := sail.DevStart(ctx, p.Dir, id); err != nil {
				j.lines <- "npm run dev did not start: " + err.Error()
			} else {
				j.lines <- "→ npm run dev started again in the background"
			}
		}
	}()
	return j
}

func (j *job) run(args []string) error {
	cmd := sail.Command(j.dir, args...)
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	j.mu.Lock()
	err := cmd.Start()
	j.cmd = cmd
	j.mu.Unlock()
	if err != nil {
		pw.Close()
		return err
	}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			j.lines <- sc.Text()
		}
		io.Copy(io.Discard, pr)
		close(done)
	}()
	err = cmd.Wait()
	pw.Close()
	<-done
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("sail %s exited with status %d", strings.Join(args, " "), exit.ExitCode())
	}
	return err
}

// wait delivers the job's next batch of lines, or its end.
func (j *job) wait() tea.Cmd {
	return func() tea.Msg {
		line, ok := <-j.lines
		if !ok {
			return jobDoneMsg{dir: j.dir, label: j.label, err: j.err}
		}
		batch := []string{line}
		for len(batch) < 200 {
			select {
			case l, ok := <-j.lines:
				if !ok {
					return jobOutputMsg{dir: j.dir, lines: batch}
				}
				batch = append(batch, l)
			default:
				return jobOutputMsg{dir: j.dir, lines: batch}
			}
		}
		return jobOutputMsg{dir: j.dir, lines: batch}
	}
}

func devWanted(dir string) bool {
	st, err := state.Load()
	if err != nil {
		return false
	}
	s, ok := st.ByDir(dir)
	return ok && s.DevWanted
}

// history keeps the last commands typed in the `:` prompt, per project.
const historyCap = 20

func historyPath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "lazysail", "history.json")
}

func loadHistory() map[string][]string {
	h := map[string][]string{}
	if raw, err := os.ReadFile(historyPath()); err == nil {
		_ = json.Unmarshal(raw, &h)
	}
	return h
}

func saveHistory(h map[string][]string) {
	path := historyPath()
	if path == "" {
		return
	}
	raw, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, append(raw, '\n'), 0o644)
}

func pushHistory(h map[string][]string, dir, line string) {
	list := h[dir]
	out := []string{line}
	for _, l := range list {
		if l != line {
			out = append(out, l)
		}
	}
	if len(out) > historyCap {
		out = out[:historyCap]
	}
	h[dir] = out
}
