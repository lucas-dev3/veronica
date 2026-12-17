package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/lucas-dev3/veronica/internal/bgjob"
	"github.com/lucas-dev3/veronica/internal/channel"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
	"gopkg.in/yaml.v3"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/agenttools"
	"github.com/lucas-dev3/veronica/internal/claudecode"
	"github.com/lucas-dev3/veronica/internal/config"
	"github.com/lucas-dev3/veronica/internal/mailstore"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/runstore"
	"github.com/lucas-dev3/veronica/internal/secrets"
	"github.com/lucas-dev3/veronica/internal/skills"
	"github.com/lucas-dev3/veronica/internal/sound"
	"github.com/lucas-dev3/veronica/internal/task"
	"github.com/lucas-dev3/veronica/internal/tui"
	"github.com/lucas-dev3/veronica/internal/ui"
	"github.com/lucas-dev3/veronica/internal/update"
	"github.com/lucas-dev3/veronica/internal/voice"
)

// tuiCloseTimeout bounds how long veronica waits for the agents to stop
// after the screen ends.
const tuiCloseTimeout = 10 * time.Second

// openScreen runs the orchestrator screen (veronica). The
// Manager and then the audit log are closed on every path, even a panic.
func openScreen(ctx context.Context, d Deps) (code int) {
	// While the screen is up nothing may write to the real terminal: the
	// backend's writes (claude version warnings, …) are held and printed
	// once the program has ended.
	// Opened (once) before the screen takes the terminal, so a warning
	// about an invalid registry or key file reaches the real stderr.
	d.registry()
	d.secrets()
	// Closing the terminal ends the screen as SIGTERM does, so that the
	// cleanup below runs (a recording, a partial download). Registered first:
	// it is the last to be undone.
	ctx, hangup := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer hangup()
	held := &lockedBuffer{}
	bd := d
	bd.Out, bd.Err = held, held
	// The channels run their members' turns on mgr too, and are what an
	// agent's create_channel reaches.
	mgr, agents, tasks, channels, stopJobs, closeAudit := screenManagerAll(d, bd)
	// The flows run their steps on mgr; the generator's completer gets bd.
	flows, engine := screenFlows(bd, mgr, agents)
	var quitErr error // Close error of /quit, shown only on the lost last frame
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), tuiCloseTimeout)
		defer cancel()
		// The flow runs stop first, so no step still runs against a
		// closing Manager; their history lines are written here.
		flowErr := closeFlows(closeCtx, engine)
		if channels != nil {
			if err := channels.Close(closeCtx); err != nil && flowErr == nil {
				flowErr = fmt.Errorf("encerrando os canais: %w", err)
			}
		}
		if tasks != nil {
			if err := tasks.Close(closeCtx); err != nil && flowErr == nil {
				flowErr = fmt.Errorf("encerrando as tarefas: %w", err)
			}
		}
		closeErr := mgr.Close(closeCtx) // nil when /quit already closed it
		auditErr := closeAudit()
		held.flushTo(d.Err)
		for _, err := range []error{quitErr, flowErr, closeErr} {
			if err != nil {
				fmt.Fprintf(d.Err, "erro ao encerrar: %s\n", ui.SafeText(err.Error()))
				code = 1
			}
		}
		if auditErr != nil {
			fmt.Fprintf(d.Err, "aviso: %v\n", auditErr)
		}
		if engine != nil {
			if h := engine.HistoryErr(); h != "" {
				fmt.Fprintf(d.Err, "aviso: o histórico dos fluxos não foi gravado: %s\n", ui.SafeText(h))
			}
		}
	}()

	if err := mgr.Refresh(); err != nil {
		return fail(d, "carregando os agentes: %v", err)
	}
	opts := tuiOptions(d)
	opts.LoadAgent = d.Agents.Load
	if d.Agents.IsBuiltin(agentdef.BuiltinName) {
		opts.FixedAgent = agentdef.BuiltinName
	}
	screenBus := &busImpl{d: bd, mgr: mgr}
	opts.UpdateAgent = screenBus.ScreenUpdate
	opts.SetModel = screenBus.ScreenSetModel
	opts.DeleteAgent = screenBus.ScreenDelete
	opts.StopBackground = stopJobs
	opts.ClearHistory = screenBus.ScreenClear
	opts.RenameSpace = screenBus.ScreenRenameSpace
	opts.DeleteSpace = screenDeleteSpace(d)
	opts.EditSpace = screenEditSpace(d)
	opts.EditFlow = screenEditFlow(d)
	if channels != nil {
		// Assigned only when set: a nil *channel.Service inside the interface would not be nil.
		opts.Channels = channels
	}
	if tasks != nil {
		// The chats learn of the tasks the last close interrupted, now that
		// the Manager knows the agents.
		tasks.Recover()
		opts.Tasks = tasks
	}
	// The commands in the background died with the last close, with no
	// report: an answer that waited for one stops waiting.
	backgroundLost(mgr, tasks)
	opts.ClaudeProcs = claudeProcs(mgr)
	opts.Spaces = agents.Spaces // cached by the Manager's Refresh, no disk read
	// A login on /mcp ends with the screen, before main waits for the
	// client (mcpclient.Client.Wait), so no token save is cut short.
	mcpLife, endMCP := context.WithCancel(ctx)
	defer endMCP()
	opts.MCP = newScreenMCP(d, mcpLife, mgr.ResetRunners, mgr.Alter)
	if flows != nil {
		// Assigned only when set: a nil *flowAPI inside the interface would not be nil.
		opts.Flows = flows
	}
	if d.Config.VoicePath != "" {
		dictation := voice.NewService(voice.Config{
			SettingsPath: d.Config.VoicePath,
			ModelsDir:    d.Config.ModelsDir,
			Home:         d.getenv()("HOME"),
			Getenv:       d.getenv(),
			LookPath:     d.lookPath(),
		})
		// Ends a recording or download under way and removes its files.
		defer dictation.Close()
		opts.Voice = dictation
	}
	if d.Config.BaseDir != "" {
		opts.Sound = sound.New(d.Config.BaseDir, d.lookPath())
		// VERONICA_NO_UPDATE set to anything but blanks stops the check made
		// on opening; /update still works.
		opts.Update = update.New(buildVersion(readBuildInfo), d.Config.BaseDir)
		opts.NoUpdateCheck = strings.TrimSpace(d.getenv()("VERONICA_NO_UPDATE")) != ""
	}
	// /quit closes the Orchestrator inside the screen: the flows go first.
	screen := tui.New(screenOrchestrator{Manager: mgr, engine: engine}, opts)
	// The screen unsubscribes on /quit only; release it on every other exit.
	defer tui.Release(screen)
	final, err := runTUI(d)(ctx, screen)
	quitErr = tui.CloseError(final)
	if err != nil {
		return fail(d, "tela da Veronica: %v", err)
	}
	return 0
}

