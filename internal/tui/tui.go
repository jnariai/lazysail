package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/jnariai/lazysail/internal/doctor"
	"github.com/jnariai/lazysail/internal/laravel"
	"github.com/jnariai/lazysail/internal/platform"
	"github.com/jnariai/lazysail/internal/sail"
	"github.com/jnariai/lazysail/internal/sites"
	"github.com/jnariai/lazysail/internal/state"
)

const (
	refreshEvery = 5 * time.Second
	logEvery     = time.Second
	devLogLines  = 500
)

// Title is shown in the header; dev builds set it to "lazysail-dev <version>".
var Title = "lazysail"

func Run(ctx context.Context) error {
	m := newModel(ctx)
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithContext(ctx)).Run()
	return err
}

type view int

const (
	viewDetails view = iota
	viewDoctor
	viewOutput
)

type outputTab int

const (
	tabSail outputTab = iota
	tabDev
)

// confirmBox asks a question in the status line, with an optional body
// (usually a diff) shown in the right panel. y runs onYes, n runs onNo
// (or cancels when nil), anything else cancels.
type confirmBox struct {
	question string
	body     string
	onYes    func(m *model) tea.Cmd
	onNo     func(m *model) tea.Cmd
	scroll   int
}

type model struct {
	ctx  context.Context
	plat platform.Info

	snap    sites.Snapshot
	loadErr error
	loaded  bool
	cursor  int

	view       view
	doctor     []doctor.Result
	doctorBusy bool

	busy    string
	spinner spinner.Model
	confirm *confirmBox

	flash    string
	flashErr bool

	// Sail
	jobs      map[string]*job    // project dir → running lifecycle command
	outputs   map[string]*output // project dir → lifecycle output
	tab       outputTab
	scroll    int // lines up from the bottom of the output pane
	devLog    []string
	devLogErr error
	prompt    textinput.Model
	prompting bool
	history   map[string][]string
	histPos   int

	width, height int
}

func newModel(ctx context.Context) model {
	in := textinput.New()
	in.Prompt = ": sail "
	in.CharLimit = 500
	return model{
		ctx:     ctx,
		plat:    platform.Detect(),
		spinner: spinner.New(spinner.WithSpinner(spinner.Dot)),
		jobs:    map[string]*job{},
		outputs: map[string]*output{},
		prompt:  in,
		history: loadHistory(),
	}
}

type snapshotMsg struct {
	snap sites.Snapshot
	err  error
}

type tickMsg struct{}

type logTickMsg struct{}

type actionDoneMsg struct {
	text string
	err  error
}

type doctorMsg []doctor.Result

type addPlanMsg struct {
	entry  sites.Entry
	plan   *sites.AddPlan
	err    error
	thenUp bool
}

type addDoneMsg struct {
	plan   *sites.AddPlan
	err    error
	thenUp bool
}

type devLogMsg struct {
	lines []string
	err   error
}

func (m model) refresh() tea.Cmd {
	return func() tea.Msg {
		st, err := state.Load()
		if err != nil {
			return snapshotMsg{err: err}
		}
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		defer cancel()
		return snapshotMsg{snap: sites.Collect(ctx, m.plat, st)}
	}
}

func tick() tea.Cmd {
	return tea.Tick(refreshEvery, func(time.Time) tea.Msg { return tickMsg{} })
}

func logTick() tea.Cmd {
	return tea.Tick(logEvery, func(time.Time) tea.Msg { return logTickMsg{} })
}

func (m model) planAddCmd(e sites.Entry, thenUp bool) tea.Cmd {
	return func() tea.Msg {
		st, err := state.Load()
		if err != nil {
			return addPlanMsg{entry: e, err: err}
		}
		plan, err := sites.PlanAdd(st, e.Dir)
		return addPlanMsg{entry: e, plan: plan, err: err, thenUp: thenUp}
	}
}

func (m model) applyAddCmd(plan *sites.AddPlan, force, thenUp bool) tea.Cmd {
	return func() tea.Msg {
		st, err := state.Load()
		if err != nil {
			return addDoneMsg{plan: plan, err: err}
		}
		return addDoneMsg{plan: plan, err: sites.ApplyAdd(m.ctx, m.plat, st, plan, force), thenUp: thenUp}
	}
}

