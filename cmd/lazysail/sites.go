package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/jnariai/lazysail/internal/hostsfile"
	"github.com/jnariai/lazysail/internal/laravel"
	"github.com/jnariai/lazysail/internal/names"
	"github.com/jnariai/lazysail/internal/platform"
	"github.com/jnariai/lazysail/internal/sites"
	"github.com/jnariai/lazysail/internal/state"
)

type flags struct {
	dryRun bool // -n: show the plan, change nothing
	yes    bool // -y: don't ask before editing project files
	force  bool // -f: edit files even with uncommitted changes
}

func parseFlags(args []string) (f flags, pos []string, err error) {
	for _, a := range args {
		switch {
		case a == "--dry-run" || a == "-n":
			f.dryRun = true
		case a == "--yes" || a == "-y":
			f.yes = true
		case a == "--force" || a == "-f":
			f.force = true
		case strings.HasPrefix(a, "-"):
			return f, nil, fmt.Errorf("unknown flag %q", a)
		default:
			pos = append(pos, a)
		}
	}
	return f, pos, nil
}

func fail(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", a...)
	return 1
}

func resolveDir(st *state.State, pos []string) (string, error) {
	if len(pos) == 0 {
		return os.Getwd()
	}
	arg := pos[0]
	if filepath.IsAbs(arg) || strings.HasPrefix(arg, ".") || strings.Contains(arg, "/") {
		return filepath.Abs(arg)
	}
	return filepath.Join(st.Root(), arg), nil
}

func applyMessage(plat platform.Info) string {
	if plat.Kind == platform.WSL {
		return "→ Updating the proxy and the Windows hosts file. Accept the UAC prompt if Windows shows one…"
	}
	return "→ Updating the proxy and /etc/hosts (sudo)…"
}

func runAdd(ctx context.Context, args []string) int {
	opts, pos, err := parseFlags(args)
	if err != nil || len(pos) > 1 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	dir, err := resolveDir(st, pos)
	if err != nil {
		return fail("%v", err)
	}
	return addProject(ctx, dir, opts, true)
}

// addProject plans, shows and applies an add. offerRestart asks to restart
// running containers whose ports changed.
func addProject(ctx context.Context, dir string, opts flags, offerRestart bool) int {
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	plan, err := sites.PlanAdd(st, dir)
	if err != nil {
		return fail("%v", err)
	}
	for _, w := range plan.Warnings {
		fmt.Println("! " + w)
	}

	if opts.dryRun {
		printPlan(plan.Next)
		if len(plan.Changes) > 0 {
			fmt.Println("Project changes:")
			fmt.Println(sites.Diffs(plan.Changes))
		}
		printManual(plan)
		return 0
	}

	if len(plan.Changes) > 0 {
		if len(plan.Dirty) > 0 && !opts.force {
			return fail("%s has uncommitted changes in %s; commit or stash them first, or use --force",
				plan.Project.Name(), strings.Join(plan.Dirty, ", "))
		}
		fmt.Printf("lazysail will edit these files in %s (.env is backed up to %s):\n\n", tildify(dir), sites.EnvBackup)
		fmt.Println(sites.Diffs(plan.Changes))
		if !opts.yes && !confirm("Apply these changes?") {
			if !isTerminal(os.Stdin) {
				return fail("not a terminal: run again with --yes to apply the changes above")
			}
			fmt.Println("Nothing was changed.")
			return 1
		}
	}

	plat := platform.Detect()
	fmt.Println(applyMessage(plat))
	if err := sites.ApplyAdd(ctx, plat, st, plan, opts.force); err != nil {
		return fail("%v", err)
	}
	s := plan.Site
	fmt.Printf("✓ https://%s → 127.0.0.1:%d\n", s.Domain(), s.AppPort)
	fmt.Printf("✓ https://%s → 127.0.0.1:%d (Vite)\n", s.ViteDomain(), s.VitePort)
	for _, name := range s.ServiceNames() {
		fmt.Printf("✓ https://%s → 127.0.0.1:%d\n", s.ServiceDomain(name), s.Services[name])
	}
	printManual(plan)

	if offerRestart && plan.PortsChanged && plan.Project.Sail {
		p := plan.Project
		if appContainer(ctx, p) != "" {
			if opts.yes || confirm("\nThe containers still use the old ports. Restart now (sail down && sail up -d)?") {
				if p, err = laravel.Inspect(dir); err == nil {
					err = restartProject(ctx, p)
				}
				if err != nil {
					return fail("%v", err)
				}
			} else {
				fmt.Println("Restart later with: lazysail down && lazysail up")
			}
		}
	}
	return 0
}

// printManual prints the setup steps lazysail could not do itself.
func printManual(plan *sites.AddPlan) {
	if !plan.Project.Sail {
		printNextSteps(plan.Project, plan.Site)
		return
	}
	if len(plan.Manual) == 0 {
		return
	}
	fmt.Printf("\nlazysail could not patch these safely; change them by hand:\n\n")
	printSteps(plan.Manual)
}