// screenManager builds the screen's Manager over d, whose backend writes go
// to bd (d with its output held), with the agent tools wired: the backend
// gets the Bus through a func, since the Bus needs the Manager, which needs
// the backend. The Bus is set before the Manager is returned, so before any
// turn can start. closeAudit closes the audit log (after Manager.Close).
func screenManager(d, bd Deps) (mgr *orchestrator.Manager, agents *effectiveSource, closeAudit func() error) {
	mgr, agents, _, closeAudit = screenManagerTasks(d, bd)
	return mgr, agents, closeAudit
}

// screenManagerTasks is screenManager that also returns the service of the
// agents' own tasks (nil when the tasks folder is not configured), which
// runs their turns on the Manager and is what start_task reaches.
func screenManagerTasks(d, bd Deps) (mgr *orchestrator.Manager, agents *effectiveSource, tasks *task.Service, closeAudit func() error) {
	mgr, agents, tasks, _, _, closeAudit = screenManagerAll(d, bd)
	return mgr, agents, tasks, closeAudit
}

// screenManagerAll is screenManagerTasks that also returns the service of
// the channels (nil when their folder is not configured), which the agents'
// Bus creates channels in.
func screenManagerAll(d, bd Deps) (mgr *orchestrator.Manager, agents *effectiveSource, tasks *task.Service, channels *channel.Service, stopJobs func(path string) int, closeAudit func() error) {
	var bus agenttools.Bus
	backend, closeAudit := newOrchBackend(bd, func() agenttools.Bus { return bus })
	agents = &effectiveSource{Store: d.Agents}
	mo := managerOptions(backend, agents)
	reg := d.registry()
	mo.ProviderLabel = func(def agentdef.Definition) (string, string) { return AccountLabel(reg, def) }
	// An empty path means memory only. Assign only a non-empty path: a nil
	// *runstore.Store inside the interface would not be nil.
	if d.Config.RunsPath != "" {
		mo.RunStore = runstore.Store{Path: d.Config.RunsPath}
	}
	// Only one veronica owns the mailbox file. A second one open at the same
	// time (or a file that cannot be locked) keeps its mail in memory, as
	// before: it must not read as left behind what the first still works on.
	if d.Config.MailboxPath != "" {
		store := mailstore.Store{Path: d.Config.MailboxPath}
		if unlock, err := store.Lock(); err == nil {
			mo.Mail = store
			closeBackend := closeAudit
			closeAudit = func() error { return errors.Join(closeBackend(), unlock()) }
		}
	}
	mo.Mover = agentMover(bd)
	mo.Questions = bd.Sessions
	// VERONICA_NO_FINISH_CHECK set to anything but blanks turns the finish
	// check off for every agent (an agent turns its own off with
	// confere_termino: false).
	mo.NoFinishCheck = strings.TrimSpace(d.getenv()("VERONICA_NO_FINISH_CHECK")) != ""
	mgr = orchestrator.New(mo)
	// Commands in the background (start_background): what ends reports to
	// its agent as a task does. They die with this veronica.
	var jobs *bgjob.Service
	// A report is the last one only when neither a task nor a command of
	// the agent still works: each service knows only its own.
	tasksWork := func(path string) bool { return tasks != nil && tasks.Working(path) }
	jobsWork := func(path string) bool { return jobs != nil && len(jobs.Running(path)) > 0 }
	tasks = screenTasks(bd, mgr, jobsWork)
	jobs = bgjob.New(bgjob.Options{Report: func(agent, label, text string, more bool) error {
		return mgr.Report(agent, label, text, more || tasksWork(agent))
	}})
	mgr.SetBackground(func(path string) int { return len(jobs.Running(path)) })
	closeLog := closeAudit
	closeAudit = func() error {
		jobs.Close() // with the screen: no command outlives it
		return closeLog()
	}
	impl := &busImpl{d: bd, mgr: mgr, audit: backend.(*orchBackend).audit.get, tasks: tasks, jobs: jobs}
	if channels = screenChannels(bd, mgr); channels != nil {
		impl.channels = channels // only when set: a nil *channel.Service in the interface would not be nil
	}
	bus = impl
	// /stop on an agent that only waits for its commands ends them.
	stopJobs = func(path string) int {
		ids := jobs.StopAll(path)
		n := len(ids)
		if n > 0 {
			// No report comes: what the agent owed another agent for it
			// stops waiting, unless a task of the agent still works.
			mgr.BackgroundStopped(path, tasksWork(path), orchestrator.BackgroundByUser)
			// The agent learns of it in its next turn, and no turn starts.
			_ = mgr.Aside(path, "O usuário encerrou com /stop, antes de terminar, o(s) comando(s) em segundo plano que você tinha iniciado: "+strings.Join(ids, ", ")+
				". Não há resultado deles e nenhum relatório vai chegar. Não os inicie de novo por conta própria; se o que você faz agora dependia deles, diga isso.")
			_ = mgr.Note(path, fmt.Sprintf("%d comando(s) em segundo plano encerrado(s) por você com /stop; o agente não recebe relatório deles e fica sabendo no próximo turno", n))
		}
		return n
	}
	return mgr, agents, tasks, channels, stopJobs, closeAudit
}

