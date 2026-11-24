// Command lazysail manages Laravel Sail projects in WSL2 and serves them at
// trusted https://<project>.test domains. It used to be called lazydomain.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/charmbracelet/x/term"

	"github.com/jnariai/lazysail/internal/doctor"
	"github.com/jnariai/lazysail/internal/legacy"
	"github.com/jnariai/lazysail/internal/proxy"
	"github.com/jnariai/lazysail/internal/state"
	"github.com/jnariai/lazysail/internal/tui"
)

// isTerminal reports whether f is an interactive terminal (a TTY, not just
// any character device such as /dev/null).
func isTerminal(f *os.File) bool { return term.IsTerminal(f.Fd()) }

var version = "dev" // overridden with -ldflags "-X main.version=..."

// channel is "dev" only in builds made by scripts/install-dev.sh, which
// installs them as lazysail-dev. Release builds leave it empty.
var channel = ""

func isDev() bool { return channel == "dev" }

// devRefusal is printed for commands a dev build must not run: they would
// replace or remove the stable install instead of the dev binary.
const devRefusal = `%s is not available in lazysail-dev, a development build.
  Rebuild it from your checkout:  scripts/install-dev.sh
  Remove it:                      scripts/install-dev.sh --uninstall
  Use the released lazysail for update and uninstall.
`

const usage = `lazysail: run Laravel Sail projects and serve them at https://<project>.test

Usage:
  lazysail                       open the interactive TUI (same as: lazysail tui)
  lazysail list                 show Laravel projects and their domains
  lazysail add [name|path]       serve a project at https://<name>.test (default: current dir);
                                   for Sail projects also assigns ports and edits .env,
                                   bootstrap/app.php and vite.config after you confirm a diff
  lazysail remove [name|path]    stop serving a project's domain (restores its .env values)
  lazysail up [name]             sail up -d (offers to add the project first)
  lazysail down [name]           sail down
  lazysail ps                    run state of every Sail project
  lazysail sail [name] -- <args> run any sail command, e.g. lazysail sail -- artisan migrate
  lazysail dev [name] [start|stop|logs|status]
                                   npm run dev in the background (default: start)
  lazysail doctor                check docker, proxy, ports, CA trust and hosts file
  lazysail proxy up              start the shared Caddy proxy (idempotent)
  lazysail proxy down            stop the proxy (keeps the CA and routes)
  lazysail trust                 trust the proxy's root CA in Windows and WSL
  lazysail update [version]      update to the latest release (or the given one)
  lazysail uninstall [--yes]     remove hosts entries, certificates, proxy, config and the binary
  lazysail version

add and remove accept --dry-run (-n) to print the plan without changing anything,
--yes (-y) to skip the confirmation, and --force (-f) to edit files that have
uncommitted git changes. Without [name], commands use the current directory.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:]))
}

func run(ctx context.Context, args []string) int {
	if moved, err := legacy.MigrateConfig(); err != nil {
		fmt.Fprintln(os.Stderr, "! could not move ~/.config/lazydomain to ~/.config/lazysail:", err)
	} else if moved {
		fmt.Fprintln(os.Stderr, "Moved your lazydomain config to ~/.config/lazysail. Run `lazysail proxy up` once to take over the proxy.")
	}
	if len(args) == 0 {
		if !isTerminal(os.Stdout) {
			fmt.Fprint(os.Stderr, usage)
			return 2
		}
		args = []string{"tui"}
	}
	if isDev() && (args[0] == "update" || args[0] == "upgrade" || args[0] == "uninstall") {
		fmt.Fprintf(os.Stderr, devRefusal, "`"+args[0]+"`")
		return 2
	}
	switch args[0] {
	case "tui":
		if isDev() {
			tui.Title = "lazysail-dev " + version
		}
		if err := tui.Run(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		return 0
	case "doctor":
		if doctor.Print(os.Stdout, doctor.Run(ctx)) {
			return 1
		}
		return 0
	case "proxy":
		return runProxy(ctx, args[1:])
	case "trust":
		return runTrust(ctx)
	case "list", "ls":
		return runList(ctx, args[1:])
	case "add":
		return runAdd(ctx, args[1:])
	case "remove", "rm":
		return runRemove(ctx, args[1:])
	case "up":
		return runUp(ctx, args[1:])
	case "down":
		return runDown(ctx, args[1:])
	case "ps":
		return runPs(ctx, args[1:])
	case "sail":
		return runSail(ctx, args[1:])
	case "dev":
		return runDev(ctx, args[1:])
	case "update", "upgrade":
		return runUpdate(ctx, args[1:])
	case "uninstall":
		return runUninstall(ctx, args[1:])
	case "version", "--version":
		fmt.Println(version)
		return 0
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

func runProxy(ctx context.Context, args []string) int {
	if len(args) != 1 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	var err error
	switch args[0] {
	case "up":
		var st *state.State
		if st, err = state.Load(); err == nil {
			err = proxy.Up(ctx, st.Routes())
		}
	case "down":
		err = proxy.Down(ctx)
	default:
		fmt.Fprintf(os.Stderr, "unknown proxy command %q\n\n%s", args[0], usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}
