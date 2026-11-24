package sites

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/jnariai/lazysail/internal/diff"
	"github.com/jnariai/lazysail/internal/envfile"
	"github.com/jnariai/lazysail/internal/laravel"
	"github.com/jnariai/lazysail/internal/patch"
	"github.com/jnariai/lazysail/internal/sail"
	"github.com/jnariai/lazysail/internal/state"
)

// EnvBackup is where .env is copied before lazysail writes it, relative to
// the project. storage/logs is git-ignored by Laravel (`*`), so the copy and
// its secrets can't be committed by accident, and no file of yours is reused.
const EnvBackup = "storage/logs/lazysail.env.bak"

// FileChange is one project file lazysail will write.
type FileChange struct {
	Dir     string // project directory
	Rel     string // path relative to Dir
	Old     string
	New     string
	Existed bool
}

func (c FileChange) Path() string { return filepath.Join(c.Dir, c.Rel) }

// Diff is the unified diff of the change. For .env, the values on unchanged
// context lines are masked: they are often secrets, and only the lines
// lazysail writes need to be read.
func (c FileChange) Diff() string {
	d := diff.Unified(c.Rel, c.Old, c.New)
	if filepath.Base(c.Rel) != ".env" {
		return d
	}
	lines := strings.Split(d, "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, " ") {
			continue
		}
		if k, v, ok := strings.Cut(l[1:], "="); ok && strings.TrimSpace(v) != "" && !strings.HasPrefix(strings.TrimSpace(k), "#") {
			lines[i] = " " + k + "=…"
		}
	}
	return strings.Join(lines, "\n")
}

// Diffs joins the diffs of all changes.
func Diffs(changes []FileChange) string {
	var b strings.Builder
	for _, c := range changes {
		b.WriteString(c.Diff())
	}
	return b.String()
}

// Listening is swapped in tests.
var listening = Listening

// planSail fills the Sail-only parts of an add plan: port slot, .env
// values, service subdomains and the file edits.
func planSail(st *state.State, p *laravel.Project, plan *AddPlan) error {
	site := &plan.Site
	compose, err := sail.ParseCompose(p.ComposeFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", p.ComposeFile, err)
	}

	others, slots := map[int]string{}, map[int]bool{}
	for _, o := range st.Sites {
		if o.Dir == site.Dir {
			continue
		}
		others[o.AppPort], others[o.VitePort] = o.Label, o.Label
		for _, v := range o.Ports {
			others[v] = o.Label
		}
		for _, v := range o.Services {
			others[v] = o.Label
		}
		if o.Slot > 0 {
			slots[o.Slot] = true
		}
	}
	alloc, err := sail.Allocate(sail.AllocRequest{
		Compose: compose, Env: p.Env, CurrentSlot: site.Slot,
		OtherPorts: others, OtherSlots: slots, Listening: listening,
	})
	if err != nil {
		return err
	}
	site.Slot = alloc.Slot
	site.Ports = alloc.Ports
	site.AppPort, site.VitePort = alloc.Ports["APP_PORT"], alloc.Ports["VITE_PORT"]
	plan.Allocation = &alloc

	services, warnings := sail.ServicePorts(compose, alloc.Ports)
	plan.Warnings = append(plan.Warnings, warnings...)
	site.Services = nil
	if len(services) > 0 {
		site.Services = services
	}

	set := map[string]string{
		"APP_URL":      "https://" + site.Domain(),
		"VITE_APP_URL": "https://" + site.ViteDomain(),
	}
	for k, v := range alloc.Ports {
		set[k] = strconv.Itoa(v)
	}
	if site.Original == nil {
		site.Original = map[string]*string{}
	}
	for k := range set {
		if _, recorded := site.Original[k]; recorded {
			continue
		}
		if v, ok := p.Env[k]; ok {
			site.Original[k] = &v
		} else {
			site.Original[k] = nil
		}
	}

	for name, v := range alloc.Ports {
		before, ok := p.Env[name]
		cur, err := strconv.Atoi(strings.TrimSpace(before))
		if !ok || err != nil {
			cur = 80
			if pv, ok := compose.Var(name); ok {
				cur = pv.Default
			}
		}
		if cur != v {
			plan.PortsChanged = true
		}
	}

	newEnv := map[string]string{}
	for k, v := range p.Env {
		newEnv[k] = v
	}
	for k, v := range set {
		newEnv[k] = v
	}

	// .env
	if c, err := change(p.Dir, ".env", func(old string) (string, error) {
		return envfile.Update(old, set, nil), nil
	}); err != nil {
		return err
	} else if c != nil {
		plan.Changes = append(plan.Changes, *c)
	}

	// bootstrap/app.php
	if c, err := change(p.Dir, filepath.Join("bootstrap", "app.php"), patch.TrustProxies); err == nil && c != nil {
		plan.Changes = append(plan.Changes, *c)
	}

	// vite.config.*
	if cfg := viteConfig(p.Dir); cfg != "" {
		if !viteConfigured(cfg, newEnv, *site) {
			if c, err := change(p.Dir, filepath.Base(cfg), patch.ViteServer); err == nil && c != nil {
				plan.Changes = append(plan.Changes, *c)
			}
		}
	}

	// Whatever could not be patched stays a manual step.
	virtual := *p
	virtual.Env = newEnv
	changed := map[string]bool{}
	for _, c := range plan.Changes {
		changed[c.Rel] = true
	}
	for _, s := range NextSteps(&virtual, *site) {
		rel := strings.TrimSpace(strings.SplitN(s.Title, ",", 2)[0])
		if !changed[rel] {
			plan.Manual = append(plan.Manual, s)
		}
	}

	var rels []string
	for _, c := range plan.Changes {
		rels = append(rels, c.Rel)
	}
	plan.Dirty = gitDirty(p.Dir, rels)
	return nil
}