// managerOptions configures the screen's Manager: failures are described
// as ui.DescribeRunError does, advice included.
func managerOptions(backend orchestrator.Backend, agents orchestrator.DefSource) orchestrator.Options {
	return orchestrator.Options{Backend: backend, Agents: agents, DescribeErr: describeTurnErr}
}

// agentMover is the Manager's Options.Mover: MoveAgent over d (whose output
// is held while the screen is up). The Manager releases the agent before
// calling it; its errors keep MoveAgent's texts.
func agentMover(d Deps) func(path, toSpace string) (string, error) {
	return func(path, toSpace string) (string, error) {
		return MoveAgent(d, path, toSpace)
	}
}

// describeTurnErr is ui.DescribeRunError without the "erro: " prefix of a
// plain error: the screen already marks the line as an error.
func describeTurnErr(err error) string {
	return strings.TrimPrefix(ui.DescribeRunError(err, false), "erro: ")
}

// claudeProcs is the claude process gauge over mgr; nil (gauge hidden)
// without a Manager.
func claudeProcs(mgr *orchestrator.Manager) func() int {
	if mgr == nil {
		return nil
	}
	return mgr.OpenRunners
}

// tuiOptions builds the screen options over Deps.
func tuiOptions(d Deps) tui.Options {
	return tui.Options{
		Version:     buildVersion(readBuildInfo),
		CreateAgent: screenCreateAgent(d),
		Skills:      func(path string) skills.Catalog { return agentSkills(d, path) },
		CreateSpace: screenCreateSpace(d),
		Order:       loadOrder(d),
		SaveOrder:   saveOrder(d),
		Models:      screenModels(d),
		MCPServers:  screenMCPServers(d),
		ModelNote:   screenModelNote(d),
		AgentNotes:  screenNotes(d.Sessions),
		Providers:   screenProviders{d: d},
		Usage:       screenUsage(d),
		UsageStamp:  d.usageStore().Stamp,
		MemoryMB:    memoryMB,
		// VERONICA_NO_ANIM set to anything but blanks keeps the mascot still.
		NoAnimation: strings.TrimSpace(d.getenv()("VERONICA_NO_ANIM")) != "",
	}
}

