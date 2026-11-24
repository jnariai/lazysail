package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/jnariai/lazysail/internal/hostsfile"
	"github.com/jnariai/lazysail/internal/names"
	"github.com/jnariai/lazysail/internal/proxy"
)

// Version 2 adds slots, managed ports, service subdomains and the dev flag.
// Version 1 files load as is: their sites simply have no slot yet.
const currentVersion = 2

type Site struct {
	Label    string    `json:"label"`
	Dir      string    `json:"dir"`
	AppPort  int       `json:"app_port"`
	VitePort int       `json:"vite_port"`
	AddedAt  time.Time `json:"added_at"`

	// Sail projects only.
	Slot      int                `json:"slot,omitempty"`
	Ports     map[string]int     `json:"ports,omitempty"`    // managed .env variable → value
	Original  map[string]*string `json:"original,omitempty"` // value before lazysail; nil = unset
	Services  map[string]int     `json:"services,omitempty"` // subdomain service → port
	DevWanted bool               `json:"dev_wanted,omitempty"`
}

func (s Site) Domain() string     { return names.Domain(s.Label) }
func (s Site) ViteDomain() string { return names.ViteDomain(s.Label) }

func (s Site) ServiceDomain(service string) string { return names.ServiceDomain(service, s.Label) }

// ServiceNames returns the services with a subdomain, sorted.
func (s Site) ServiceNames() []string {
	out := make([]string, 0, len(s.Services))
	for name := range s.Services {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Hosts returns every domain of the site: app, Vite, then services.
func (s Site) Hosts() []string {
	hosts := []string{s.Domain(), s.ViteDomain()}
	for _, name := range s.ServiceNames() {
		hosts = append(hosts, s.ServiceDomain(name))
	}
	return hosts
}

type State struct {
	Version     int    `json:"version"`
	ProjectsDir string `json:"projects_dir,omitempty"`
	Sites       []Site `json:"sites"`

	path string
}

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lazysail", "state.json"), nil
}

func Load() (*State, error) {
	path, err := DefaultPath()
	if err != nil {
		return nil, err
	}
	return LoadFrom(path)
}

func LoadFrom(path string) (*State, error) {
	s := &State{Version: currentVersion, path: path}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if s.Version > currentVersion {
		return nil, fmt.Errorf("%s was written by a newer lazysail (version %d)", path, s.Version)
	}
	s.path = path
	return s, nil
}

func (s *State) Save() error {
	if s.path == "" {
		return errors.New("state has no path")
	}
	s.Version = currentVersion
	sort.Slice(s.Sites, func(i, j int) bool { return s.Sites[i].Label < s.Sites[j].Label })
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".state-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

func (s *State) Root() string {
	if s.ProjectsDir != "" {
		return s.ProjectsDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "Projects"
	}
	return filepath.Join(home, "Projects")
}

func (s *State) Clone() *State {
	c := *s
	c.Sites = make([]Site, len(s.Sites))
	for i, site := range s.Sites {
		c.Sites[i] = site.clone()
	}
	return &c
}

func (s *State) ByLabel(label string) (Site, bool) {
	for _, site := range s.Sites {
		if site.Label == label {
			return site, true
		}
	}
	return Site{}, false
}

func (s *State) ByDir(dir string) (Site, bool) {
	for _, site := range s.Sites {
		if site.Dir == dir {
			return site, true
		}
	}
	return Site{}, false
}

func (s *State) Upsert(site Site) {
	for i := range s.Sites {
		if s.Sites[i].Dir == site.Dir {
			if !s.Sites[i].AddedAt.IsZero() {
				site.AddedAt = s.Sites[i].AddedAt
			}
			s.Sites[i] = site
			return
		}
	}
	s.Sites = append(s.Sites, site)
}

func (s *State) Remove(label string) bool {
	for i, site := range s.Sites {
		if site.Label == label {
			s.Sites = append(s.Sites[:i], s.Sites[i+1:]...)
			return true
		}
	}
	return false
}

func (s *State) Routes() []proxy.Route {
	routes := make([]proxy.Route, 0, 2*len(s.Sites))
	for _, site := range s.Sites {
		routes = append(routes,
			proxy.Route{Host: site.Domain(), Upstream: upstream(site.AppPort)},
			proxy.Route{Host: site.ViteDomain(), Upstream: upstream(site.VitePort)},
		)
		for _, name := range site.ServiceNames() {
			routes = append(routes, proxy.Route{Host: site.ServiceDomain(name), Upstream: upstream(site.Services[name])})
		}
	}
	return routes
}

func (s *State) HostsEntries() []hostsfile.Entry {
	entries := make([]hostsfile.Entry, 0, len(s.Sites))
	for _, site := range s.Sites {
		entries = append(entries, hostsfile.Entry{IP: "127.0.0.1", Hosts: site.Hosts()})
	}
	return entries
}

func upstream(port int) string { return "127.0.0.1:" + strconv.Itoa(port) }

// Clone returns a deep copy of the site.
func (s Site) Clone() Site { return s.clone() }

func (s Site) clone() Site {
	c := s
	if s.Ports != nil {
		c.Ports = make(map[string]int, len(s.Ports))
		for k, v := range s.Ports {
			c.Ports[k] = v
		}
	}
	if s.Services != nil {
		c.Services = make(map[string]int, len(s.Services))
		for k, v := range s.Services {
			c.Services[k] = v
		}
	}
	if s.Original != nil {
		c.Original = make(map[string]*string, len(s.Original))
		for k, v := range s.Original {
			if v != nil {
				val := *v
				v = &val
			}
			c.Original[k] = v
		}
	}
	return c
}

// SetDevWanted records whether npm run dev should come back after
// lazysail restarts the project's containers.
func (s *State) SetDevWanted(dir string, wanted bool) bool {
	for i := range s.Sites {
		if s.Sites[i].Dir == dir {
			s.Sites[i].DevWanted = wanted
			return true
		}
	}
	return false
}
