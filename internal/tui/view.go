package tui

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/jnariai/lazysail/internal/doctor"
	"github.com/jnariai/lazysail/internal/sail"
	"github.com/jnariai/lazysail/internal/sites"
)

var (
	colAccent = lipgloss.AdaptiveColor{Light: "#5A4FCF", Dark: "#8B83FF"}
	colOK     = lipgloss.AdaptiveColor{Light: "#1A7F37", Dark: "#3FB950"}
	colWarn   = lipgloss.AdaptiveColor{Light: "#9A6700", Dark: "#D29922"}
	colErr    = lipgloss.AdaptiveColor{Light: "#CF222E", Dark: "#F85149"}
	colMuted  = lipgloss.AdaptiveColor{Light: "#6E7781", Dark: "#8B949E"}

	panel  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colMuted).Padding(0, 1)
	title  = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	muted  = lipgloss.NewStyle().Foreground(colMuted)
	okS    = lipgloss.NewStyle().Foreground(colOK)
	warnS  = lipgloss.NewStyle().Foreground(colWarn)
	errS   = lipgloss.NewStyle().Foreground(colErr)
	selS   = lipgloss.NewStyle().Bold(true).Reverse(true)
	keyS   = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	accent = lipgloss.NewStyle().Foreground(colAccent)
)

func (m model) View() string {
	if m.width == 0 {
		return "loading…"
	}

	header := m.headerLine()
	footer := m.footerLines()
	bodyH := m.height - lipgloss.Height(header) - lipgloss.Height(footer)
	if bodyH < 5 {
		bodyH = 5
	}

	leftW := m.width / 3
	if leftW < 26 {
		leftW = 26
	}
	if leftW > 42 {
		leftW = 42
	}
	rightW := m.width - leftW

	// Each panel's border and padding take 4 columns and 2 rows.
	left := panel.Width(leftW - 2).Height(bodyH - 2).Render(clip(m.listView(leftW-4), bodyH-2))
	right := panel.Width(rightW - 2).Height(bodyH - 2).Render(m.rightPanel(rightW-4, bodyH-2))

	return lipgloss.JoinVertical(lipgloss.Left, header, lipgloss.JoinHorizontal(lipgloss.Top, left, right), footer)
}

func (m model) headerLine() string {
	proxy := okS.Render("proxy ● up")
	if m.snap.ProxyErr != nil {
		proxy = errS.Render("proxy ● down (u to start)")
	}
	root := tildify(m.snap.Root)
	name := title.Render(Title)
	if Title != "lazysail" {
		name = errS.Bold(true).Render(Title)
	}
	line := " " + name + muted.Render("  ·  ") + proxy + muted.Render("  ·  "+root)
	if m.snap.DockerErr != nil {
		line += muted.Render("  ·  ") + errS.Render("docker unreachable")
	}
	return line
}

func (m model) footerLines() string {
	var status string
	switch {
	case m.prompting:
		status = m.prompt.View()
	case m.busy != "":
		status = m.spinner.View() + " " + m.busy
	case m.confirm != nil:
		status = warnS.Render(m.confirm.question)
	case m.flashErr:
		status = errS.Render("✗ " + m.flash)
	case m.flash != "":
		status = okS.Render(m.flash)
	}

	keys := []string{"↑↓ move", "a add", "x remove", "o open", "U up", "S down", "R restart", "d dev", "l logs", "s shell", "T tinker", "m migrate", ": sail…", "D doctor", "u proxy", "t trust", "q quit"}
	if m.prompting {
		keys = []string{"enter run", "↑↓ history", "esc cancel"}
	} else if m.view == viewOutput {
		keys = append([]string{"tab sail/dev", "pgup/pgdn scroll", "l close"}, keys...)
	}
	for i, k := range keys {
		parts := strings.SplitN(k, " ", 2)
		keys[i] = keyS.Render(parts[0]) + " " + muted.Render(parts[1])
	}
	help := lipgloss.NewStyle().Width(m.width).Render(" " + strings.Join(keys, muted.Render("  ")))
	return lipgloss.NewStyle().Width(m.width).Render(" "+status) + "\n" + help
}