// readBuildInfo is the build information of the binary (a seam for tests).
var readBuildInfo = debug.ReadBuildInfo

// pseudoVersion matches a Go pseudo-version ("v0.0.0-20261129123456-
// 11afe56abcde", optionally after a pre-release and with "+dirty" or
// "+incompatible"), which the toolchain stamps on a build from a git
// checkout; group 1 is the commit hash, group 2 the build suffix.
var pseudoVersion = regexp.MustCompile(`^v\d+\.\d+\.\d+-(?:[0-9A-Za-z.-]+\.)?\d{14}-([0-9a-f]{12})(\+dirty|\+incompatible)?$`)

// maxVersionCells caps the version shown in the header.
const maxVersionCells = 16

// buildVersion is the version shown on the screen, in at most
// maxVersionCells cells: a tagged module version as it is; for a
// pseudo-version (a build from a git checkout) the 7-char commit hash, with
// "-dirty" when the tree was modified; for a development build ("(devel)"
// or none) the short VCS revision when the build recorded one; "" otherwise.
func buildVersion(read func() (*debug.BuildInfo, bool)) string {
	info, ok := read()
	if !ok || info == nil {
		return ""
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		if m := pseudoVersion.FindStringSubmatch(v); m != nil {
			short := m[1][:7]
			if m[2] == "+dirty" {
				short += "-dirty"
			}
			return short
		}
		if r := []rune(v); len(r) > maxVersionCells {
			v = string(r[:maxVersionCells-1]) + "…"
		}
		return v
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && s.Value != "" {
			return s.Value[:min(7, len(s.Value))]
		}
	}
	return ""
}

// memoryMB is the memory the Go runtime got from the OS, in MB.
func memoryMB() int {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return int((ms.Sys + (1<<20 - 1)) >> 20)
}

// screenCreateAgent is the screen's Options.CreateAgent: the checks of
// `agent new` (buildAgentDefinition), then the save. As in the terminal the
// "already exists" check and the save are not atomic.
func screenCreateAgent(d Deps) func(agentdef.Definition) error {
	return func(in agentdef.Definition) error {
		def, err := buildAgentDefinition(d, in)
		if err != nil {
			return err
		}
		return d.Agents.Save(def)
	}
}

// screenMCPServers is the screen's Options.MCPServers: the accounts in
// mcp.yaml. An unreadable file lists none, so /edit keeps the agent's mcp.
func screenMCPServers(d Deps) func() []tui.MCPServer {
	return func() []tui.MCPServer {
		if d.MCP == nil {
			return nil
		}
		list, err := mcpAccounts(d.MCP.Servers)
		if err != nil {
			return nil
		}
		return list
	}
}

// screenCreateSpace is the screen's Options.CreateSpace: the checks of
// `space new` (buildSpace), then the creation.
func screenCreateSpace(d Deps) func(agentdef.Space) error {
	return func(in agentdef.Space) error {
		sp, err := buildSpace(d, in)
		if err != nil {
			return err
		}
		if err := d.Agents.CreateSpace(sp); err != nil {
			if errors.Is(err, agentdef.ErrSpaceExists) {
				return tui.FieldError{Field: tui.FieldPath, Msg: fmt.Sprintf("o espaço %q já existe", sp.Path)}
			}
			return err
		}
		return nil
	}
}

// defaultModelFirst moves the configured default model to the top when the
// list starts on an account paid per use, so /new does not preselect the most
// expensive model.
func defaultModelFirst(d Deps, all []providers.ModelChoice) []providers.ModelChoice {
	if len(all) == 0 || all[0].Kind != providers.KindAPI {
		return all
	}
	model := d.Config.DefaultModel
	if model == "" {
		model = config.DefaultModel
	}
	i := slices.IndexFunc(all, func(c providers.ModelChoice) bool {
		return c.Provider == all[0].Provider && c.Model == model
	})
	if i <= 0 {
		return all
	}
	out := append([]providers.ModelChoice{all[i]}, all[:i]...)
	return append(out, all[i+1:]...)
}

