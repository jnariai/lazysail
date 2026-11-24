package sail

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// The dev process writes into storage/logs/, which Laravel git-ignores with
// `*` and which the host reads through the bind mount.
const (
	DevLog = "storage/logs/lazysail-dev.log"
	DevPid = "storage/logs/lazysail-dev.pid"

	containerRoot = "/var/www/html"
	containerUser = "sail"
)

func DevLogPath(dir string) string { return filepath.Join(dir, DevLog) }

func devPid(dir string) (int, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, DevPid))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	return pid, err == nil && pid > 1
}

func dockerExec(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "docker", append([]string{"exec"}, args...)...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return errors.New(msg)
		}
	}
	return err
}

// DevRunning reports whether the pidfile's process is alive in the app
// container. A missing container or pidfile means no.
func DevRunning(ctx context.Context, dir, containerID string) bool {
	pid, ok := devPid(dir)
	if !ok || containerID == "" {
		return false
	}
	return dockerExec(ctx, "-u", containerUser, containerID, "kill", "-0", strconv.Itoa(pid)) == nil
}

// DevStart runs `npm run dev` detached in the app container, in its own
// session so DevStop can end it together with its children.
func DevStart(ctx context.Context, dir, containerID string) error {
	if containerID == "" {
		return errors.New("the app container is not running; start it first (U)")
	}
	script := fmt.Sprintf(`echo $$ > %s; printf -- '--- started %%s ---\n' "$(date)" > %s; exec npm run dev >> %s 2>&1`,
		DevPid, DevLog, DevLog)
	return dockerExec(ctx, "-d", "-u", containerUser, "-w", containerRoot, containerID, "setsid", "sh", "-c", script)
}

// DevStop ends the dev process group and removes the pidfile.
func DevStop(ctx context.Context, dir, containerID string) error {
	pid, ok := devPid(dir)
	if !ok {
		return nil
	}
	var err error
	if containerID != "" {
		err = dockerExec(ctx, "-u", containerUser, containerID, "kill", "-TERM", "--", "-"+strconv.Itoa(pid))
	}
	_ = os.Remove(filepath.Join(dir, DevPid))
	if err != nil && strings.Contains(err.Error(), "No such process") {
		err = nil
	}
	return err
}

// Tail returns up to n last lines of a file.
func Tail(path string, n int) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	const max = 256 << 10
	if len(raw) > max {
		raw = raw[len(raw)-max:]
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, nil
}
