package sites

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jnariai/lazysail/internal/laravel"
	"github.com/jnariai/lazysail/internal/names"
	"github.com/jnariai/lazysail/internal/platform"
	"github.com/jnariai/lazysail/internal/proxy"
	"github.com/jnariai/lazysail/internal/reconcile"
	"github.com/jnariai/lazysail/internal/sail"
	"github.com/jnariai/lazysail/internal/state"
)

type AddPlan struct {
	Project  *laravel.Project
	Site     state.Site
	Warnings []string
	Next     *state.State

	// Sail projects only: the project edits that come with the domain.
	Allocation   *sail.Allocation
	Changes      []FileChange
	Manual       []Step   // what could not be patched, still to do by hand
	Dirty        []string // files to edit that have uncommitted git changes
	PortsChanged bool     // running containers need a restart to pick them up
}

func PlanAdd(st *state.State, dir string) (*AddPlan, error) {
	p, err := laravel.Inspect(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	if !p.Supported() {
		v := p.Version
		if v == "" {
			v = "unknown (run composer install)"
		}
		return nil, fmt.Errorf("%s uses Laravel %s; lazysail needs Laravel %d+", p.Name(), v, laravel.MinMajor)
	}
	if p.EnvErr != nil {
		return nil, fmt.Errorf("read %s/.env: %w", dir, p.EnvErr)
	}
	label, err := names.Normalize(p.Name())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p.Name(), err)
	}

	site := state.Site{Label: label, Dir: dir, AppPort: p.AppPort, VitePort: p.VitePort, AddedAt: time.Now().UTC()}
	if other, ok := st.ByLabel(label); ok && other.Dir != dir {
		return nil, fmt.Errorf("%s is already used by %s", site.Domain(), other.Dir)
	}
	if prev, ok := st.ByDir(dir); ok {
		site.Slot, site.DevWanted = prev.Slot, prev.DevWanted
		site.Original = prev.Clone().Original
	}

	plan := &AddPlan{Project: p, Site: site}
	if p.Sail {
		if err := planSail(st, p, plan); err != nil {
			return nil, err
		}
	} else {
		warnings, err := checkPorts(st, site)
		if err != nil {
			return nil, err
		}
		plan.Warnings = warnings
	}

	next := st.Clone()
	next.Upsert(plan.Site)
	plan.Next = next
	return plan, nil
}

func PlanRemove(st *state.State, site state.Site) *state.State {
	next := st.Clone()
	next.Remove(site.Label)
	return next
}

func Apply(ctx context.Context, plat platform.Info, prev, next *state.State) error {
	if _, err := proxy.NewClient().Config(ctx); err != nil {
		return fmt.Errorf("proxy is not reachable (%v); run `lazysail proxy up`", err)
	}
	if _, err := reconcile.Apply(ctx, plat, prev, next); err != nil {
		return err
	}
	if err := next.Save(); err != nil {
		return fmt.Errorf("proxy and hosts were updated but saving state failed: %w (run add again)", err)
	}
	return nil
}

func checkPorts(st *state.State, site state.Site) (warnings []string, err error) {
	envPath := filepath.Join(site.Dir, ".env")
	for _, pp := range []struct {
		key  string
		port int
	}{{"APP_PORT", site.AppPort}, {"VITE_PORT", site.VitePort}} {
		if pp.port == 80 || pp.port == 443 {
			return nil, fmt.Errorf("%s is %d, which the proxy needs. Set %s=%d in %s and restart the app (sail down && sail up -d)",
				pp.key, pp.port, pp.key, SuggestPort(st), envPath)
		}
	}
	for _, other := range st.Sites {
		if other.Dir == site.Dir {
			continue
		}
		if other.AppPort == site.AppPort || other.VitePort == site.AppPort {
			return nil, fmt.Errorf("APP_PORT %d is already routed for %s. Set APP_PORT=%d in %s and restart the app",
				site.AppPort, other.Domain(), SuggestPort(st), envPath)
		}
		if other.VitePort == site.VitePort {
			warnings = append(warnings, fmt.Sprintf(
				"VITE_PORT %d is shared with %s: only one of them can run the Vite dev server at a time (set VITE_PORT in %s to avoid this)",
				site.VitePort, other.Domain(), envPath))
		}
	}
	return warnings, nil
}

func SuggestPort(st *state.State) int {
	used := map[int]bool{}
	for _, s := range st.Sites {
		used[s.AppPort], used[s.VitePort] = true, true
	}
	for port := 8080; port < 9000; port++ {
		if !used[port] && !Listening(port) {
			return port
		}
	}
	return 8080
}

func Listening(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// ApplyAdd writes the project edits and then applies the domain. Files
// with uncommitted changes stop it unless force is set.
func ApplyAdd(ctx context.Context, plat platform.Info, st *state.State, plan *AddPlan, force bool) error {
	if len(plan.Dirty) > 0 && !force {
		return fmt.Errorf("%s has uncommitted changes in %s; commit or stash them first, or use --force",
			plan.Project.Name(), strings.Join(plan.Dirty, ", "))
	}
	if _, err := proxy.NewClient().Config(ctx); err != nil {
		return fmt.Errorf("proxy is not reachable (%v); run `lazysail proxy up`", err)
	}
	if err := WriteChanges(plan.Changes); err != nil {
		return err
	}
	if err := Apply(ctx, plat, st, plan.Next); err != nil {
		if len(plan.Changes) > 0 {
			return fmt.Errorf("project files were updated, but: %w (run add again)", err)
		}
		return err
	}
	return nil
}

// RemovePlan is the state without the site plus the .env restore.
type RemovePlan struct {
	Site    state.Site
	Next    *state.State
	Changes []FileChange
}

func PlanRemoveFull(st *state.State, site state.Site) (*RemovePlan, error) {
	changes, err := RestoreChanges(site)
	if err != nil {
		return nil, err
	}
	return &RemovePlan{Site: site, Next: PlanRemove(st, site), Changes: changes}, nil
}

// ApplyRemove removes the domain first, then restores .env.
func ApplyRemove(ctx context.Context, plat platform.Info, st *state.State, plan *RemovePlan) error {
	if err := Apply(ctx, plat, st, plan.Next); err != nil {
		return err
	}
	if err := WriteChanges(plan.Changes); err != nil {
		return fmt.Errorf("domain removed, but restoring .env failed: %w", err)
	}
	return nil
}