// screenModels is the screen's Options.Models: the catalog of the account
// registry (empty without one). Without a claude
// program (found as claudePreflight finds it) the choices that can run
// here (api) come first, so the form starts on one of them, as `agent new`
// defaults to the API key then.
func screenModels(d Deps) func() []providers.ModelChoice {
	return func() []providers.ModelChoice {
		reg := d.registry()
		if reg == nil {
			reg = emptyRegistry
		}
		all := defaultAccountFirst(reg, reg.Catalog())
		if hasClaude(d) {
			return defaultModelFirst(d, all)
		}
		out := make([]providers.ModelChoice, 0, len(all))
		for _, c := range all {
			if c.Kind != providers.KindClaudeCode {
				out = append(out, c)
			}
		}
		for _, c := range all {
			if c.Kind == providers.KindClaudeCode {
				out = append(out, c)
			}
		}
		return defaultModelFirst(d, out)
	}
}

// defaultAccountFirst moves the choices of each kind's default account (the
// one the user marked, else the first) to the start of that kind's
// choices, so a new agent's form starts on it. The rest keeps its order.
func defaultAccountFirst(reg *providers.Registry, all []providers.ModelChoice) []providers.ModelChoice {
	out := append([]providers.ModelChoice(nil), all...)
	for _, k := range []providers.Kind{providers.KindClaudeCode, providers.KindAPI} {
		def := reg.Default(k).ID
		first := slices.IndexFunc(out, func(c providers.ModelChoice) bool { return c.Kind == k })
		if first < 0 {
			continue
		}
		var mine, others []providers.ModelChoice
		for i, c := range out {
			if i >= first && c.Kind == k && c.Provider == def {
				mine = append(mine, c)
			} else {
				others = append(others, c)
			}
		}
		out = append(append(append([]providers.ModelChoice(nil), others[:first]...), mine...), others[first:]...)
	}
	return out
}

// claudeMissingNote is the note of a claude-code choice without the program.
const claudeMissingNote = "precisa do programa claude no PATH"

// noKeyNote is the note of a choice of a user api account without a key.
const noKeyNote = "sem chave; aperte k em /providers"

// screenModelNote is the screen's Options.ModelNote: a claude-code choice
// needs the claude program; a user api account needs its key (a read-only
// key store counts as none: its keys may not be usable).
func screenModelNote(d Deps) func(providers.ModelChoice) string {
	return func(c providers.ModelChoice) string {
		switch c.Kind {
		case providers.KindClaudeCode:
			if !hasClaude(d) {
				return claudeMissingNote
			}
		case providers.KindAPI:
			reg := d.registry()
			if reg == nil {
				return ""
			}
			a, ok := reg.Get(c.Provider)
			if !ok {
				return ""
			}
			if st := d.secrets(); st.ReadOnly() != nil || !st.Has(a.ID) {
				return noKeyNote
			}
		}
		return ""
	}
}

// hasClaude reports whether the claude program is found, honoring
// VERONICA_CLAUDE_PATH like claudePreflight.
func hasClaude(d Deps) bool {
	_, err := claudecode.FindBinary(d.getenv(), d.lookPath())
	return err == nil
}

func runTUI(d Deps) func(ctx context.Context, m tea.Model) (tea.Model, error) {
	if d.RunTUI != nil {
		return d.RunTUI
	}
	return func(ctx context.Context, m tea.Model) (tea.Model, error) {
		opts := []tea.ProgramOption{tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithContext(ctx)}
		if s, ok := m.(interface{ UseTerminalCursor() *tui.Cursor }); ok {
			opts = append(opts, tea.WithOutput(tui.NewCursorOutput(os.Stdout, s.UseTerminalCursor())))
		}
		return tea.NewProgram(m, opts...).Run()
	}
}

func isTerminal(d Deps) bool {
	if d.IsTerminal != nil {
		return d.IsTerminal()
	}
	return allTerminals(os.Stdin, os.Stdout)
}

// allTerminals reports whether every file is a terminal. Being a character
// device is not enough: /dev/null is one too.
func allTerminals(files ...*os.File) bool {
	for _, f := range files {
		if !term.IsTerminal(f.Fd()) {
			return false
		}
	}
	return true
}

// lockedBuffer collects writes from any goroutine until flushed.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// flushTo writes what was collected to w and empties the buffer.
func (b *lockedBuffer) flushTo(w io.Writer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, _ = b.buf.WriteTo(w)
}

// screenProviders is the screen's Options.Providers: the account registry
// of d (no account, read-only, without one), the login
// check of ProviderCheck and the agents of d.Agents.
type screenProviders struct{ d Deps }

var _ tui.ProviderManager = screenProviders{}

// errNoRegistry refuses a change when veronica has no account file.
var errNoRegistry = errors.New("as contas não podem ser alteradas: arquivo de contas não configurado")

// read is the registry to read: d's, else an empty one.
func (p screenProviders) read() *providers.Registry {
	if reg := p.d.registry(); reg != nil {
		return reg
	}
	return emptyRegistry
}