func (m model) removeCmd(plan *sites.RemovePlan) tea.Cmd {
	return func() tea.Msg {
		st, err := state.Load()
		if err != nil {
			return actionDoneMsg{err: err}
		}
		if err := sites.ApplyRemove(m.ctx, m.plat, st, plan); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{text: fmt.Sprintf("✓ removed https://%s", plan.Site.Domain())}
	}
}

func (m model) openCmd(url string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		defer cancel()
		if err := platform.OpenURL(ctx, m.plat, url); err != nil {
			return actionDoneMsg{err: err}
		}
		return actionDoneMsg{text: "opened " + url}
	}
}

func (m model) doctorCmd() tea.Cmd {
	return func() tea.Msg { return doctorMsg(doctor.Run(m.ctx)) }
}

func (m model) devToggleCmd(e sites.Entry) tea.Cmd {
	return func() tea.Msg {
		id := e.AppContainer()
		var text string
		var err error
		wanted := !e.Dev
		if e.Dev {
			err, text = sail.DevStop(m.ctx, e.Dir, id), "✓ npm run dev stopped"
		} else {
			err, text = sail.DevStart(m.ctx, e.Dir, id), "✓ npm run dev started (l shows its log)"
		}
		if err == nil {
			if st, e2 := state.Load(); e2 == nil && st.SetDevWanted(e.Dir, wanted) {
				_ = st.Save()
			}
		}
		return actionDoneMsg{text: text, err: err}
	}
}

func (m model) readDevLog() tea.Cmd {
	e, ok := m.selected()
	if !ok || !e.Sail() {
		return func() tea.Msg { return devLogMsg{} }
	}
	return func() tea.Msg {
		lines, err := sail.Tail(sail.DevLogPath(e.Dir), devLogLines)
		return devLogMsg{lines: lines, err: err}
	}
}

func execSelf(label string, args ...string) tea.Cmd {
	self, err := os.Executable()
	if err != nil {
		return func() tea.Msg { return actionDoneMsg{err: err} }
	}
	const wrapped = `"$0" "$@"; status=$?; printf '\nPress Enter to return to lazysail…'; read _; exit $status`
	cmd := exec.Command("sh", append([]string{"-c", wrapped, self}, args...)...)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		if err != nil {
			return actionDoneMsg{err: fmt.Errorf("%s failed: %w", label, err)}
		}
		return actionDoneMsg{text: "✓ " + label + " finished"}
	})
}

// interactive hands the terminal to `sail <line>` and comes back after it.
func interactive(dir, line string) tea.Cmd {
	return tea.ExecProcess(sail.Shell(dir, line), func(err error) tea.Msg {
		if err != nil {
			return actionDoneMsg{err: fmt.Errorf("sail %s: %w", line, err)}
		}
		return actionDoneMsg{text: "✓ sail " + line + " finished"}
	})
}

// startLifecycle runs up/down/restart in the background for e.
func (m *model) startLifecycle(e sites.Entry, label string, steps ...[]string) tea.Cmd {
	if _, running := m.jobs[e.Dir]; running {
		m.flash, m.flashErr = "a sail command is already running for "+e.Name, true
		return nil
	}
	devAfter := label != "down" && devWanted(e.Dir)
	j := startJob(m.ctx, e.Project, label, devAfter, steps...)
	m.jobs[e.Dir] = j
	m.out(e.Dir).add(fmt.Sprintf("── %s · %s ──", label, time.Now().Format("15:04:05")))
	m.flash, m.flashErr = "", false
	return j.wait()
}

func (m *model) out(dir string) *output {
	o := m.outputs[dir]
	if o == nil {
		o = &output{}
		m.outputs[dir] = o
	}
	return o
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.refresh(), tick(), m.spinner.Tick)
}

