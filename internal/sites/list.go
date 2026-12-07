package sites

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jnariai/lazysail/internal/laravel"
	"github.com/jnariai/lazysail/internal/platform"
	"github.com/jnariai/lazysail/internal/reconcile"
	"github.com/jnariai/lazysail/internal/sail"
	"github.com/jnariai/lazysail/internal/state"
)

type Kind int

const (
	Managed Kind = iota
	Available
	Unsupported
)

type Entry struct {
	Name    string
	Kind    Kind
	Dir     string
	AppPort int
	AppUp   bool
	Project *laravel.Project

	Site   *state.Site
	Status *reconcile.SiteStatus

	Plan    *AddPlan
	PlanErr error
	Reason  string

	// Sail projects only.
	Run           *sail.Run // nil when no containers exist
	Compose       *sail.Compose
	Dev           bool     // background npm run dev is alive
	RestartNeeded []string // port variables the running containers don't publish yet
}

func (e Entry) Sail() bool { return e.Project != nil && e.Project.Sail }

// AppContainer is the running app container's ID, or "".
func (e Entry) AppContainer() string {
	if e.Project == nil {
		return ""
	}
	if s, ok := e.Run.Service(sail.AppService(e.Project.Env)); ok && s.Running() {
		return s.ContainerID
	}
	return ""
}

func (e Entry) Domain() string {
	switch {
	case e.Site != nil:
		return e.Site.Domain()
	case e.Plan != nil:
		return e.Plan.Site.Domain()
	}
	return ""
}

func (e Entry) StatusText() string {
	switch e.Kind {
	case Managed:
		if e.Status.OK() {
			return "✓ active"
		}
		return "! " + strings.Join(e.Status.Problems, ", ")
	case Available:
		if e.PlanErr != nil {
			return "available (needs changes)"
		}
		return "available"
	default:
		return e.Reason
	}
}

type Snapshot struct {
	Root      string
	Entries   []Entry
	ProxyErr  error
	ScanErr   error
	DockerErr error // docker ps failed: run states are unknown
	State     *state.State
}

func Collect(ctx context.Context, plat platform.Info, st *state.State) Snapshot {
	snap := Snapshot{Root: st.Root(), State: st}
	projects, err := laravel.Discover(st.Root())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		snap.ScanErr = err
	}
	obs := reconcile.Observe(ctx, plat)
	snap.ProxyErr = obs.ProxyErr

	managed := map[string]bool{}
	for i := range st.Sites {
		site := st.Sites[i]
		managed[site.Dir] = true
		status := reconcile.Check(site, obs)
		snap.Entries = append(snap.Entries, Entry{
			Name: site.Label, Kind: Managed, Dir: site.Dir,
			AppPort: site.AppPort, AppUp: status.AppUp, Project: status.Project,
			Site: &site, Status: &status,
		})
	}
	for _, p := range projects {
		if managed[p.Dir] {
			continue
		}
		e := Entry{Name: p.Name(), Dir: p.Dir, AppPort: p.AppPort, AppUp: Listening(p.AppPort), Project: p}
		switch {
		case p.Supported():
			e.Kind = Available
			e.Plan, e.PlanErr = PlanAdd(st, p.Dir)
		case p.Major == 0:
			e.Kind, e.Reason = Unsupported, "unsupported (version unknown)"
		default:
			e.Kind, e.Reason = Unsupported, fmt.Sprintf("unsupported (Laravel %d)", p.Major)
		}
		snap.Entries = append(snap.Entries, e)
	}
	snap.observeSail(ctx)
	sort.SliceStable(snap.Entries, func(i, j int) bool { return snap.Entries[i].Name < snap.Entries[j].Name })
	return snap
}

// observeSail adds run state to Sail entries with one `docker ps`, and checks
// the dev process only for projects whose app container runs.
func (snap *Snapshot) observeSail(ctx context.Context) {
	var runs map[string]*sail.Run
	haveSail := false
	for _, e := range snap.Entries {
		haveSail = haveSail || e.Sail()
	}
	if !haveSail {
		return
	}
	runs, snap.DockerErr = sail.Observe(ctx)
	for i := range snap.Entries {
		e := &snap.Entries[i]
		if !e.Sail() {
			continue
		}
		if c, err := sail.ParseCompose(e.Project.ComposeFile); err == nil {
			e.Compose = &c
		}
		e.Run = runs[filepath.Clean(e.Dir)]
		if id := e.AppContainer(); id != "" {
			e.Dev = sail.DevRunning(ctx, e.Dir, id)
		}
		if e.Compose != nil && e.Site != nil && len(e.Site.Ports) > 0 {
			e.RestartNeeded = e.Run.RestartNeeded(*e.Compose, e.Site.Ports)
		}
	}
}