func (p screenProviders) List() []providers.Account { return p.read().List() }

// Add saves a new account and, with apiKey, its key. Its refusals name the
// form field they belong to (tui.FieldError), anything else (a read-only
// registry or key store, a write error) is a general error. A folder shared
// with another account, or with the program's own folder (~/.claude,
// ~/.codex) while an account of the kind already uses it, is refused: two
// accounts never share a login folder. The key is checked before the
// registry is touched; when it cannot be stored, the account just added is
// removed again. No error holds the key.
func (p screenProviders) Add(a providers.Account, apiKey string) error {
	reg := p.d.registry()
	if reg == nil {
		return errNoRegistry
	}
	var st *secrets.Store
	key := strings.TrimSpace(apiKey)
	switch {
	case key == "" && a.Kind == providers.KindAPI:
		return tui.FieldError{Field: tui.FieldAPIKey, Msg: "informe a chave"}
	case key != "" && a.Kind != providers.KindAPI && a.Kind != providers.KindCodex:
		return tui.FieldError{Field: tui.FieldAPIKey, Msg: "esta conta usa login e não guarda chave"}
	case key != "":
		st = p.d.secrets()
		if err := st.ReadOnly(); err != nil {
			return keysReadOnly("gravadas", err)
		}
		if _, err := secrets.CheckKey(key); err != nil {
			return keyFieldErr(err)
		}
	}
	if err := p.checkHome(reg, a); err != nil {
		return err
	}
	if _, taken := reg.Get(a.ID); key == "" && !taken {
		// A key left behind for this id (a crash, a failed delete) is
		// never inherited by a new account added without one.
		if old := p.d.secrets(); old.Has(a.ID) {
			if err := old.Delete(a.ID); err != nil {
				return errors.New("uma chave antiga deste id ficou guardada e não pôde ser apagada; corrija o secrets.yaml ou use outro id")
			}
		}
	}
	if err := reg.Add(a); err != nil {
		var fe providers.FieldErr
		if errors.As(err, &fe) {
			return tui.FieldError{Field: accountFields[fe.Field], Msg: fe.Msg}
		}
		return err
	}
	if st == nil {
		return nil
	}
	if err := st.Set(a.ID, key); err != nil {
		msg := "a chave não foi gravada; a conta não foi adicionada: " + oneLineErr(err)
		if rerr := reg.Remove(a.ID); rerr != nil {
			msg = "a chave não foi gravada e a conta não pôde ser desfeita: " + oneLineErr(err) + "; " + oneLineErr(rerr)
		}
		return errors.New(msg)
	}
	return nil
}

// keysReadOnly is the refusal of a key change while the key store cannot
// be written; what says what could not be done ("gravadas", "alteradas").
func keysReadOnly(what string, err error) error {
	return fmt.Errorf("as chaves não podem ser %s: %s", what, oneLineErr(err))
}

// keyFieldErr shows a refusal of the key store beside the key field; its
// texts are fixed and never hold the key.
func keyFieldErr(err error) error {
	var ke secrets.KeyError
	if errors.As(err, &ke) {
		return tui.FieldError{Field: tui.FieldAPIKey, Msg: ke.Msg}
	}
	return err
}

// oneLineErr is err's text, sanitized to one line.
func oneLineErr(err error) string { return ui.SafeText(strings.Join(strings.Fields(err.Error()), " ")) }

// SetKey replaces the key of a user account: an api account needs one, an
// empty key removes a codex account's. Login (claude-code) accounts and the
// built-in api account (whose key comes from the environment) are refused.
func (p screenProviders) SetKey(id, key string) error {
	a, ok := p.read().Get(id)
	switch {
	case !ok:
		return errors.New("a conta não existe mais")
	case a.Kind == providers.KindClaudeCode:
		return errors.New("esta conta usa login; adicione uma conta com chave de API")
	case a.Kind != providers.KindAPI && a.Kind != providers.KindCodex:
		return errors.New("esta conta não usa chave")
	}
	st := p.d.secrets()
	if err := st.ReadOnly(); err != nil {
		return keysReadOnly("alteradas", err)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		if a.Kind == providers.KindAPI {
			return tui.FieldError{Field: tui.FieldAPIKey, Msg: "informe a chave"}
		}
		return st.Delete(id)
	}
	if _, err := secrets.CheckKey(key); err != nil {
		return keyFieldErr(err)
	}
	return keyFieldErr(st.Set(id, key))
}

// KeyHint is the shown part of the account's stored key ("" without one).
func (p screenProviders) KeyHint(id string) string { return p.d.secrets().Hint(id) }