func (m model) selected() (sites.Entry, bool) {
	if m.cursor < 0 || m.cursor >= len(m.snap.Entries) {
		return sites.Entry{}, false
	}
	return m.snap.Entries[m.cursor], true
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case snapshotMsg:
		m.loaded = true
		m.loadErr = msg.err
		if msg.err == nil {
			m.snap = msg.snap
			if m.cursor >= len(m.snap.Entries) {
				m.cursor = max(0, len(m.snap.Entries)-1)
			}
		}
		return m, nil

	case tickMsg:
		if m.busy != "" || m.confirm != nil {
			return m, tick()
		}
		return m, tea.Batch(m.refresh(), tick())

	case logTickMsg:
		if m.view == viewOutput && m.tab == tabDev {
			return m, tea.Batch(m.readDevLog(), logTick())
		}
		return m, nil

	case devLogMsg:
		m.devLog, m.devLogErr = msg.lines, msg.err
		return m, nil

	case jobOutputMsg:
		m.out(msg.dir).add(msg.lines...)
		if j := m.jobs[msg.dir]; j != nil {
			return m, j.wait()
		}
		return m, nil

	case jobDoneMsg:
		delete(m.jobs, msg.dir)
		name := msg.dir[strings.LastIndex(msg.dir, "/")+1:]
		if msg.err != nil {
			m.out(msg.dir).add("✗ " + msg.err.Error())
			m.flash, m.flashErr = fmt.Sprintf("%s %s failed: %v", name, msg.label, msg.err), true
			m.focusDir(msg.dir)
			m.view, m.tab, m.scroll = viewOutput, tabSail, 0
		} else {
			m.out(msg.dir).add("✓ done")
			m.flash, m.flashErr = fmt.Sprintf("✓ %s %s", name, msg.label), false
		}
		return m, m.refresh()

	case actionDoneMsg:
		m.busy = ""
		if msg.err != nil {
			m.flash, m.flashErr = msg.err.Error(), true
		} else {
			m.flash, m.flashErr = msg.text, false
		}
		return m, m.refresh()

	case addPlanMsg:
		m.busy = ""
		return m.onAddPlan(msg)

	case addDoneMsg:
		m.busy = ""
		return m.onAddDone(msg)

	case doctorMsg:
		m.doctor, m.doctorBusy = msg, false
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	if m.prompting {
		var cmd tea.Cmd
		m.prompt, cmd = m.prompt.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *model) focusDir(dir string) {
	for i, e := range m.snap.Entries {
		if e.Dir == dir {
			m.cursor = i
			return
		}
	}
}

func (m model) onAddPlan(msg addPlanMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.flash, m.flashErr = msg.err.Error(), true
		return m, nil
	}
	plan := msg.plan
	domain := "https://" + plan.Site.Domain()
	if len(plan.Changes) == 0 {
		m.busy = "Adding " + domain + " (accept the UAC prompt if Windows shows one)"
		return m, m.applyAddCmd(plan, false, msg.thenUp)
	}

	var body strings.Builder
	body.WriteString(title.Render("Add "+domain) + "\n\n")
	for _, w := range plan.Warnings {
		body.WriteString(warnS.Render("! "+w) + "\n")
	}
	force := len(plan.Dirty) > 0
	if force {
		body.WriteString(warnS.Render("! uncommitted changes in "+strings.Join(plan.Dirty, ", ")+"; y edits them anyway") + "\n")
	}
	fmt.Fprintf(&body, "%s\n\n", muted.Render("These files will be edited (.env is backed up to "+sites.EnvBackup+"):"))
	body.WriteString(colorDiff(sites.Diffs(plan.Changes)))
	if len(plan.Manual) > 0 {
		body.WriteString("\n" + warnS.Render("Still to do by hand:") + "\n")
		for _, s := range plan.Manual {
			body.WriteString(s.Title + "\n" + muted.Render(s.Body) + "\n")
		}
	}
	thenUp := msg.thenUp
	m.confirm = &confirmBox{
		question: fmt.Sprintf("Edit %d file(s) and add %s? y to apply, any other key to cancel (pgup/pgdn scroll)", len(plan.Changes), domain),
		body:     body.String(),
		onYes: func(m *model) tea.Cmd {
			m.busy = "Adding " + domain + " (accept the UAC prompt if Windows shows one)"
			return m.applyAddCmd(plan, force, thenUp)
		},
	}
	return m, nil
}

func (m model) onAddDone(msg addDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.flash, m.flashErr = msg.err.Error(), true
		return m, m.refresh()
	}
	plan := msg.plan
	m.flash, m.flashErr = "✓ added https://"+plan.Site.Domain(), false
	e := m.entryFor(plan.Project)

	if msg.thenUp {
		return m, tea.Batch(m.refresh(), m.startLifecycle(e, "up", []string{"up", "-d"}))
	}
	if plan.PortsChanged && plan.Project.Sail && e.Run.Status() != sail.Stopped {
		m.confirm = &confirmBox{
			question: "The containers still use the old ports. Restart now (sail down && sail up -d)? y/n",
			onYes: func(m *model) tea.Cmd {
				return m.startLifecycle(e, "restart", []string{"down"}, []string{"up", "-d"})
			},
		}
	}
	return m, m.refresh()
}