func (m model) listView(w int) string {
	var b strings.Builder
	b.WriteString(title.Render("Projects") + "\n\n")
	if !m.loaded {
		return b.String() + muted.Render("scanning…")
	}
	if m.loadErr != nil {
		return b.String() + errS.Render(m.loadErr.Error())
	}
	if len(m.snap.Entries) == 0 {
		return b.String() + muted.Render("No Laravel projects in "+m.snap.Root)
	}
	for i, e := range m.snap.Entries {
		dot, style := entryDot(e)
		run, runStyle := m.runMarker(e)
		badge := ""
		if e.Dev {
			badge = " dev"
		}
		name := truncate(e.Name, w-5-len(badge))
		if i == m.cursor {
			b.WriteString(selS.Render(padRight(dot+" "+run+" "+name+badge, w)) + "\n")
			continue
		}
		b.WriteString(style.Render(dot) + " " + runStyle.Render(run) + " " + name + okS.Render(badge) + "\n")
	}
	return b.String()
}

func entryDot(e sites.Entry) (string, lipgloss.Style) {
	switch {
	case e.Kind == sites.Managed && e.Status.OK():
		return "●", okS
	case e.Kind == sites.Managed:
		return "●", warnS
	case e.Kind == sites.Available:
		return "○", accent
	default:
		return "○", muted
	}
}

// runMarker is the container state column: ▶ running, ◐ partial, ■ stopped,
// ↻ restart needed, a spinner while a sail command runs, blank if not Sail.
func (m model) runMarker(e sites.Entry) (string, lipgloss.Style) {
	if !e.Sail() {
		return " ", muted
	}
	if _, busy := m.jobs[e.Dir]; busy {
		return stripANSI(m.spinner.View()), accent
	}
	if len(e.RestartNeeded) > 0 {
		return "↻", warnS
	}
	switch e.Run.Status() {
	case sail.Running:
		return "▶", okS
	case sail.Partial:
		return "◐", warnS
	default:
		return "■", muted
	}
}

func (m model) rightPanel(w, h int) string {
	if c := m.confirm; c != nil && c.body != "" {
		return scrollTop(c.body, h, c.scroll)
	}
	switch m.view {
	case viewDoctor:
		return clip(m.doctorView(w), h)
	case viewOutput:
		return m.outputView(w, h)
	}
	return clip(m.rightView(w), h)
}

func (m model) outputView(w, h int) string {
	e, ok := m.selected()
	if !ok {
		return muted.Render("Nothing selected.")
	}
	tabs := []string{" sail ", " dev "}
	for i := range tabs {
		if outputTab(i) == m.tab {
			tabs[i] = selS.Render(tabs[i])
		} else {
			tabs[i] = muted.Render(tabs[i])
		}
	}
	head := title.Render(e.Name) + "  " + strings.Join(tabs, " ")

	var lines []string
	switch m.tab {
	case tabSail:
		if o := m.outputs[e.Dir]; o != nil {
			lines = o.lines
		}
		if len(lines) == 0 {
			lines = []string{muted.Render("No sail output yet. U up, S down and R restart stream here.")}
		}
	case tabDev:
		head += muted.Render("  " + sail.DevLog)
		switch {
		case m.devLogErr != nil && os.IsNotExist(m.devLogErr):
			lines = []string{muted.Render("No dev log yet. Press d to start npm run dev.")}
		case m.devLogErr != nil:
			lines = []string{errS.Render(m.devLogErr.Error())}
		default:
			lines = m.devLog
		}
	}
	for i, l := range lines {
		lines[i] = truncate(stripANSI(l), w)
	}

	avail := h - 2
	end := len(lines) - m.scroll
	if end < avail {
		end = min(len(lines), avail)
	}
	start := max(0, end-avail)
	return head + "\n\n" + strings.Join(lines[start:end], "\n")
}