// KeysReadOnly says why keys cannot be changed (nil when they can).
func (p screenProviders) KeysReadOnly() error {
	if err := p.d.secrets().ReadOnly(); err != nil {
		return errors.New(oneLineErr(err))
	}
	return nil
}

// accountFields maps providers.FieldErr fields to the add form's.
var accountFields = map[string]string{
	"id": tui.FieldID, "kind": tui.FieldKind, "label": tui.FieldLabel,
	"home": tui.FieldHome, "models": tui.FieldModels,
}

// programHome is the program's own folder of kind k under the user's
// HOME, or "" when unknown.
func (p screenProviders) programHome(k providers.Kind) string {
	h := p.d.getenv()("HOME")
	if h == "" {
		return ""
	}
	switch k {
	case providers.KindClaudeCode:
		return filepath.Join(h, ".claude")
	case providers.KindCodex:
		return filepath.Join(h, ".codex")
	}
	return ""
}

// checkHome refuses a folder of a new account that another account uses:
// an empty one (the program's folder) when an account of the kind already
// runs there (one without folder), the program's
// folder itself (same reason; for a kind with no account yet it is only
// spelled out), or another account's folder.
func (p screenProviders) checkHome(reg *providers.Registry, a providers.Account) error {
	if a.Kind != providers.KindClaudeCode && a.Kind != providers.KindCodex {
		return nil // refused by the registry, on its field
	}
	usesDefault := false
	for _, e := range reg.List() {
		if e.Kind == a.Kind && e.Home == "" {
			usesDefault = true
		}
	}
	home := ""
	if a.Home != "" && filepath.IsAbs(a.Home) {
		home = filepath.Clean(a.Home)
	}
	switch {
	case a.Home == "" && usesDefault:
		return tui.FieldError{Field: tui.FieldHome, Msg: "informe uma pasta só desta conta: a pasta padrão do programa já é de outra conta"}
	case home != "" && home == p.programHome(a.Kind):
		return tui.FieldError{Field: tui.FieldHome, Msg: "a pasta padrão do programa não pode ser a pasta de uma conta adicional; use outra"}
	}
	if home == "" {
		return nil
	}
	for _, e := range reg.List() {
		if e.Home != "" && filepath.Clean(e.Home) == home {
			return tui.FieldError{Field: tui.FieldHome, Msg: fmt.Sprintf("a pasta já é da conta %s", ui.SafeText(e.Label))}
		}
	}
	return nil
}

// errBrokenAgents refuses a removal while an agent file hides its account.
var errBrokenAgents = errors.New("há arquivos de agente com problema; corrija antes de remover")

// Remove deletes an account no agent runs on, then its stored key; when
// the agents cannot be counted nothing is removed.
func (p screenProviders) Remove(id string) error {
	reg := p.d.registry()
	if reg == nil {
		return errNoRegistry
	}
	switch n := p.InUseBy(id); {
	case n == tui.InUseListFailed:
		return errors.New("não foi possível listar os agentes; nada foi removido")
	case n == tui.InUseBrokenFiles:
		return errBrokenAgents
	case n > 0:
		agents := "agentes"
		if n == 1 {
			agents = "agente"
		}
		return fmt.Errorf("a conta %q é usada por %d %s", id, n, agents)
	}
	a, _ := reg.Get(id)
	if err := reg.Remove(id); err != nil {
		return err
	}
	// The key goes after the account: a key left behind is only a warning.
	st := p.d.secrets()
	keyed := (a.Kind == providers.KindAPI || a.Kind == providers.KindCodex)
	if keyed && st.ReadOnly() != nil {
		// A read-only store loaded no keys: whether one stays is unknown.
		return tui.RemoveWarning("o arquivo de chaves está somente leitura; a chave da conta pode continuar em secrets.yaml")
	}
	if st.Has(id) {
		if err := st.Delete(id); err != nil {
			return tui.RemoveWarning("a chave da conta não foi apagada: " + oneLineErr(err))
		}
	}
	return nil
}

func (p screenProviders) Rename(id, label string) error {
	reg := p.d.registry()
	if reg == nil {
		return errNoRegistry
	}
	return reg.Rename(id, label)
}

func (p screenProviders) SetDefault(id string) error {
	reg := p.d.registry()
	if reg == nil {
		return errNoRegistry
	}
	return reg.SetDefault(id)
}

// Check is ProviderCheck of the account.
func (p screenProviders) Check(ctx context.Context, id string) tui.ProviderStatus {
	a, ok := p.read().Get(id)
	if !ok {
		return tui.ProviderStatus{State: string(StateError), Detail: "a conta não existe mais"}
	}
	st := ProviderCheck(ctx, p.d, a)
	return tui.ProviderStatus{State: string(st.State), Detail: st.Detail, Email: st.Email}
}