// entryFor returns the snapshot entry of p, refreshed with p's current
// inspection so lifecycle commands see the new .env.
func (m model) entryFor(p *laravel.Project) sites.Entry {
	for _, e := range m.snap.Entries {
		if e.Dir == p.Dir {
			if fresh, err := laravel.Inspect(p.Dir); err == nil {
				e.Project = fresh
			}
			return e
		}
	}
	return sites.Entry{Name: p.Name(), Dir: p.Dir, Project: p}
}

func (m model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := k.String()

	if m.prompting {
		return m.handlePromptKey(k)
	}

	if key == "ctrl+c" || (key == "q" && m.confirm == nil && m.busy == "") {
		if len(m.jobs) == 0 {
			return m, tea.Quit
		}
		m.confirm = &confirmBox{
			question: fmt.Sprintf("%d sail command(s) still running. Quit and interrupt them? y/n", len(m.jobs)),
			onYes: func(m *model) tea.Cmd {
				for _, j := range m.jobs {
					j.interrupt()
				}
				return tea.Quit
			},
		}
		return m, nil
	}
	if m.busy != "" {
		return m, nil
	}

	if c := m.confirm; c != nil {
		switch key {
		case "pgdown", "ctrl+d":
			c.scroll += 10
			return m, nil
		case "pgup", "ctrl+u":
			c.scroll = max(0, c.scroll-10)
			return m, nil
		}
		m.confirm = nil
		switch {
		case key == "y" || key == "Y":
			return m, c.onYes(&m)
		case (key == "n" || key == "N") && c.onNo != nil:
			return m, c.onNo(&m)
		}
		m.flash, m.flashErr = "cancelled", false
		return m, nil
	}

	e, ok := m.selected()
	switch key {
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
			m.scroll = 0
			return m, m.devLogIfShown()
		}
	case "down", "j":
		if m.cursor < len(m.snap.Entries)-1 {
			m.cursor++
			m.scroll = 0
			return m, m.devLogIfShown()
		}
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = max(0, len(m.snap.Entries)-1)
	case "r":
		m.flash = ""
		return m, m.refresh()
	case "esc":
		m.view, m.flash = viewDetails, ""
	case "D":
		if m.view == viewDoctor {
			m.view = viewDetails
			return m, nil
		}
		m.view, m.doctor, m.doctorBusy = viewDoctor, nil, true
		return m, m.doctorCmd()
	case "u":
		return m, execSelf("proxy up", "proxy", "up")
	case "t":
		return m, execSelf("trust", "trust")
	case "a":
		switch {
		case !ok:
		case e.Kind == sites.Managed || (e.Kind == sites.Available && e.PlanErr == nil):
			m.busy = "Planning https://" + e.Domain()
			return m, m.planAddCmd(e, false)
		case e.Kind == sites.Available:
			m.flash, m.flashErr = e.PlanErr.Error(), true
		default:
			m.flash, m.flashErr = e.Name+" is "+e.Reason, true
		}
	case "x", "delete":
		if ok && e.Kind == sites.Managed {
			return m.confirmRemove(e)
		}
	case "o":
		if ok && e.Kind == sites.Managed {
			return m, m.openCmd("https://" + e.Domain())
		}

	// Output pane
	case "l":
		if m.view == viewOutput {
			m.view = viewDetails
			return m, nil
		}
		m.view, m.scroll = viewOutput, 0
		if m.tab == tabDev {
			return m, tea.Batch(m.readDevLog(), logTick())
		}
	case "tab":
		if m.view == viewOutput {
			m.tab, m.scroll = 1-m.tab, 0
			if m.tab == tabDev {
				return m, tea.Batch(m.readDevLog(), logTick())
			}
		}
	case "pgup", "ctrl+u":
		m.scroll += 10
	case "pgdown", "ctrl+d":
		m.scroll = max(0, m.scroll-10)

	// Sail
	case "U", "S", "R", "d", "s", "T", "m", ":":
		if !ok {
			return m, nil
		}
		if !e.Sail() {
			m.flash, m.flashErr = e.Name+" is not a Sail project", true
			return m, nil
		}
		return m.sailKey(key, e)
	}
	return m, nil
}

func (m model) devLogIfShown() tea.Cmd {
	if m.view == viewOutput && m.tab == tabDev {
		return m.readDevLog()
	}
	return nil
}