// change reads dir/rel, applies fn and returns the change, or nil when the
// content stays the same. fn errors are returned as is (patch.ErrAlready…).
func change(dir, rel string, fn func(string) (string, error)) (*FileChange, error) {
	raw, err := os.ReadFile(filepath.Join(dir, rel))
	existed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if !existed && rel != ".env" {
		return nil, os.ErrNotExist
	}
	updated, err := fn(string(raw))
	if err != nil {
		return nil, err
	}
	if updated == string(raw) {
		return nil, nil
	}
	return &FileChange{Dir: dir, Rel: rel, Old: string(raw), New: updated, Existed: existed}, nil
}

// gitDirty lists the files among rels with uncommitted changes. Projects
// that aren't git repositories, and ignored files like .env, report none.
func gitDirty(dir string, rels []string) []string {
	if len(rels) == 0 {
		return nil
	}
	args := append([]string{"-C", dir, "status", "--porcelain", "--"}, rels...)
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return nil
	}
	var dirty []string
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if len(line) > 3 {
			dirty = append(dirty, strings.TrimSpace(line[3:]))
		}
	}
	sort.Strings(dirty)
	return dirty
}

// WriteChanges writes each change atomically, after checking that the file
// still has the content the plan was made from. .env is backed up first.
func WriteChanges(changes []FileChange) error {
	for _, c := range changes {
		raw, err := os.ReadFile(c.Path())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if string(raw) != c.Old {
			return fmt.Errorf("%s changed since the plan was made; run the command again", c.Path())
		}
	}
	for _, c := range changes {
		if c.Rel == ".env" && c.Existed {
			_ = os.MkdirAll(filepath.Dir(filepath.Join(c.Dir, EnvBackup)), 0o755)
			if err := writeAtomic(filepath.Join(c.Dir, EnvBackup), c.Old, 0o600); err != nil {
				return fmt.Errorf("back up .env: %w", err)
			}
		}
		mode := os.FileMode(0o644)
		if fi, err := os.Stat(c.Path()); err == nil {
			mode = fi.Mode().Perm()
		}
		if err := writeAtomic(c.Path(), c.New, mode); err != nil {
			return fmt.Errorf("write %s: %w", c.Path(), err)
		}
	}
	return nil
}

func writeAtomic(path, content string, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".lazysail-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// RestoreChanges puts back the .env values lazysail replaced, for keys
// that still hold the value lazysail wrote. Code edits stay.
func RestoreChanges(site state.Site) ([]FileChange, error) {
	if len(site.Original) == 0 {
		return nil, nil
	}
	ours := map[string]string{
		"APP_URL":      "https://" + site.Domain(),
		"VITE_APP_URL": "https://" + site.ViteDomain(),
	}
	for k, v := range site.Ports {
		ours[k] = strconv.Itoa(v)
	}
	c, err := change(site.Dir, ".env", func(old string) (string, error) {
		env, err := envfile.Parse(strings.NewReader(old))
		if err != nil {
			return old, err
		}
		set := map[string]string{}
		var unset []string
		for k, orig := range site.Original {
			if cur, ok := env[k]; !ok || cur != ours[k] {
				continue // changed by hand since; leave it
			}
			if orig == nil {
				unset = append(unset, k)
			} else {
				set[k] = *orig
			}
		}
		return envfile.Update(old, set, unset), nil
	})
	if err != nil || c == nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return nil, err
	}
	return []FileChange{*c}, nil
}