// InUseBy counts the agents whose account (their provider, or the default
// account of their kind) is id. A file that failed to load still counts
// when its YAML names the account; when some file cannot be read that way
// the count is tui.InUseBrokenFiles, and tui.InUseListFailed when the
// agents cannot be listed.
func (p screenProviders) InUseBy(id string) int {
	defs, problems, err := p.d.Agents.List()
	if err != nil {
		return tui.InUseListFailed
	}
	reg := p.read()
	defaults := map[string]string{}
	uses := func(provider, backend string) bool {
		if provider == "" {
			if backend == "" {
				backend = agentdef.BackendAPI
			}
			if _, ok := defaults[backend]; !ok {
				defaults[backend] = reg.Default(providers.Kind(backend)).ID
			}
			provider = defaults[backend]
		}
		return provider == id
	}
	n := 0
	for _, def := range defs {
		if uses(def.Provider, def.EffectiveBackend()) {
			n++
		}
	}
	for _, perr := range problems {
		provider, backend, ok := p.brokenAccount(perr)
		if !ok {
			return tui.InUseBrokenFiles
		}
		if uses(provider, backend) {
			n++
		}
	}
	return n
}

// brokenAccount reads the provider and backend of an agent file that
// failed to load; ok is false when they cannot be told.
func (p screenProviders) brokenAccount(perr error) (provider, backend string, ok bool) {
	var le *agentdef.LoadError
	if !errors.As(perr, &le) {
		return "", "", false
	}
	f, err := p.d.Agents.File(le.Name)
	if err != nil {
		return "", "", false
	}
	data, err := os.ReadFile(f)
	if err != nil {
		return "", "", false
	}
	var raw struct {
		Provider string `yaml:"provider"`
		Backend  string `yaml:"backend"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return "", "", false
	}
	return raw.Provider, raw.Backend, true
}

// NewHome is <base>/accounts/<id>, base being the folder of the account
// file; "" when there is none.
func (p screenProviders) NewHome(id string) string {
	path := p.d.Config.ProvidersPath
	if path == "" || !providers.ValidID(id) {
		return ""
	}
	base, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return ""
	}
	return filepath.Join(base, "accounts", id)
}

// Models is the registry's merged model list of the account (nil when
// there is no such account).
func (p screenProviders) Models(id string) []providers.ModelEntry {
	es, _ := p.read().Models(id)
	return es
}

// SetModelsEnabled is the registry's SetEnabled: only the given models
// change, and disabled ids no longer listed are kept. Its refusals are
// shown on the models form's field.
func (p screenProviders) SetModelsEnabled(id string, enabled map[string]bool) error {
	reg := p.d.registry()
	if reg == nil {
		return errNoRegistry
	}
	if err := reg.SetEnabled(id, enabled); err != nil {
		var fe providers.FieldErr
		if errors.As(err, &fe) {
			msg := fe.Msg
			if msg == providers.MsgUnknownModel {
				// The form was opened on a list that has changed since.
				msg = tui.ModelsListChanged
			}
			return tui.FieldError{Field: tui.FieldAccountModels, Msg: msg}
		}
		return err
	}
	return nil
}

// RefreshModels asks the provider for the account's models (ProviderModels)
// and stores them with the time now (UTC). Errors keep their short texts
// and leave the stored list as it was; a claude-code account, whose list is
// veronica's own, answers with ErrNoProviderList as a tui.RefreshInfo.
func (p screenProviders) RefreshModels(ctx context.Context, id string) (added, removed int, err error) {
	reg := p.d.registry()
	if reg == nil {
		return 0, 0, errNoRegistry
	}
	a, ok := reg.Get(id)
	if !ok {
		return 0, 0, errors.New("a conta não existe mais")
	}
	models, err := ProviderModels(ctx, p.d, a)
	if errors.Is(err, ErrNoProviderList) {
		return 0, 0, tui.RefreshInfo(err.Error())
	}
	if err != nil {
		return 0, 0, err
	}
	return reg.SetCatalog(id, models, time.Now().UTC())
}

// backgroundLost ends, when veronica opens, the wait of the answers held
// for a command in the background: no command survives a close. Called
// after the tasks told the chats what the close interrupted.
func backgroundLost(mgr *orchestrator.Manager, tasks *task.Service) {
	for _, sum := range mgr.List() {
		if sum.WaitsTask {
			mgr.BackgroundStopped(sum.Path, tasks != nil && tasks.Working(sum.Path), orchestrator.BackgroundLost)
		}
	}
}