func (m model) confirmRemove(e sites.Entry) (tea.Model, tea.Cmd) {
	st, err := state.Load()
	if err != nil {
		m.flash, m.flashErr = err.Error(), true
		return m, nil
	}
	site, found := st.ByDir(e.Dir)
	if !found {
		m.flash, m.flashErr = e.Name+" is not managed anymore", true
		return m, nil
	}
	plan, err := sites.PlanRemoveFull(st, site)
	if err != nil {
		m.flash, m.flashErr = err.Error(), true
		return m, nil
	}
	box := &confirmBox{
		question: fmt.Sprintf("Remove https://%s? Press y to confirm, any other key to cancel.", e.Domain()),
		onYes: func(m *model) tea.Cmd {
			m.busy = "Removing https://" + e.Domain() + " (accept the UAC prompt if Windows shows one)"
			return m.removeCmd(plan)
		},
	}
	if len(plan.Changes) > 0 {
		box.body = title.Render("Remove https://"+e.Domain()) + "\n\n" +
			muted.Render("These .env values go back to what they were before lazysail:") + "\n\n" +
			colorDiff(sites.Diffs(plan.Changes))
	}
	m.confirm = box
	return m, nil
}

func (m model) sailKey(key string, e sites.Entry) (tea.Model, tea.Cmd) {
	switch key {
	case "U":
		if e.Kind != sites.Managed {
			if e.Kind == sites.Available && e.PlanErr == nil {
				m.confirm = &confirmBox{
					question: fmt.Sprintf("Add https://%s first? This assigns ports and edits files. y add, n just sail up, esc cancel", e.Domain()),
					onYes: func(m *model) tea.Cmd {
						m.busy = "Planning https://" + e.Domain()
						return m.planAddCmd(e, true)
					},
					onNo: func(m *model) tea.Cmd { return m.startLifecycle(e, "up", []string{"up", "-d"}) },
				}
				return m, nil
			}
		}
		return m, m.startLifecycle(e, "up", []string{"up", "-d"})
	case "S":
		m.confirm = &confirmBox{
			question: fmt.Sprintf("Stop %s (sail down)? y/n", e.Name),
			onYes:    func(m *model) tea.Cmd { return m.startLifecycle(e, "down", []string{"down"}) },
		}
		return m, nil
	case "R":
		return m, m.startLifecycle(e, "restart", []string{"down"}, []string{"up", "-d"})
	case "d":
		if !sail.HasDevScript(e.Dir) {
			m.flash, m.flashErr = e.Name+" has no \"dev\" script in package.json", true
			return m, nil
		}
		if !e.Dev && e.AppContainer() == "" {
			m.flash, m.flashErr = e.Name+" is not running; press U first", true
			return m, nil
		}
		if e.Dev {
			m.busy = "Stopping npm run dev"
		} else {
			m.busy = "Starting npm run dev"
		}
		return m, m.devToggleCmd(e)
	case "s":
		return m, interactive(e.Dir, "shell")
	case "T":
		return m, interactive(e.Dir, "tinker")
	case "m":
		return m, interactive(e.Dir, "artisan migrate")
	case ":":
		m.prompting, m.histPos = true, -1
		m.prompt.Reset()
		return m, m.prompt.Focus()
	}
	return m, nil
}

func (m model) handlePromptKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	e, ok := m.selected()
	hist := m.history[e.Dir]
	switch k.String() {
	case "esc", "ctrl+c":
		m.prompting = false
		m.prompt.Blur()
		return m, nil
	case "enter":
		m.prompting = false
		m.prompt.Blur()
		line := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(m.prompt.Value()), "sail "))
		if line == "" || !ok {
			return m, nil
		}
		pushHistory(m.history, e.Dir, line)
		saveHistory(m.history)
		return m, interactive(e.Dir, line)
	case "up":
		if m.histPos+1 < len(hist) {
			m.histPos++
			m.prompt.SetValue(hist[m.histPos])
			m.prompt.CursorEnd()
		}
		return m, nil
	case "down":
		if m.histPos > 0 {
			m.histPos--
			m.prompt.SetValue(hist[m.histPos])
		} else {
			m.histPos = -1
			m.prompt.SetValue("")
		}
		m.prompt.CursorEnd()
		return m, nil
	}
	var cmd tea.Cmd
	m.prompt, cmd = m.prompt.Update(k)
	return m, cmd
}
