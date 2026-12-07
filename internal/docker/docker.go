package docker

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

func run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func ServerVersion(ctx context.Context) (string, error) {
	return run(ctx, "version", "--format", "{{.Server.Version}}")
}

func ComposeVersion(ctx context.Context) (string, error) {
	return run(ctx, "compose", "version", "--short")
}

func ContainerState(ctx context.Context, name string) (exists, running bool, err error) {
	out, err := run(ctx, "inspect", "--type", "container", "--format", "{{.State.Running}}", name)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no such") {
			return false, false, nil
		}
		return false, false, err
	}
	return true, out == "true", nil
}

func ReadFile(ctx context.Context, container, path string) ([]byte, error) {
	out, err := run(ctx, "exec", container, "cat", path)
	return []byte(out), err
}

func Compose(ctx context.Context, file string, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"compose", "-f", file}, args...)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func Exec(ctx context.Context, container string, args ...string) error {
	_, err := run(ctx, append([]string{"exec", container}, args...)...)
	return err
}

func Restart(ctx context.Context, container string) error {
	_, err := run(ctx, "restart", container)
	return err
}

// VolumeExists reports whether a named volume exists.
func VolumeExists(ctx context.Context, name string) bool {
	_, err := run(ctx, "volume", "inspect", name)
	return err == nil
}

// VolumeCreate creates a named volume with labels (key=value).
func VolumeCreate(ctx context.Context, name string, labels ...string) error {
	args := []string{"volume", "create"}
	for _, l := range labels {
		args = append(args, "--label", l)
	}
	_, err := run(ctx, append(args, name)...)
	return err
}

// VolumeRemove removes volumes, ignoring ones that don't exist.
func VolumeRemove(ctx context.Context, names ...string) error {
	for _, n := range names {
		if !VolumeExists(ctx, n) {
			continue
		}
		if _, err := run(ctx, "volume", "rm", n); err != nil {
			return err
		}
	}
	return nil
}

// RemoveContainer force-removes a container if it exists.
func RemoveContainer(ctx context.Context, name string) error {
	exists, _, err := ContainerState(ctx, name)
	if err != nil || !exists {
		return err
	}
	_, err = run(ctx, "rm", "-f", name)
	return err
}

// RunOnce runs a throwaway container and returns its output.
func RunOnce(ctx context.Context, args ...string) (string, error) {
	return run(ctx, append([]string{"run", "--rm"}, args...)...)
}