func (m model) rightView(w int) string {
	e, ok := m.selected()
	if !ok {
		return muted.Render("Nothing selected.")
	}

	var b strings.Builder
	b.WriteString(title.Render(e.Name) + "\n\n")

	appState := errS.Render("down")
	if e.AppUp {
		appState = okS.Render("up")
	}
	version := "unknown"
	if e.Project != nil && e.Project.Version != "" {
		version = e.Project.Version
	}

	switch e.Kind {
	case sites.Managed:
		s := e.Site
		fmt.Fprintf(&b, "%s  → 127.0.0.1:%d  %s\n", padRight("https://"+s.Domain(), 34), s.AppPort, appState)
		fmt.Fprintf(&b, "%s  → 127.0.0.1:%d  %s\n", padRight("https://"+s.ViteDomain(), 34), s.VitePort, muted.Render("vite"))
		for _, name := range s.ServiceNames() {
			fmt.Fprintf(&b, "%s  → 127.0.0.1:%d  %s\n", padRight("https://"+s.ServiceDomain(name), 34), s.Services[name], muted.Render(name))
		}
		b.WriteString("\n")
		if e.Status.OK() {
			b.WriteString(okS.Render("✓ active") + muted.Render("  proxy route, hosts entry and ports match") + "\n")
		} else {
			for _, p := range e.Status.Problems {
				b.WriteString(warnS.Render("! "+p) + "\n")
			}
			b.WriteString(muted.Render("press a to re-apply") + "\n")
		}
	case sites.Available:
		if e.PlanErr != nil {
			b.WriteString(warnS.Render("Can't add yet:") + "\n" + wrap(e.PlanErr.Error(), w) + "\n")
		} else {
			fmt.Fprintf(&b, "Not served. Press %s to serve it at %s\n", keyS.Render("a"), title.Render("https://"+e.Domain()))
			fmt.Fprintf(&b, "%s\n", muted.Render(fmt.Sprintf("app → 127.0.0.1:%d (%s), vite → 127.0.0.1:%d", e.Plan.Site.AppPort, stripANSI(appState), e.Plan.Site.VitePort)))
			for _, warn := range e.Plan.Warnings {
				b.WriteString(warnS.Render(wrap("! "+warn, w)) + "\n")
			}
		}
	default:
		b.WriteString(muted.Render(e.Reason) + "\n")
	}

	fmt.Fprintf(&b, "\n%s %s  %s %s\n", muted.Render("Laravel"), version, muted.Render("Path"), tildify(e.Dir))

	if e.Sail() {
		b.WriteString("\n" + m.sailView(e, w))
	}
	if steps := m.nextSteps(e); steps != "" {
		b.WriteString("\n" + steps)
	}
	return b.String()
}

func (m model) sailView(e sites.Entry, w int) string {
	var b strings.Builder
	b.WriteString(title.Render("Containers"))
	if _, busy := m.jobs[e.Dir]; busy {
		b.WriteString("  " + m.spinner.View() + muted.Render(" running… (l to watch)"))
	}
	b.WriteString("\n")
	if m.snap.DockerErr != nil {
		b.WriteString(errS.Render("docker: "+m.snap.DockerErr.Error()) + "\n")
	} else if e.Run == nil || len(e.Run.Services) == 0 {
		b.WriteString(muted.Render("no containers. U runs sail up -d") + "\n")
	} else {
		for _, s := range e.Run.Services {
			st := s.State
			style := muted
			if s.Running() {
				style = okS
			}
			if s.Health != "" {
				st += " (" + s.Health + ")"
				if s.Health == "unhealthy" {
					style = errS
				}
			}
			var ports []string
			for _, p := range s.Ports {
				ports = append(ports, fmt.Sprintf(":%d", p))
			}
			fmt.Fprintf(&b, "%s %s %s\n", padRight(s.Name, 16), style.Render(padRight(st, 20)), muted.Render(strings.Join(ports, " ")))
		}
	}
	if len(e.RestartNeeded) > 0 {
		b.WriteString(warnS.Render(wrap("↻ restart needed: "+strings.Join(e.RestartNeeded, ", ")+" changed. Press R.", w)) + "\n")
	}
	if sail.HasDevScript(e.Dir) {
		dev := muted.Render("○ stopped (d to start)")
		if e.Dev {
			dev = okS.Render("● running") + muted.Render(" (d to stop, l for the log)")
		}
		b.WriteString("npm run dev  " + dev + "\n")
	}
	if e.Site != nil && len(e.Site.Ports) > 0 {
		names := make([]string, 0, len(e.Site.Ports))
		for k := range e.Site.Ports {
			names = append(names, k)
		}
		sort.Strings(names)
		var parts []string
		for _, k := range names {
			parts = append(parts, fmt.Sprintf("%s=%d", k, e.Site.Ports[k]))
		}
		b.WriteString(muted.Render(wrap(fmt.Sprintf("slot %d: %s", e.Site.Slot, strings.Join(parts, " ")), w)) + "\n")
	}
	return b.String()
}

