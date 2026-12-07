package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jnariai/lazysail/internal/laravel"
	"github.com/jnariai/lazysail/internal/names"
	"github.com/jnariai/lazysail/internal/platform"
	"github.com/jnariai/lazysail/internal/sail"
	"github.com/jnariai/lazysail/internal/sites"
	"github.com/jnariai/lazysail/internal/state"
)

// confirm asks a yes/no question on the terminal; without one it says no.
func confirm(question string) bool {
	if !isTerminal(os.Stdin) {
		return false
	}
	fmt.Printf("%s [y/N] ", question)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

// resolveProject finds a Sail project by label, directory name or path;
// with no argument it is the current directory.
func resolveProject(st *state.State, pos []string) (*laravel.Project, error) {
	var dir string
	if len(pos) == 1 {
		if s, ok := st.ByLabel(strings.TrimSuffix(pos[0], "."+names.TLD)); ok {
			dir = s.Dir
		}
	}
	if dir == "" {
		d, err := resolveDir(st, pos)
		if err != nil {
			return nil, err
		}
		dir = d
	}
	p, err := laravel.Inspect(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", tildify(dir), err)
	}
	if !p.Sail {
		return nil, fmt.Errorf("%s is not a Sail project (needs laravel/sail, vendor/bin/sail and a compose file)", p.Name())
	}
	return p, nil
}

// foreground runs `sail <args>` attached to this terminal. It stays in our
// process group so Ctrl+C reaches it directly.
func foreground(ctx context.Context, dir string, args ...string) error {
	// No context: on Ctrl+C the child gets SIGINT from the terminal and exits
	// cleanly instead of being killed.
	cmd := exec.Command(sail.Bin(dir), args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func appContainer(ctx context.Context, p *laravel.Project) string {
	runs, err := sail.Observe(ctx)
	if err != nil {
		return ""
	}
	if s, ok := runs[filepath.Clean(p.Dir)].Service(sail.AppService(p.Env)); ok && s.Running() {
		return s.ContainerID
	}
	return ""
}

// upProject runs `sail up -d` and restarts npm run dev if it was wanted.
func upProject(ctx context.Context, p *laravel.Project) error {
	fmt.Printf("→ sail up -d in %s\n", tildify(p.Dir))
	if err := foreground(ctx, p.Dir, "up", "-d"); err != nil {
		return err
	}
	if st, err := state.Load(); err == nil {
		if site, ok := st.ByDir(p.Dir); ok && site.DevWanted && sail.HasDevScript(p.Dir) {
			if err := sail.DevStart(ctx, p.Dir, appContainer(ctx, p)); err != nil {
				return fmt.Errorf("containers are up, but npm run dev did not start: %w", err)
			}
			fmt.Println("✓ npm run dev started again (logs: lazysail dev logs)")
		}
	}
	return nil
}

func runUp(ctx context.Context, args []string) int {
	opts, pos, err := parseFlags(args)
	if err != nil || len(pos) > 1 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	p, err := resolveProject(st, pos)
	if err != nil {
		return fail("%v", err)
	}
	if _, managed := st.ByDir(p.Dir); !managed {
		label, _ := names.Normalize(p.Name())
		if opts.yes || confirm(fmt.Sprintf("Add https://%s first? This assigns ports and edits files.", names.Domain(label))) {
			if code := addProject(ctx, p.Dir, opts, false); code != 0 {
				return code
			}
			if p, err = laravel.Inspect(p.Dir); err != nil {
				return fail("%v", err)
			}
		}
	}
	if err := upProject(ctx, p); err != nil {
		return fail("%v", err)
	}
	return 0
}

func runDown(ctx context.Context, args []string) int {
	_, pos, err := parseFlags(args)
	if err != nil || len(pos) > 1 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	p, err := resolveProject(st, pos)
	if err != nil {
		return fail("%v", err)
	}
	if err := foreground(ctx, p.Dir, "down"); err != nil {
		return fail("%v", err)
	}
	return 0
}

// restartProject is down + up -d, used after ports change.
func restartProject(ctx context.Context, p *laravel.Project) error {
	if err := foreground(ctx, p.Dir, "down"); err != nil {
		return err
	}
	return upProject(ctx, p)
}

// runSail: `lazysail sail [proj] -- <args>`, or `lazysail sail <args>`
// for the project in the current directory.
func runSail(ctx context.Context, args []string) int {
	var pos, rest []string
	if i := indexOf(args, "--"); i >= 0 {
		pos, rest = args[:i], args[i+1:]
	} else {
		rest = args
	}
	if len(pos) > 1 || len(rest) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	p, err := resolveProject(st, pos)
	if err != nil {
		return fail("%v", err)
	}
	if err := foreground(ctx, p.Dir, rest...); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		return fail("%v", err)
	}
	return 0
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

func runDev(ctx context.Context, args []string) int {
	action := "start"
	var pos []string
	for _, a := range args {
		switch a {
		case "start", "stop", "logs", "status":
			action = a
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) > 1 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	p, err := resolveProject(st, pos)
	if err != nil {
		return fail("%v", err)
	}
	if !sail.HasDevScript(p.Dir) {
		return fail("%s has no \"dev\" script in package.json", p.Name())
	}
	id := appContainer(ctx, p)
	running := sail.DevRunning(ctx, p.Dir, id)
	setWanted := func(wanted bool) {
		if st.SetDevWanted(p.Dir, wanted) {
			_ = st.Save()
		}
	}

	switch action {
	case "status":
		if running {
			fmt.Println("npm run dev is running")
		} else {
			fmt.Println("npm run dev is not running")
		}
	case "start":
		if running {
			fmt.Println("npm run dev is already running")
			return 0
		}
		if err := sail.DevStart(ctx, p.Dir, id); err != nil {
			return fail("%v", err)
		}
		setWanted(true)
		fmt.Printf("✓ npm run dev started in the background (log: %s)\n", tildify(sail.DevLogPath(p.Dir)))
	case "stop":
		if err := sail.DevStop(ctx, p.Dir, id); err != nil {
			return fail("%v", err)
		}
		setWanted(false)
		fmt.Println("✓ npm run dev stopped")
	case "logs":
		return followLog(ctx, sail.DevLogPath(p.Dir))
	}
	return 0
}

// followLog prints the last lines of path, then new lines until Ctrl+C.
func followLog(ctx context.Context, path string) int {
	f, err := os.Open(path)
	if err != nil {
		return fail("no dev log yet (%v); start it with `lazysail dev`", err)
	}
	defer f.Close()
	if lines, err := sail.Tail(path, 50); err == nil {
		fmt.Println(strings.Join(lines, "\n"))
	}
	offset, _ := f.Seek(0, 2)
	buf := make([]byte, 32<<10)
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(300 * time.Millisecond):
		}
		if fi, err := os.Stat(path); err == nil && fi.Size() < offset {
			offset = 0 // truncated by a restart
		}
		n, _ := f.ReadAt(buf, offset)
		if n > 0 {
			os.Stdout.Write(buf[:n])
			offset += int64(n)
		}
	}
}

func runPs(ctx context.Context, args []string) int {
	if len(args) != 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	snap := sites.Collect(ctx, platform.Detect(), st)
	if snap.DockerErr != nil {
		return fail("docker: %v", snap.DockerErr)
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATE\tDEV\tSERVICES")
	n := 0
	for _, e := range snap.Entries {
		if !e.Sail() {
			continue
		}
		n++
		dev := "-"
		if e.Dev {
			dev = "running"
		}
		var svcs []string
		if e.Run != nil {
			for _, s := range e.Run.Services {
				svcs = append(svcs, s.Name+":"+s.State)
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.Name, RunText(e), dev, strings.Join(svcs, " "))
	}
	tw.Flush()
	if n == 0 {
		fmt.Printf("No Sail projects found in %s.\n", tildify(snap.Root))
	}
	return 0
}

// RunText is the one-word run state of a Sail entry.
func RunText(e sites.Entry) string {
	s := map[sail.Status]string{sail.Running: "running", sail.Partial: "partial", sail.Stopped: "stopped"}[e.Run.Status()]
	if len(e.RestartNeeded) > 0 {
		s += " (restart needed)"
	}
	return s
}
