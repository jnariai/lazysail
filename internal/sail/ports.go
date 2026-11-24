package sail

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const MaxSlot = 99

// Ports the proxy owns, never handed to a project.
var reserved = map[int]bool{80: true, 443: true, 2019: true}

// Bases for variables whose compose default is the port the proxy needs.
var fixedBase = map[string]int{"APP_PORT": 8000, "VITE_PORT": 5173}

// Source says where an allocated value came from.
type Source string

const (
	Kept     Source = "kept"
	FromSlot Source = "slot"
)

type Allocation struct {
	Slot   int
	Ports  map[string]int
	Source map[string]Source
}

// Names returns the allocated variables, sorted.
func (a Allocation) Names() []string {
	out := make([]string, 0, len(a.Ports))
	for k := range a.Ports {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// AllocRequest is everything Allocate needs; Listening is injected so tests
// don't touch the network.
type AllocRequest struct {
	Compose     Compose
	Env         map[string]string
	CurrentSlot int            // 0 if the project has none yet
	OtherPorts  map[int]string // port → owning project, other managed projects
	OtherSlots  map[int]bool
	Listening   func(port int) bool
}

// Vars returns the managed variables with their bases: APP_PORT and
// VITE_PORT always, plus every FORWARD_*_PORT in the compose file.
func Vars(c Compose) map[string]int {
	out := map[string]int{"APP_PORT": fixedBase["APP_PORT"], "VITE_PORT": fixedBase["VITE_PORT"]}
	for _, v := range c.PortVars {
		if _, fixed := fixedBase[v.Name]; fixed {
			continue
		}
		out[v.Name] = v.Default
	}
	return out
}

// Allocate keeps explicit .env values that are unique and not reserved, and
// gives every other variable base+slot, using the lowest slot (the current
// one first) whose values collide with nothing.
func Allocate(r AllocRequest) (Allocation, error) {
	vars := Vars(r.Compose)
	names := make([]string, 0, len(vars))
	for k := range vars {
		names = append(names, k)
	}
	sort.Strings(names)

	kept := map[string]int{}
	keptVals := map[int]bool{}
	for _, name := range names {
		v, ok := explicitPort(r.Env, name)
		if !ok || reserved[v] || keptVals[v] {
			continue
		}
		if _, taken := r.OtherPorts[v]; taken {
			continue
		}
		kept[name], keptVals[v] = v, true
	}

	own := map[int]bool{} // values in .env now: busy because this project runs
	for _, name := range names {
		if v, ok := explicitPort(r.Env, name); ok {
			own[v] = true
		}
	}

	try := func(slot int) (Allocation, bool) {
		a := Allocation{Slot: slot, Ports: map[string]int{}, Source: map[string]Source{}}
		used := map[int]bool{}
		for v := range keptVals {
			used[v] = true
		}
		for _, name := range names {
			if v, ok := kept[name]; ok {
				a.Ports[name], a.Source[name] = v, Kept
				continue
			}
			v := vars[name] + slot
			if reserved[v] || used[v] || v > 65535 {
				return a, false
			}
			if _, taken := r.OtherPorts[v]; taken {
				return a, false
			}
			if !own[v] && r.Listening != nil && r.Listening(v) {
				return a, false
			}
			used[v] = true
			a.Ports[name], a.Source[name] = v, FromSlot
		}
		return a, true
	}

	if r.CurrentSlot > 0 && !r.OtherSlots[r.CurrentSlot] {
		if a, ok := try(r.CurrentSlot); ok {
			return a, nil
		}
	}
	for slot := 1; slot <= MaxSlot; slot++ {
		if r.OtherSlots[slot] || slot == r.CurrentSlot {
			continue
		}
		if a, ok := try(slot); ok {
			return a, nil
		}
	}
	return Allocation{}, fmt.Errorf("no free port slot between 1 and %d", MaxSlot)
}

func explicitPort(env map[string]string, name string) (int, bool) {
	s, ok := env[name]
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 || n > 65535 {
		return 0, false
	}
	return n, true
}

// WebService is a Sail service with a browser UI that gets a subdomain.
type WebService struct {
	Service string
	Var     string
}

var WebServices = []WebService{
	{"mailpit", "FORWARD_MAILPIT_DASHBOARD_PORT"},
	{"meilisearch", "FORWARD_MEILISEARCH_PORT"},
	{"minio", "FORWARD_MINIO_CONSOLE_PORT"},
	{"typesense", "FORWARD_TYPESENSE_PORT"},
	{"soketi", "FORWARD_SOKETI_METRICS_SERVER_PORT"},
}

// ServicePorts maps each web service in the compose file to its allocated
// port. Services whose port variable isn't published are reported.
func ServicePorts(c Compose, ports map[string]int) (map[string]int, []string) {
	out := map[string]int{}
	var warnings []string
	for _, ws := range WebServices {
		if !c.HasService(ws.Service) {
			continue
		}
		p, ok := ports[ws.Var]
		if !ok {
			warnings = append(warnings, fmt.Sprintf("%s has no ${%s} port in the compose file, so it gets no subdomain", ws.Service, ws.Var))
			continue
		}
		out[ws.Service] = p
	}
	return out, warnings
}