func (m model) nextSteps(e sites.Entry) string {
	if e.Project == nil {
		return ""
	}
	var b strings.Builder
	switch {
	case e.Kind == sites.Available && e.Plan != nil && e.Sail():
		b.WriteString(title.Render("Project setup") + "\n\n")
		if len(e.Plan.Changes) == 0 {
			b.WriteString(okS.Render("✓ nothing to edit") + "\n")
		} else {
			var files []string
			for _, c := range e.Plan.Changes {
				files = append(files, c.Rel)
			}
			fmt.Fprintf(&b, "%s edits %s %s\n", keyS.Render("a"), strings.Join(files, ", "), muted.Render("(you see the diff first)"))
		}
		for _, s := range e.Plan.Manual {
			b.WriteString(warnS.Render("by hand: ") + s.Title + "\n" + muted.Render(s.Body) + "\n")
		}
		return b.String()
	case e.Kind == sites.Managed, e.Kind == sites.Available && e.Plan != nil:
	default:
		return ""
	}

	var steps []sites.Step
	if e.Kind == sites.Managed {
		steps = sites.NextSteps(e.Project, *e.Site)
	} else {
		steps = sites.NextSteps(e.Project, e.Plan.Site)
	}
	note := "  (not Sail: lazysail only shows what to change)"
	if e.Sail() {
		note = "  (a re-applies what it can patch)"
	}
	b.WriteString(title.Render("Project setup") + muted.Render(note) + "\n\n")
	if len(steps) == 0 {
		b.WriteString(okS.Render("✓ APP_URL, trustProxies and Vite are configured") + "\n")
		return b.String()
	}
	for i, s := range steps {
		fmt.Fprintf(&b, "%d. %s\n", i+1, s.Title)
		for _, line := range strings.Split(s.Body, "\n") {
			b.WriteString("   " + muted.Render(line) + "\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (m model) doctorView(w int) string {
	var b strings.Builder
	b.WriteString(title.Render("Doctor") + muted.Render("  (D or esc to close)") + "\n\n")
	if m.doctorBusy {
		return b.String() + m.spinner.View() + " running checks…"
	}
	for _, r := range m.doctor {
		var sym string
		switch r.Status {
		case doctor.OK:
			sym = okS.Render("✓")
		case doctor.Warn:
			sym = warnS.Render("!")
		case doctor.Fail:
			sym = errS.Render("✗")
		default:
			sym = muted.Render("-")
		}
		fmt.Fprintf(&b, "%s %s %s\n", sym, padRight(r.Name, 21), truncate(r.Detail, w-24))
		if r.Hint != "" && (r.Status == doctor.Warn || r.Status == doctor.Fail) {
			for _, line := range strings.Split(r.Hint, "\n") {
				b.WriteString("    " + muted.Render(line) + "\n")
			}
		}
	}
	return b.String()
}

// colorDiff colours a unified diff for the terminal.
func colorDiff(d string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(d, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			b.WriteString(title.Render(line))
		case strings.HasPrefix(line, "@@"):
			b.WriteString(accent.Render(line))
		case strings.HasPrefix(line, "+"):
			b.WriteString(okS.Render(line))
		case strings.HasPrefix(line, "-"):
			b.WriteString(errS.Render(line))
		default:
			b.WriteString(muted.Render(line))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func clip(s string, h int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > h {
		lines = append(lines[:h-1], muted.Render("…"))
	}
	return strings.Join(lines, "\n")
}

// scrollTop shows h lines of s starting at line off (clamped).
func scrollTop(s string, h, off int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	off = max(0, min(off, len(lines)-h))
	lines = lines[off:]
	if len(lines) > h {
		lines = append(lines[:h-1], muted.Render("… pgdn for more"))
	}
	return strings.Join(lines, "\n")
}

func truncate(s string, w int) string {
	if w <= 1 {
		return ""
	}
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	return string(r[:w-1]) + "…"
}

func padRight(s string, w int) string {
	if n := lipgloss.Width(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

func wrap(s string, w int) string { return lipgloss.NewStyle().Width(w).Render(s) }

func stripANSI(s string) string {
	var b strings.Builder
	inEsc := false
	for _, r := range s {
		switch {
		case r == '\x1b':
			inEsc = true
		case inEsc && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'):
			inEsc = false
		case !inEsc:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func tildify(p string) string {
	if home, err := os.UserHomeDir(); err == nil && (p == home || strings.HasPrefix(p, home+"/")) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