func printPlan(next *state.State) {
	fmt.Println("Dry run: nothing was changed.")
	fmt.Println("\nProxy routes:")
	for _, r := range next.Routes() {
		fmt.Printf("  https://%-28s → %s\n", r.Host, r.Upstream)
	}
	fmt.Println("\nHosts file block:")
	block, _ := hostsfile.Replace("", next.HostsEntries())
	if block == "" {
		fmt.Println("  (removed)")
	}
	for _, line := range strings.Split(strings.TrimRight(block, "\n"), "\n") {
		if line != "" {
			fmt.Println("  " + line)
		}
	}
	fmt.Println()
}

func runRemove(ctx context.Context, args []string) int {
	opts, pos, err := parseFlags(args)
	if err != nil || len(pos) > 1 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	site, ok := findSite(st, pos)
	if !ok {
		what := "the current directory"
		if len(pos) == 1 {
			what = strconv.Quote(pos[0])
		}
		return fail("no managed site for %s; see `lazysail list`", what)
	}
	plan, err := sites.PlanRemoveFull(st, site)
	if err != nil {
		return fail("%v", err)
	}

	if opts.dryRun {
		printPlan(plan.Next)
		if len(plan.Changes) > 0 {
			fmt.Println("Project changes:")
			fmt.Println(sites.Diffs(plan.Changes))
		}
		return 0
	}
	if len(plan.Changes) > 0 {
		fmt.Printf("lazysail will restore these .env values in %s:\n\n", tildify(site.Dir))
		fmt.Println(sites.Diffs(plan.Changes))
		if !opts.yes && !confirm("Remove the domain and restore .env?") {
			if !isTerminal(os.Stdin) {
				return fail("not a terminal: run again with --yes")
			}
			fmt.Println("Nothing was changed.")
			return 1
		}
	}
	plat := platform.Detect()
	fmt.Println(applyMessage(plat))
	if err := sites.ApplyRemove(ctx, plat, st, plan); err != nil {
		return fail("%v", err)
	}
	fmt.Printf("✓ removed %s\n", "https://"+strings.Join(site.Hosts(), ", https://"))
	if len(site.Original) == 0 {
		fmt.Printf("  If APP_URL in %s/.env points to https://%s, change it back.\n", tildify(site.Dir), site.Domain())
	} else {
		fmt.Println("  .env restored; trustProxies and the Vite server block stay (harmless without the values).")
	}
	return 0
}

func findSite(st *state.State, pos []string) (state.Site, bool) {
	if len(pos) == 0 {
		if wd, err := os.Getwd(); err == nil {
			return st.ByDir(wd)
		}
		return state.Site{}, false
	}
	arg := pos[0]
	if s, ok := st.ByLabel(strings.TrimSuffix(arg, "."+names.TLD)); ok {
		return s, true
	}
	if label, err := names.Normalize(arg); err == nil {
		if s, ok := st.ByLabel(label); ok {
			return s, true
		}
	}
	if dir, err := resolveDir(st, pos); err == nil {
		return st.ByDir(dir)
	}
	return state.Site{}, false
}

func runList(ctx context.Context, args []string) int {
	if len(args) != 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	st, err := state.Load()
	if err != nil {
		return fail("%v", err)
	}
	snap := sites.Collect(ctx, platform.Detect(), st)

	if len(snap.Entries) == 0 {
		fmt.Printf("No Laravel projects found in %s.\n", tildify(snap.Root))
	} else {
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tDOMAIN\tSTATUS\tAPP\tLARAVEL\tPATH")
		drift := false
		for _, e := range snap.Entries {
			domain := "-"
			if e.Kind == sites.Managed {
				domain = "https://" + e.Domain()
				drift = drift || !e.Status.OK()
			}
			app := fmt.Sprintf(":%d", e.AppPort)
			if e.Kind == sites.Managed {
				app = map[bool]string{true: "up ", false: "down "}[e.AppUp] + app
			}
			version := "-"
			if e.Project != nil && e.Project.Version != "" {
				version = e.Project.Version
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", e.Name, domain, e.StatusText(), app, version, tildify(e.Dir))
		}
		tw.Flush()
		if drift {
			fmt.Println("\nRun `lazysail add <name>` to re-apply a site that drifted.")
		}
	}
	if snap.ScanErr != nil {
		fmt.Fprintf(os.Stderr, "\n! could not scan %s: %v\n", snap.Root, snap.ScanErr)
	}
	if snap.ProxyErr != nil {
		fmt.Println("\n! Proxy unreachable. Run `lazysail proxy up`.")
	}
	return 0
}

func tildify(p string) string {
	if home, err := os.UserHomeDir(); err == nil && (p == home || strings.HasPrefix(p, home+"/")) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
