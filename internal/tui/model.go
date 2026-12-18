// Package tui is the interactive screen (Bubble Tea) over the orchestrator.
package tui

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/channel"
	"github.com/lucas-dev3/veronica/internal/llm"
	"github.com/lucas-dev3/veronica/internal/orchestrator"
	"github.com/lucas-dev3/veronica/internal/providers"
	"github.com/lucas-dev3/veronica/internal/skills"
	"github.com/lucas-dev3/veronica/internal/task"
	"github.com/lucas-dev3/veronica/internal/ui"
)

// Orchestrator is the part of *orchestrator.Manager the screen uses. Agents
// are identified by their path ("empresa/financeiro/contas"); a short name
// typed by the user goes through Resolve first.
type Orchestrator interface {
	List() []orchestrator.Summary
	Get(path string) (orchestrator.Snapshot, bool)
	Submit(path, input string) error
	Stop(path string) error
	Subscribe() (<-chan struct{}, func())
	ActiveCount() int
	Refresh() error
	History(path string) []llm.Message
	Close(ctx context.Context) error
	// Open opens the agent without a turn so its saved conversation can be
	// shown; it may run a preflight, so the screen calls it off Update.
	Open(path string) error
	// Resolve turns a short name or a path into the agent path; an
	// ambiguous short name wraps agentdef.ErrAmbiguous.
	Resolve(ref string) (string, error)
	// Move moves the agent into space toSpace ("" = loose) and returns its
	// new path; it closes handles and touches disk, so it runs off Update.
	Move(path, toSpace string) (string, error)
	// Problems lists the agent definition files that failed to load.
	Problems() []string
	// RecentRuns returns the newest n task history records, newest first.
	RecentRuns(n int) []orchestrator.RunRecord
	// RecentLines returns the newest n transcript lines of all agents,
	// newest last.
	RecentLines(n int) []orchestrator.AgentLine
	// Stats is the dashboard summary at now.
	Stats(now time.Time) orchestrator.Stats
	// StoreErr is the last task history error, or "".
	StoreErr() string
}

var _ Orchestrator = (*orchestrator.Manager)(nil)

// Options configures the screen. Nil funcs mean the item is not shown.
type Options struct {
	// StopBackground kills the commands the agent at path runs in the
	// background and returns how many; nil: /stop only stops turns.
	StopBackground func(path string) int
	// FixedAgent is the path of the agent that comes with the program and
	// cannot be edited, moved nor deleted; "" = none.
	FixedAgent string
	Version    string
	// Update finds and installs new versions; nil means none.
	// NoUpdateCheck keeps the screen from looking when it opens.
	Update        Updater
	NoUpdateCheck bool
	// Sound plays the end-of-run sounds; nil means none.
	Sound Sounder
	// CreateAgent checks and saves the agent of the /new form; the screen
	// calls it off Update. Errors to show next to a field are FieldErrors
	// (several joined with errors.Join); any other error is shown on the
	// status line. Nil means /new is unavailable.
	CreateAgent func(agentdef.Definition) error
	// LoadAgent reads the saved definition of the agent at path (/edit).
	LoadAgent func(path string) (agentdef.Definition, error)
	// UpdateAgent checks and saves the new content of the agent at path
	// (the /edit form), moving or renaming it when its name or space
	// changed, and returns its (possibly new) path. The screen calls it off
	// Update; errors are shown as CreateAgent's are. Nil means /edit is
	// unavailable.
	UpdateAgent func(path string, def agentdef.Definition) (string, error)
	// SetModel gives the agent at path the account and the model of the
	// choice (/model); the zero choice gives the fixed agent back the model
	// it picks by itself. It takes effect on the next turn. The screen calls
	// it off Update. Nil means /model is unavailable.
	SetModel func(path string, c providers.ModelChoice) error
	// Order is the saved order of the tree (agents and spaces), read once at
	// the start.
	Order Order
	// SaveOrder saves the order after Shift+↑/↓ (or Alt+↑/↓) moved an agent or
	// a space. Nil means the order cannot be changed on this screen.
	SaveOrder func(Order) error
	// CreateSpace is CreateAgent for the /new space form. Nil means
	// /new space is unavailable.
	CreateSpace func(agentdef.Space) error
	// Skills lists the skills of the account of the agent at path, read when
	// its conversation opens and when "/name" is not a command. Nil: none.
	Skills func(path string) skills.Catalog
	// Models lists the provider/model choices of the /new form, read when
	// the form opens. Nil offers only "(padrão)", which leaves the agent's
	// provider, backend and model empty. No choice (nil or empty) from a
	// set Models means every model of every account is switched off: the
	// select says so and the form saves nothing.
	Models func() []providers.ModelChoice
	// MCPServers lists the registered MCP accounts, read when
	// the agent form opens. Nil or none: the form has no MCP field and
	// /edit keeps the agent's mcp as saved.
	MCPServers func() []MCPServer
	// AgentNotes counts the notes the agent at path keeps in its memory
	// and how many of them are essential, for the Memória box of the chat.
	// It is called at every draw: it must be cheap. Nil: the box says
	// nothing about notes.
	AgentNotes func(path string) (total, essential int)
	// ModelNote says why a choice of Models cannot run on this machine
	// ("" when it can), e.g. its program is missing. The form starts on the
	// first choice without a note and shows the note of the chosen one under
	// the select. Nil means every choice can run.
	ModelNote func(providers.ModelChoice) string
	// DeleteAgent removes the definition of the agent at path and, with
	// history, its conversation; the screen calls it off Update after the
	// user confirmed. Nil means /delete is unavailable.
	DeleteAgent func(path string, history bool) error
	// ClearHistory removes the conversation of the agent at path, keeping
	// its definition; the screen calls it off Update after the user
	// confirmed. Nil means /clear is unavailable.
	ClearHistory func(path string) error
	// EditSpace, RenameSpace and DeleteSpace are /space edit, rename and
	// delete; EditFlow is /flow edit. Nil means the command is unavailable.
	EditSpace   func(path string) (EditSession, error)
	RenameSpace func(path, newName string) (newPath string, err error)
	DeleteSpace func(path string) error
	EditFlow    func(name string) (EditSession, error)
	// Channels serves the channels: the # rows of the panel, their rooms
	// and their form. Nil means they are unavailable.
	Channels ChannelAPI
	// Tasks serves the tasks the agents started beside their chats: the
	// rows under each agent on the panel and the page of one. nil: none.
	Tasks TaskAPI
	// Spaces lists the spaces with their descriptions; it is read on every
	// reload of the list (not per frame). Nil means the tree is derived
	// from the agents' spaces only, without empty spaces or descriptions.
	Spaces      func() []SpaceInfo
	MemoryMB    func() int // veronica memory in MB
	ClaudeProcs func() int // number of running claude processes
	// Clock is the time source of the screen (elapsed times, the dashboard
	// clock and stats); nil means time.Now.
	Clock func() time.Time
	// Providers manages the provider accounts of the /providers page. Nil
	// means /providers is unavailable.
	Providers ProviderManager
	// MCP manages the external MCP servers of the /mcp page. Nil means
	// /mcp is unavailable.
	MCP MCPManager
	// Voice is the local dictation (holding space or Ctrl+R in a conversation,
	// /voice). Nil
	// means it is unavailable.
	Voice Voice
	// NoAnimation keeps the mascot still on its first idle frame and never
	// schedules a mascot tick (VERONICA_NO_ANIM).
	NoAnimation bool
	// Flows serves the flows and their runs (/flows, /flow …). Nil means
	// the flows are unavailable: the flow commands say so.
	Flows FlowAPI
	// Usage reads the data of the /usage page, opened on the account of
	// agent ("" = none); the screen calls it when the page opens and when
	// UsageStamp changes. Nil means /usage is unavailable.
	Usage func(agent string) UsageData
	// UsageStamp changes when the usage files change; it is read on every
	// orchestrator change while the page is shown. Nil: the page is read
	// only when it opens.
	UsageStamp func() string
}

// viewMode is the main view of the screen: the agent list, the
// conversation with one agent (/chat) or a form (/new, /new space).
type viewMode int

const (
	modeList viewMode = iota
	modeChat
	modeForm
)

// maxProblemRunes caps the notice about broken agent definition files.
const maxProblemRunes = 200

// maxInputRunes caps the command line and maxChatRunes a message of the
// conversation; longer input is cut with a notice.
const (
	maxInputRunes = 4000
	maxChatRunes  = 20000
)

// pane is the full-screen page shown in modeList. paneAgents is no page:
// the main view (the dashboard, or the compact agent list on a small
// window). Every other pane is opened by its command and Esc goes back to
// paneAgents; while one is open the dashboard is not shown, so its ticks
// stop (see useDashboard) and start again when Esc closes the page.
type pane int

const (
	paneAgents    pane = iota // the main view
	paneRuns                  // /runs: Execuções
	paneLogs                  // /logs [agente]
	paneHelp                  // /help: Ajuda
	paneSpaces                // /spaces
	paneProviders             // /providers
	paneFlows                 // /flows
	paneFlowRun               // the page of one flow run; Esc goes back to flowBack
	paneFlowShow              // /flow show <fluxo>
	paneFlowNew               // /flow new: description, preview and adjustments
	paneUsage                 // /usage: limits and usage by account
	paneMCP                   // /mcp: the external MCP servers
	paneVoice                 // /voice: the dictation
	paneUpdate                // /update, or the question about a new version
	paneChannel               // the room of one channel (chanName)
	paneTask                  // the page of one task of an agent (taskID)
)

// CloseErr returns the error of Orchestrator.Close run by /quit, if any.
func (m *model) CloseErr() error { return m.closeErr }

// CloseError returns the error of the Close run by /quit in the final model
// returned by the program (the alt screen hides the status line showing it
// once the program ends). It is nil when m reports none.
func CloseError(m tea.Model) error {
	if c, ok := m.(interface{ CloseErr() error }); ok {
		return c.CloseErr()
	}
	return nil
}

// closedMsg carries the result of Orchestrator.Close during /quit.
type closedMsg struct{ err error }

// closeTimeout bounds how long /quit waits for the agents to stop.
const closeTimeout = 10 * time.Second

// changedMsg tells the model the orchestrator state changed.
type changedMsg struct{}

// tickMsg refreshes elapsed times while some agent is active.
type tickMsg struct{}

const tickEvery = time.Second

// clockTickMsg refreshes the dashboard clock and its sampled data.
type clockTickMsg struct{}

const clockEvery = time.Second

// animMsg advances the activity spinner of the working agents.
type animMsg struct{}

const animEvery = 120 * time.Millisecond

// mascotTickMsg advances the mascot animation.
type mascotTickMsg struct{}

// Mascot frame intervals: the idle loop and the busy sets (working,
// celebrate, alert).
const (
	mascotIdleEvery = 250 * time.Millisecond
	mascotBusyEvery = 125 * time.Millisecond
)

// mascotEventLoops is how many times a one-shot set (celebrate, alert)
// plays its frames: 2 x 8 frames at 125 ms, about 2 s.
const mascotEventLoops = 2

// mascotAnim is the state of the mascot animation. Its methods are pure,
// so the frame shown is a function of the samples and ticks seen.
type mascotAnim struct {
	working bool      // some agent is working (last sample)
	n       int       // ticks of the loop sets
	event   mascotSet // setCelebrate or setAlert while left > 0
	left    int       // ticks left of the event
	sampled bool      // done/failed hold a previous sample
	// Runs24.Done and Runs24.Failed of the previous sample.
	done, failed int
}

// observe takes a sample: working chooses the loop set, and an increase of
// failed (first) or done over the previous sample starts the alert or the
// celebration, only while the mascot is shown; a done never cuts an alert
// still playing. Hidden, the counters still move and an event playing is
// dropped, so nothing stale plays when the mascot shows again. The first
// sample only sets the counters; a decrease (the 24h window rolling)
// starts nothing.
func (a mascotAnim) observe(done, failed int, working, shown bool) mascotAnim {
	a.working = working
	if !shown {
		a.left = 0
	}
	if a.sampled && shown {
		alerting := a.event == setAlert && a.left > 0
		switch {
		case failed > a.failed:
			a.event, a.left = setAlert, mascotEventLoops*mascotFrames(setAlert)
		case done > a.done && !alerting:
			a.event, a.left = setCelebrate, mascotEventLoops*mascotFrames(setCelebrate)
		}
	}
	a.sampled, a.done, a.failed = true, done, failed
	return a
}

// step advances one tick; a finished event gives way to the loop set.
func (a mascotAnim) step() mascotAnim {
	a.n++
	if a.left > 0 {
		a.left--
	}
	return a
}

// frame is the set and frame shown (frameFor of the state and counters).
func (a mascotAnim) frame() (mascotSet, int) {
	if a.left > 0 {
		k := mascotFrames(a.event)
		return a.event, (mascotEventLoops*k - a.left) % k
	}
	if a.working {
		return setWorking, a.n % mascotFrames(setWorking)
	}
	return setIdle, a.n % mascotFrames(setIdle)
}

// interval is the time to the next frame: fast unless idle.
func (a mascotAnim) interval() time.Duration {
	if s, _ := a.frame(); s != setIdle {
		return mascotBusyEvery
	}
	return mascotIdleEvery
}

// Sizes of the dashboard samples of the task history and of the logs: as
// many rows as their boxes can hold on a tall screen. View shows only what
// fits, so the cost per frame follows the box height, not these caps.
const (
	dashRecentRuns  = 30
	dashRecentLines = 40
)

// subscription is shared by model copies so the channel is created once.
type subscription struct {
	ch    <-chan struct{}
	unsub func()
	once  sync.Once
}

// release unsubscribes; later calls (and a nil s) do nothing.
func (s *subscription) release() {
	if s != nil {
		s.once.Do(s.unsub)
	}
}

// Release unsubscribes the screen m from its Orchestrator. /quit already
// does it; call Release after the program ends, whatever the outcome
// (error, cancelled context), so nothing is left subscribed. It is safe to
// call more than once, after /quit, and with nil or another model.
func Release(m tea.Model) {
	if mm, ok := m.(*model); ok && mm != nil {
		mm.release()
	}
}

// release unsubscribes from the Orchestrator and the FlowAPI.
func (m *model) release() {
	m.sub.release()
	m.flowSub.release()
	m.chanSub.release()
	m.taskSub.release()
	m.cancelFlowCtx()
}

type model struct {
	o    Orchestrator
	opts Options
	th   theme
	// mascot is the pre-rendered wizard of the dashboard, built once here.
	mascot mascot
	sub    *subscription
	now    func() time.Time

	mode viewMode
	chat string // agent path of the conversation view (modeChat)

	// The conversation: the blocks of the saved messages shown (sampled per
	// agent and per Snapshot.HistoryLoaded; histLoaded < 0 means not
	// fetched) and of this session's lines (from the snapshot on reload).
	histBlocks []chatBlock
	liveBlocks []chatBlock
	histLoaded int
	// foldsOpen is Ctrl+O: every folded run shows its details; foldFlip are
	// the runs of this conversation clicked since, which are the other way.
	foldsOpen bool
	foldFlip  map[string]bool
	// md caches the rendered Markdown of the messages; chatRows the laid
	// out rows of each block (chatBuilds counts the layouts, a test seam).
	md         *mdCache
	chatRows   map[string]*chatRowEntry
	chatBuilds int
	// chatOff is how many rows the conversation is scrolled up from its
	// end (0: following the end); chatNew counts the rows that arrived
	// since. chatLastAbs (-1: none) and chatLastRows are the newest live
	// block and its rows at width chatLiveW when last counted, and
	// chatMarkTotal the snapshot's LinesTotal then.
	chatOff, chatNew        int
	chatSelect              chatSel // the text marked with the mouse
	chatLiveW, chatLastRows int
	chatLastAbs             int64
	chatMarkTotal           uint64
	pane                    pane

	width, height int
	sized         bool

	list   []orchestrator.Summary // agents in tree order
	rows   []treeRow              // the tree: space headers and agents
	spaces []spaceStat            // spaces with their counts (/spaces)
	// sel is the selected agent (index in list), or -1 when the space
	// header selHdr is selected (see treeRow.key). With nothing to select
	// sel is 0 and selectedPath reports no agent.
	sel    int
	selHdr string
	// collapsed are the groups folded in the table, by header key (space
	// path); kept in memory across reloads.
	collapsed map[string]bool
	snap      orchestrator.Snapshot // snapshot of the selected agent
	has       bool                  // snap is valid

	memMB, procs int

	input     []rune
	recall    int    // sent message on the input, counted back; 0 = the draft
	draft     []rune // the text typed before recalling
	older     []rune // that draft, once a recalled message was edited
	laid      rowCache
	drafts    map[string]string // unsent text of the conversations left
	goalCol   int               // column Up and Down keep, plus 1; 0 = none
	sideOff   bool              // the right column of the conversation is hidden
	dashOff   bool              // the logs and results of the dashboard are hidden
	term      *Cursor           // the terminal cursor; nil draws "▏" instead
	status    string            // last message shown above the command line
	statusErr bool
	// statusSeq numbers the notices and statusArmed is the last one whose
	// expiry was scheduled by statusTick (a seam for tests).
	statusSeq, statusArmed int
	statusTick             func(time.Duration, int) tea.Cmd
	chimeTick              func(tea.Msg) tea.Cmd // seam: the settle timer of the sound
	chimes                 chimeState
	upd                    updateState // see update.go
	keys                   int         // keys pressed since the screen opened
	ticking                bool

	// Dashboard samples, refreshed by reload and the clock tick; View only
	// reads them.
	stats        orchestrator.Stats
	recentRuns   []orchestrator.RunRecord
	recentLines  []orchestrator.AgentLine
	storeErr     string
	clockTicking bool // a clockTickMsg is pending
	animTicking  bool // an animMsg is pending
	animFrame    int  // spinner frame of the working agents

	// Mascot animation: its state, whether a mascotTickMsg is pending and
	// the command scheduling one (a seam for tests).
	manim         mascotAnim
	mascotTicking bool
	mascotTick    func(time.Duration) tea.Cmd

	runs []runRow // finished runs of all agents, newest first (/runs page)

	moving bool // a /move is running; another one is refused

	// modelPick are the choices of the /model menu for the agent
	// modelPickFor (nil: not read); settingModel: a /model is running.
	modelPick    []providers.ModelChoice
	modelPickFor string
	settingModel bool

	// The open form (modeForm): what it creates, the model choices by
	// select value (agent form) and whether its save is running.
	form            *form
	formKind        formKind
	formBase        agentdef.Definition  // the edited agent as saved; zero in /new
	formModels      map[string][]formOpt // the model options by account (agent form)
	formProv        string               // the account formModels is showing
	formYAML        bool                 // Ctrl+Y: the YAML the other way round (yamlShown)
	formChoices     map[string]providers.ModelChoice
	editPath        string            // the agent the formEdit form changes
	helpChat        bool              // /help was asked inside a conversation
	helpRoom        bool              // /help was asked inside a channel's room
	back            int               // runes to the right of the prompt cursor
	order           Order             // the user's order of the tree
	askSpace        bool              // /new space waits for the name in the input
	creatingSpace   bool              // the space is being created
	confirmDel      string            // /delete asked about this agent and waits for the answer
	deleting        bool              // a delete is running
	confirmClear    string            // /clear asked about this agent and waits for the answer
	clearing        bool              // a clear is running
	confirmSpaceDel string            // /space delete waits for the answer
	modelNotes      map[string]string // Options.ModelNote by select value
	saving          bool

	// The /providers page: the accounts and their agent counts and default
	// badges (read on open and after a change), the login states and the
	// checks running (kept in memory; never read per frame), the selection,
	// the opening (provGen, so a late check of an earlier one is dropped),
	// the account whose removal waits for "y", whether a change is running
	// and the account of the rename form.
	provList     []providers.Account
	provInUse    map[string]int
	provDefault  map[string]bool
	provStates   map[string]ProviderStatus
	provChecking map[string]bool
	provSel      int
	provGen      int
	provConfirm  string
	provBusy     bool
	provFormID   string
	provSem      chan struct{} // slots of the checks running (maxParallelChecks)
	// The models of each account (read with the list, never per frame),
	// the accounts whose list is being refreshed, the label of the account
	// of the models form and the switches it opened with.
	provModels     map[string][]providers.ModelEntry
	provRefreshing map[string]bool
	provFormLabel  string
	provModelsWas  map[string]bool
	// provModelsStale says the models form's account was refreshed while
	// the form was open, so its list may be out of date.
	provModelsStale bool
	// provRefreshNote is the last refresh outcome that arrived while one of
	// the page's forms was open; it goes to the status line when the form
	// closes.
	provRefreshNote *provNote
	// provHints are the shown parts of the accounts' keys (KeyHint, read
	// with the list, never per frame); provFormKind is the kind of the
	// account of the key form.
	provHints    map[string]string
	provFormKind providers.Kind

	// The /mcp page: the servers (read on open and after a change), their
	// states and checks (never read per frame), the selection, the opening,
	// the server whose removal waits for "y", whether a change runs and the
	// login under way.
	mcpList     []string
	mcpServers  []MCPServer
	mcpRenaming string // the account the form renames; "" adds one
	mcpForm     string // mcpFormGrafana or mcpFormToken; "" the name form
	mcpTokenFor string // the account of the token form
	mcpNote     string // what the last rename could not update
	mcpStates   map[string]MCPStatus
	mcpChecking map[string]bool
	mcpSel      int
	// The catalog: the offer selected and whether it has the keyboard.
	mcpOffer     int
	mcpOnCatalog bool
	mcpGen       int
	mcpConfirm   string
	mcpBusy      bool
	mcpLogin     *mcpLoginRun
	mcpLoginSeq  int

	confirmQuit bool  // /quit asked "(s/n)" and waits for the answer
	closing     bool  // Close is running; the program quits when it returns
	closeErr    error // result of Close during /quit (see CloseError)

	// Slash menu: the selected suggestion and the first one shown. Both go
	// back to 0 whenever the input changes and are clamped on every use.
	sugSel, sugOff int
	// The skills of the conversation's agent, for the slash menu.
	chatSkills skills.Catalog

	// The flows (Options.Flows): the subscription, the copies refreshed on
	// each change notification and after each flow command (View reads only
	// these), the runs awaiting approval, the /flows selection, the flow of
	// /flow show, the run page (its run, the selected step, the result
	// scroll and the page Esc goes back to) and the flow whose delete waits
	// for "s".
	flowSub        *subscription
	flowList       []FlowInfo
	flowRuns       []FlowRunInfo
	flowPending    int
	flowSel        int
	flowShowName   string
	flowShowOff    int // first row of /flow show
	flowRunID      uint64
	flowRun        FlowRunInfo
	flowRunOK      bool
	flowStepSel    int
	flowResOff     int
	flowSeenAsk    string // "run/path" of the approval the run page last selected
	flowBack       pane
	confirmFlowDel string

	// The channels (Options.Channels): the subscription, the copies View
	// draws from (their rows close the panel's tree), the room shown and
	// how far up it is scrolled, the channel the open form edits, and the
	// channel whose delete awaits an answer.
	chanSub    *subscription
	chanList   []channel.Summary
	chanName   string
	chanView   channel.View
	chanOK     bool
	chanScroll int
	chanEdit   string
	// The agents' tasks (Options.Tasks): the subscription, the copies View
	// draws from (the open tasks and the one of the page shown) and how far
	// up that page is scrolled.
	taskSub        *subscription
	taskList       []task.Task
	taskID         string
	taskView       task.Task
	taskOK         bool
	taskScroll     int
	confirmChanDel string
	dict           dictation      // see dictate.go
	hold           spaceHold      // see hold.go
	vp             voicePageState // see voice_page.go
	// asks is the progress on each agent's pending question (ask.go).
	asks map[string]*askState
	// The graph view (g) of the run page and of /flow show: whether each
	// shows the graph instead of the list, the first graph row of the run
	// page and whether that page scrolls to the box awaiting approval
	// (until the user scrolls).
	flowRunGraph    bool
	flowGraphOff    int
	flowGraphFollow bool
	flowShowGraph   bool
	// fn is the /flow new page (see flownew.go).
	fn flowNewState

	// The /usage page: the data read (on open and when the stamp it was
	// read with changes), the account shown, the chart by week and its
	// measure.
	usageData   UsageData
	usageSel    int
	usageWeekly bool
	usageMetric usageMetric
	usageStamp  string
}

// runRow is one finished run with the agent that ran it.
type runRow struct {
	agent string
	orchestrator.Run
}

// New returns the screen model over o.
func New(o Orchestrator, opts Options) tea.Model {
	ch, unsub := o.Subscribe()
	th := newTheme()
	m := &model{
		o:      o,
		opts:   opts,
		order:  opts.Order,
		th:     th,
		mascot: newMascot(th, lipgloss.ColorProfile()),
		sub:    &subscription{ch: ch, unsub: unsub},
		now:    time.Now,

		mascotTick: func(d time.Duration) tea.Cmd {
			return tea.Tick(d, func(time.Time) tea.Msg { return mascotTickMsg{} })
		},
		statusTick: statusTimer,
		chimeTick:  chimeTimer,
		histLoaded: -1,
		md:         newMdCache(),
	}
	if opts.Clock != nil {
		m.now = opts.Clock
	}
	m.subscribeChannels() // before the first reload, which lays their rows
	m.subscribeTasks()
	m.reload()
	m.subscribeFlows()
	if opts.Sound != nil {
		m.chimeSample() // what ended before the screen opened stays quiet
		m.chimes.pending = false
	}
	if p := m.problemsNotice(); p != "" {
		m.setStatus(p, true)
	}
	return m
}

// Init starts waiting for orchestrator and flow changes.
func (m *model) Init() tea.Cmd {
	return tea.Batch(m.waitChange(), m.armTick(), m.waitFlows(), m.waitChannels(), m.waitTasks(), m.armStatus(), m.autoUpdateCheck())
}

// waitChange blocks on the subscription channel and re-arms on every
// change; it never polls. A closed channel ends the loop.
func (m *model) waitChange() tea.Cmd {
	ch := m.sub.ch
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return nil
		}
		return changedMsg{}
	}
}

// armTick schedules one elapsed-time refresh when some agent is active (or
// the run page shows an open run) and no tick is pending. With every agent
// idle nothing is scheduled.
func (m *model) armTick() tea.Cmd {
	if m.ticking || !(m.anyActive() || m.flowRunTicking()) {
		return nil
	}
	m.ticking = true
	return tea.Tick(tickEvery, func(time.Time) tea.Msg { return tickMsg{} })
}

// dashboardShown reports whether the screen, at its known size, shows the
// dashboard.
func (m *model) dashboardShown() bool {
	return m.sized && m.useDashboard(m.width, m.height)
}

// mascotShown reports whether the screen, at its known size, shows the
// mascot.
func (m *model) mascotShown() bool {
	return m.sized && m.useMascot(m.width, m.height)
}

// armMascot schedules one mascot frame while the mascot is shown, the
// animation is on and no frame is pending; otherwise nothing.
func (m *model) armMascot() tea.Cmd {
	if m.mascotTicking || m.opts.NoAnimation || !m.mascotShown() {
		return nil
	}
	m.mascotTicking = true
	return m.mascotTick(m.mascotEvery())
}

// mascotEvery is the interval of the next mascot frame.
func (m *model) mascotEvery() time.Duration { return m.manim.interval() }

// mascotFrame is the set and frame of the mascot shown now: the first idle
// frame without animation.
func (m *model) mascotFrame() (mascotSet, int) {
	if m.opts.NoAnimation {
		return setIdle, 0
	}
	return m.manim.frame()
}

// armClock schedules one dashboard clock tick while the dashboard is shown
// and no clock tick is pending; otherwise nothing is scheduled.
func (m *model) armClock() tea.Cmd {
	if m.clockTicking || !m.dashboardShown() {
		return nil
	}
	m.clockTicking = true
	return tea.Tick(clockEvery, func(time.Time) tea.Msg { return clockTickMsg{} })
}

func (m *model) anyActive() bool {
	for _, s := range m.list {
		if s.State == orchestrator.StateWorking || s.State == orchestrator.StateWaiting {
			return true
		}
	}
	return false
}

// Update handles keys, resizes and orchestrator signals, and schedules the
// expiry of a notice set while doing so.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	// A dictation never outlives its conversation.
	if m.dict.agent != "" && (m.mode != modeChat || m.chat != m.dict.agent) {
		cmd = tea.Batch(cmd, m.dictCancel())
	}
	if arm := m.armStatus(); arm != nil {
		cmd = tea.Batch(cmd, arm)
	}
	return next, cmd
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height, m.sized = max(0, msg.Width), max(0, msg.Height), true
		if m.mode == modeChat {
			// Keep the scroll inside the new size; recount at the new width.
			m.clampChat()
			if m.chatOff > 0 {
				m.markLive()
			}
		}
		return m, m.armDash()
	case changedMsg:
		m.reload()
		m.refreshUsage()
		return m, tea.Batch(m.waitChange(), m.armTick(), m.armDash(), m.chime())
	case animMsg:
		m.animTicking = false
		if !m.dashboardShown() || !m.anyWorking() {
			return m, nil
		}
		m.animFrame++
		return m, m.armAnim()
	case mascotTickMsg:
		m.mascotTicking = false
		if !m.mascotShown() || m.opts.NoAnimation {
			return m, nil
		}
		m.manim = m.manim.step()
		return m, m.armMascot()
	case tea.MouseMsg:
		if ok, cmd := m.chatMouse(msg); ok {
			return m, cmd
		}
		return m, m.wheel(msg)
	case clockTickMsg:
		m.clockTicking = false
		if !m.dashboardShown() {
			return m, nil
		}
		m.sample()
		m.sampleDashboard()
		return m, tea.Batch(m.armClock(), m.armMascot())
	case statusExpiredMsg:
		m.expireStatus(msg.seq)
		return m, nil
	case tickMsg:
		m.ticking = false
		m.sample()
		return m, m.armTick()
	case formDoneMsg:
		m.formDone(msg)
		return m, tea.Batch(m.armTick(), m.armDash())
	case provCheckedMsg:
		m.provChecked(msg)
		return m, nil
	case provDoneMsg:
		return m, m.provDone(msg)
	case provRefreshedMsg:
		m.provRefreshed(msg)
		return m, nil
	case mcpCheckedMsg:
		m.mcpChecked(msg)
		return m, nil
	case mcpDoneMsg:
		return m, m.mcpDone(msg)
	case mcpLoginURLMsg:
		return m, m.mcpLoginURL(msg)
	case mcpOpenedMsg:
		m.mcpOpened(msg)
		return m, nil
	case mcpLoginDoneMsg:
		return m, m.mcpLoginDone(msg)
	case openedMsg:
		m.opened(msg)
		return m, m.armTick()
	case modelSetMsg:
		return m, tea.Batch(m.modelSet(msg), m.armTick())
	case movedMsg:
		m.moved(msg)
		return m, m.armTick()
	case provLoginDoneMsg:
		return m, tea.Batch(m.loginDone(msg), m.armTick())
	case spaceDoneMsg:
		m.spaceDone(msg)
		return m, m.armTick()
	case editedMsg:
		m.finished(msg.what+" salvo", msg.err)
		return m, m.armTick()
	case spaceOpMsg:
		m.finished(msg.done, msg.err)
		return m, m.armTick()
	case clearedMsg:
		return m, m.cleared(msg)
	case deletedMsg:
		m.deleted(msg)
		return m, m.armTick()
	case voiceReloadMsg:
		if m.mode == modeList && m.pane == paneVoice && m.opts.Voice != nil {
			m.voiceReload()
		}
		return m, nil
	case voiceTickMsg:
		if msg.dl != m.vp.dl {
			return m, nil
		}
		return m, voiceTick(msg.dl)
	case voiceDoneMsg:
		m.voiceDone(msg)
		return m, nil
	case dictTickMsg:
		if msg.gen != m.dict.gen || !m.dict.recording() {
			return m, nil
		}
		return m, dictTick(msg.gen)
	case dictDoneMsg:
		if msg.gen == m.dict.gen && m.dict.agent != "" {
			m.dict.closed = true
		}
		return m, nil
	case dictPhraseMsg:
		return m, m.dictPhrase(msg)
	case holdReleaseMsg:
		return m, m.holdRelease(msg)
	case dictEndMsg:
		m.dictEnd(msg)
		return m, nil
	case flowsChangedMsg:
		m.refreshFlows()
		return m, tea.Batch(m.waitFlows(), m.armTick(), m.chime())
	case chimeSettleMsg:
		return m, m.chimeSettled(msg)
	case updateFoundMsg:
		m.updateFound(msg)
		return m, nil
	case updateDoneMsg:
		m.updateDone(msg)
		return m, nil
	case soundDoneMsg:
		m.soundDone(msg)
		return m, nil
	case channelsChangedMsg:
		m.refreshChannels()
		if m.mode != modeForm {
			m.reload() // the # rows of the panel
		}
		return m, m.waitChannels()
	case tasksChangedMsg:
		m.refreshTasks()
		if m.mode != modeForm {
			m.reload() // the task rows of the panel
		}
		return m, m.waitTasks()
	case channelFormMsg:
		m.channelFormDone(msg)
		return m, nil
	case channelDeletedMsg:
		m.channelDeleted(msg)
		return m, nil
	case flowDeletedMsg:
		m.flowDeleted(msg)
		return m, nil
	case flowDraftMsg:
		m.flowDraftArrived(msg)
		return m, nil
	case flowSavedMsg:
		m.flowSaved(msg)
		return m, nil
	case closedMsg:
		m.mcpCancelLogin()
		m.closeErr = msg.err
		if msg.err != nil {
			m.setStatus("erro ao encerrar: "+ui.SafeText(msg.err.Error()), true)
		}
		m.release()
		return m, tea.Quit
	case tea.KeyMsg:
		// A key may bring the dashboard back (Esc, /agents).
		cmd := m.handleKey(msg)
		m.mcpGuardLogin() // a login never outlives its page
		return m, tea.Batch(cmd, m.armDash())
	}
	return m, nil
}

// wheelStep is the lines one notch of the mouse wheel moves.
const wheelStep = 3

// wheel scrolls the conversation; elsewhere it presses the arrows, as the
// terminal does for a program that does not read the mouse. It never answers
// a pending question.
func (m *model) wheel(msg tea.MouseMsg) tea.Cmd {
	d, key := wheelStep, tea.KeyUp
	switch msg.Button {
	case tea.MouseButtonWheelUp:
	case tea.MouseButtonWheelDown:
		d, key = -wheelStep, tea.KeyDown
	case tea.MouseButtonLeft:
		d = 0 // a click, for the conversation only
	default:
		return nil
	}
	if m.closing || m.confirmQuit || m.confirmDel != "" || m.confirmSpaceDel != "" ||
		m.confirmClear != "" || m.confirmFlowDel != "" || m.confirmChanDel != "" {
		return nil
	}
	if m.mode == modeChat {
		if d == 0 {
			return m.click(msg)
		}
		m.scrollChat(d)
		return nil
	}
	if d == 0 {
		return nil
	}
	var cmds []tea.Cmd
	for range wheelStep {
		cmds = append(cmds, m.handleKey(tea.KeyMsg{Type: key}))
	}
	return tea.Batch(cmds...)
}

// message is what is sent for line: without blank lines around it nor spaces
// at its end. A text of several lines keeps the indent of its first one.
func message(line string) string {
	text := strings.TrimRightFunc(line, unicode.IsSpace)
	for {
		first, rest, more := strings.Cut(text, "\n")
		if !more || strings.TrimSpace(first) != "" {
			break
		}
		text = rest
	}
	if !strings.Contains(text, "\n") {
		return strings.TrimSpace(text)
	}
	return text
}

// external runs another program with the mouse released to it, and takes the
// mouse back afterwards (Bubble Tea does not).
func external(run tea.Cmd) tea.Cmd {
	return tea.Sequence(tea.DisableMouse, run, tea.EnableMouseCellMotion)
}

func (m *model) handleKey(k tea.KeyMsg) tea.Cmd {
	m.keys++
	switch {
	case m.closing:
		return nil // the program quits when Close returns
	case m.confirmQuit:
		return m.answerQuit(k)
	case m.confirmDel != "":
		return m.answerDelete(k)
	case m.confirmSpaceDel != "":
		return m.answerSpaceDelete(k)
	case m.confirmClear != "":
		return m.answerClear(k)
	case m.confirmChanDel != "":
		return m.answerChannelDelete(k)
	case m.confirmFlowDel != "":
		return m.answerFlowDelete(k)
	case m.dict.agent != "" && dictKeys(k):
		return m.dictKey(k)
	case m.mode == modeList && m.pane == paneFlowNew && m.opts.Flows != nil:
		return m.flowNewKey(k)
	case m.mode == modeList && m.pane == paneChannel && m.opts.Channels != nil && m.channelRoomKey(k):
		return nil
	case m.mode == modeList && m.pane == paneTask && m.taskPageKey(k):
		return nil
	case m.mode == modeList && m.pane == paneFlowRun && k.Type == tea.KeyCtrlC && m.opts.Flows != nil:
		// On the run page Ctrl+C stops the run shown; it never quits.
		m.stopFlow(m.flowRunID)
		return nil
	case m.mode == modeList && (m.pane == paneFlows || m.pane == paneFlowRun) && len(m.input) == 0 && m.opts.Flows != nil:
		take := m.flowsKey
		if m.pane == paneFlowRun {
			take = m.flowRunKey
		}
		if cmd, ok := take(k); ok {
			return cmd
		}
		if k.Type == tea.KeyRunes && !k.Paste && string(k.Runes) == "q" {
			return m.quit() // as on the list: "q" cannot start a command
		}
	case m.mode == modeList && m.pane == paneFlowShow && len(m.input) == 0 && m.flowShowKey(k):
		return nil
	case m.askSpace && (k.Type == tea.KeyEnter || k.Type == tea.KeyEsc || k.Type == tea.KeyCtrlC):
		return m.answerSpace(k)
	case m.mode == modeForm && k.Type == tea.KeyCtrlC:
		m.interrupt() // as everywhere: stops the selected agent's turn
		return nil
	case m.mode == modeForm:
		return m.formKey(k)
	case m.mode == modeList && m.pane == paneProviders && len(m.input) == 0 && m.opts.Providers != nil:
		if cmd, ok := m.provKey(k); ok {
			return cmd
		}
		if k.Type == tea.KeyRunes && !k.Paste && string(k.Runes) == "q" {
			return m.quit() // as on the list: "q" cannot start a command
		}
	case m.mode == modeList && m.pane == paneMCP && len(m.input) == 0 && m.opts.MCP != nil:
		if cmd, ok := m.mcpKey(k); ok {
			return cmd
		}
		if k.Type == tea.KeyRunes && !k.Paste && string(k.Runes) == "q" {
			return m.quit() // as on the list: "q" cannot start a command
		}
	case m.mode == modeList && m.pane == paneVoice && len(m.input) == 0 && m.opts.Voice != nil:
		if cmd, ok := m.voiceKey(k); ok {
			return cmd
		}
		if k.Type == tea.KeyRunes && !k.Paste && string(k.Runes) == "q" {
			return m.quit() // as on the list: "q" cannot start a command
		}
	case m.mode == modeList && m.pane == paneUpdate && len(m.input) == 0 && m.opts.Update != nil:
		if cmd, ok := m.updateKey(k); ok {
			return cmd
		}
		if k.Type == tea.KeyRunes && !k.Paste && string(k.Runes) == "q" {
			return m.quit() // as on the list: "q" cannot start a command
		}
	case m.mode == modeList && m.pane == paneUsage && len(m.input) == 0 && m.opts.Usage != nil:
		if cmd, ok := m.usageKey(k); ok {
			return cmd
		}
		if k.Type == tea.KeyRunes && !k.Paste && string(k.Runes) == "q" {
			return m.quit() // as on the list: "q" cannot start a command
		}
	case k.Type == tea.KeyRunes && !k.Paste && string(k.Runes) == "q" &&
		m.mode == modeList && len(m.input) == 0 && !m.askSpace:
		// "q" cannot start a command, so on an empty list prompt it quits.
		return m.quit()
	}
	if m.mode == modeList && m.pane == paneAgents && len(m.input) == 0 {
		if d := reorderDir(k); d != 0 {
			m.reorder(d)
			return nil
		}
	}
	// Any change of the input starts the menu over at its first row.
	before := string(m.input)
	arrow := k.Type == tea.KeyUp || k.Type == tea.KeyDown
	if !arrow {
		m.goalCol = 0
	}
	defer func() {
		if string(m.input) != before {
			m.sugSel, m.sugOff = 0, 0
			if !arrow {
				if m.recall > 0 && len(m.draft) > 0 {
					m.older = append([]rune(nil), m.draft...)
				}
				m.recall = 0 // edited: it is the draft now
			}
		}
	}()
	if m.mode == modeChat && (k.Type == tea.KeyCtrlJ || k.Type == tea.KeyEnter && k.Alt) {
		m.insert([]rune{'\n'})
		return nil
	}
	if m.mode == modeChat && k.Type == tea.KeyCtrlR {
		return m.dictStart()
	}
	if k.Type == tea.KeyCtrlB && (m.mode == modeChat || m.mode == modeList && m.pane == paneAgents) {
		m.togglePanel()
		return nil
	}
	if m.mode == modeChat && k.Type == tea.KeyCtrlO {
		m.toggleFolds()
		return nil
	}
	if cmd, ok := m.askPress(k); ok {
		return cmd
	}
	if items, kind, exact := m.suggestInput(before); len(items) > 0 {
		if kind == sugModel && k.Type == tea.KeyEnter {
			// A choice of the list: Enter takes it at once.
			m.clampSuggest(len(items))
			m.complete(items[m.sugSel])
		} else if m.suggestKey(k, items, exact) {
			return nil
		}
	}
	if m.editKey(k) {
		return nil
	}
	if m.mode == modeChat && (k.Type == tea.KeyUp || k.Type == tea.KeyDown) {
		d := 1
		if k.Type == tea.KeyUp {
			d = -1
		}
		m.chatArrow(d)
		return nil
	}
	if m.mode == modeChat && m.chatScrollKey(k.Type) {
		return nil
	}
	switch k.Type {
	case tea.KeyEnter:
		line := string(m.input)
		m.clearInput()
		trimmed := strings.TrimSpace(line)
		if m.mode == modeChat && strings.Contains(trimmed, "\n") {
			// A long message that was neither sent nor run stays typed.
			seq := m.statusSeq
			defer func() {
				if m.mode == modeChat && m.statusSeq != seq && m.statusErr && len(m.input) == 0 {
					m.input, m.back = []rune(line), 0
				}
			}()
		}
		switch {
		case m.mode == modeChat && trimmed != "" && (!strings.HasPrefix(trimmed, "/") || pastedPath(trimmed)):
			if p, s := m.pendingAsk(); p != nil {
				return m.askTyped(p, s, message(line))
			}
			return m.send(message(line))
		case m.mode == modeList && m.pane == paneChannel && trimmed != "" && !strings.HasPrefix(trimmed, "/"):
			m.channelPost(trimmed)
			return nil
		case m.mode == modeList && trimmed == "":
			// Enter on an empty prompt opens the selected agent, or
			// collapses/expands the selected header.
			if name, ok := m.selectedChannel(); ok && m.pane == paneAgents {
				m.openChannel(name)
				return nil
			}
			if id, ok := m.selectedTask(); ok && m.pane == paneAgents {
				m.openTask(id)
				return nil
			}
			if m.pane == paneTask {
				return nil
			}
			if m.headerSelected() {
				m.toggleSelected()
				return nil
			}
			if path, ok := m.selectedPath(); ok {
				return m.openPath(path)
			}
			return nil
		}
		return m.execute(line)
	case tea.KeyEsc:
		// Esc leaves the conversation or the page for the main view (the
		// run page for the page it was opened from); the agent keeps working.
		inChat := m.mode == modeChat
		m.leaveChat()
		m.clearInput()
		if !inChat && m.pane == paneFlowRun {
			m.pane = m.flowBack
		} else {
			m.pane = paneAgents
		}
		m.setStatus("", false)
	case tea.KeyBackspace:
		if cur := m.cursor(); cur > 0 {
			m.input = append(m.input[:cur-1], m.input[cur:]...)
		}
	case tea.KeySpace:
		if m.mode == modeChat && m.opts.Voice != nil {
			return m.spaceKey()
		}
		m.insert([]rune{' '})
	case tea.KeyRunes:
		m.insert(k.Runes)
	case tea.KeyTab, tea.KeyShiftTab, tea.KeyDown, tea.KeyUp:
		if m.mode == modeList {
			m.moveKey(k.Type)
		}
	case tea.KeyCtrlC:
		m.interrupt()
	}
	return nil
}

// pastedPath reports a message of several lines starting with a file path:
// no command has "/" in its name, so it is not one.
func pastedPath(s string) bool {
	if !strings.Contains(s, "\n") {
		return false
	}
	first, _ := cutSpace(s[1:])
	return strings.Contains(first, "/")
}

// quit leaves at once when no agent is working and no flow run is open
// (running or awaiting approval, from the cached runs); otherwise it asks
// first, since leaving stops them.
func (m *model) quit() tea.Cmd {
	agents, flows := m.o.ActiveCount(), 0
	for _, r := range m.flowRuns {
		if r.open() {
			flows++
		}
	}
	if agents > 0 || flows > 0 {
		var what []string
		if agents > 0 {
			what = append(what, fmt.Sprintf("%d agente(s) trabalhando", agents))
		}
		if flows > 0 {
			what = append(what, fmt.Sprintf("%d execução(ões) de fluxo aberta(s)", flows))
		}
		m.confirmQuit = true
		m.clearInput()
		m.setStatus("Há "+strings.Join(what, " e ")+". Interromper e sair? (s/n)", false)
		return nil
	}
	m.release()
	return tea.Quit
}

// answerQuit handles a key while the quit question is shown: s confirms,
// n or Esc cancels, Ctrl+C cancels and interrupts as usual; other keys are
// ignored.
func (m *model) answerQuit(k tea.KeyMsg) tea.Cmd {
	switch {
	case k.Type == tea.KeyRunes && (string(k.Runes) == "s" || string(k.Runes) == "S"):
		m.confirmQuit, m.closing = false, true
		m.setStatus("encerrando…", false)
		o := m.o
		// Close waits for the turns to end, so it runs off the Update loop.
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
			defer cancel()
			return closedMsg{err: o.Close(ctx)}
		}
	case k.Type == tea.KeyEsc || (k.Type == tea.KeyRunes && (string(k.Runes) == "n" || string(k.Runes) == "N")):
		m.confirmQuit = false
		m.setStatus("", false)
	case k.Type == tea.KeyCtrlC:
		m.confirmQuit = false
		m.interrupt()
	}
	return nil
}

func (m *model) moveKey(k tea.KeyType) {
	switch k {
	case tea.KeyTab:
		m.moveWrap(1)
	case tea.KeyShiftTab:
		m.moveWrap(-1)
	case tea.KeyDown:
		m.moveClamp(1)
	case tea.KeyUp:
		m.moveClamp(-1)
	}
}

// insert adds typed or pasted runes to the input at the cursor. In the
// conversation line breaks are kept ("\r\n" and "\r" are one) and a tab is
// four spaces; on the command line both become spaces (a multi-line paste is
// one line). The input is capped with a notice.
func (m *model) insert(rs []rune) {
	chat := m.mode == modeChat
	limit, brk, tab := maxInputRunes, ' ', " "
	if chat {
		limit, brk, tab = maxChatRunes, '\n', "    "
	}
	clean := make([]rune, 0, len(rs))
	for i, r := range rs {
		switch r {
		case '\n':
			if i > 0 && rs[i-1] == '\r' {
				continue
			}
			clean = append(clean, brk)
		case '\r':
			clean = append(clean, brk)
		case '\t':
			clean = append(clean, []rune(tab)...)
		default:
			clean = append(clean, r)
		}
	}
	if room := limit - len(m.input); len(clean) > room {
		clean = clean[:max(0, room)]
		m.setStatus(fmt.Sprintf("limite de %d caracteres: o texto foi cortado", limit), true)
	}
	cur := m.cursor()
	m.input = append(m.input[:cur], append(clean, m.input[cur:]...)...)
}

// interrupt is Ctrl+C: it stops the conversation's agent, or the selected
// one, when it is working or waiting. It never closes veronica.
func (m *model) interrupt() {
	name, ok := m.selectedPath()
	if m.mode == modeChat {
		name, ok = m.chat, true
	}
	if !ok && m.headerSelected() {
		m.setStatus(selectAgentHint+" · use /quit para sair", false)
		return
	}
	if ok && m.isAsking(name) {
		m.discardAsk(name)
		return
	}
	if ok && m.isActive(name) {
		m.stop(name)
		return
	}
	m.setStatus("nenhum agente trabalhando · use /quit para sair", false)
}

func (m *model) isActive(path string) bool {
	for _, s := range m.list {
		if s.Path == path {
			return s.HasPending || s.State == orchestrator.StateWorking || s.State == orchestrator.StateWaiting
		}
	}
	return false
}

// moveWrap moves over the visible rows (headers and agents), wrapping.
func (m *model) moveWrap(d int) { m.moveRow(d, true) }

// moveClamp moves over the visible rows, stopping at the ends.
func (m *model) moveClamp(d int) { m.moveRow(d, false) }

// selectAgentHint is shown when a command needs an agent and a space
// header is selected.
const selectAgentHint = "selecione um agente"

func (m *model) selectedPath() (string, bool) {
	if m.sel < 0 || m.sel >= len(m.list) {
		return "", false
	}
	return m.list[m.sel].Path, true
}

// targetAgent is the agent a command acts on: the one named, else the one
// of the open conversation, else the selected one in the list. It says so on
// the status line when there is none.
func (m *model) targetAgent(ref string) (string, bool) {
	if ref != "" {
		return m.resolve(ref)
	}
	if m.mode == modeChat && m.chat != "" {
		return m.chat, true
	}
	if m.mode == modeList && !m.headerSelected() {
		if path, ok := m.selectedPath(); ok {
			return path, true
		}
	}
	m.setStatus(selectAgentHint, true)
	return "", false
}

// fixedAgentStatus is the answer to /edit, /move and /delete on the fixed
// agent.
const fixedAgentStatus = "veronica é a agente fixa: não pode ser editada, movida nem apagada (o modelo dela você troca com /model)"

// onlyFixedHint tells a person who has only the fixed agent how to get the
// first one of their own.
const onlyFixedHint = "crie seu primeiro agente com /new, ou peça à veronica: /run veronica crie um agente que ..."

// onlyFixed reports whether the fixed agent is the only one there is.
func (m *model) onlyFixed() bool {
	return m.opts.FixedAgent != "" && len(m.list) == 1 && m.list[0].Path == m.opts.FixedAgent
}

// fixed reports whether path is the fixed agent, and says so on the status
// line: the commands that change an agent stop there.
func (m *model) fixed(path string) bool {
	if m.opts.FixedAgent == "" || path != m.opts.FixedAgent {
		return false
	}
	m.setStatus(fixedAgentStatus, true)
	return true
}

// execute runs one command line. All command behavior lives here.
func (m *model) execute(line string) tea.Cmd {
	cmd, err := ParseCommandIn(line, m.mode == modeChat)
	if m.mode == modeChat && errors.Is(err, ErrUnknownCommand) {
		if msg, ok := m.loadSkills().Expand(line); ok {
			return m.send(msg)
		}
	}
	if err != nil {
		msg := err.Error()
		if m.mode == modeChat && errors.Is(err, ErrUnknownCommand) {
			msg += " · para enviar texto que começa com / use /run <agente> <texto>"
		}
		m.setStatus(msg, true)
		return nil
	}
	// In a room, "/stop t3" ends that task of the room, not an agent.
	if cmd.Name == "stop" && cmd.Agent != "" && m.inRoom() && m.opts.Channels != nil && m.opts.Channels.HasTask(m.chanName, cmd.Agent) {
		return m.roomCommand(m.chanName, cmd)
	}
	// Without an agent, /edit, /stop and /delete act on the channel of the
	// room shown, or on the one selected on the panel.
	if cmd.Agent == "" && (cmd.Name == "edit" || cmd.Name == "stop" || cmd.Name == "delete") {
		if name, ok := m.channelTarget(); ok {
			return m.roomCommand(name, cmd)
		}
		if id, ok := m.taskTarget(); ok {
			m.taskCommand(id, cmd)
			return nil
		}
	}
	switch cmd.Name {
	case "":
		return nil
	case reloadCommand:
		return m.reloadSkills()
	case "agents":
		m.leaveChat()
		m.pane = paneAgents
		if err := m.o.Refresh(); err != nil {
			m.setStatus("erro ao recarregar agentes: "+ui.SafeText(err.Error()), true)
		} else {
			p := m.problemsNotice()
			m.setStatus(p, p != "")
		}
		m.reload()
		return m.armTick()
	case "chat":
		return tea.Batch(m.openChat(cmd.Agent), m.armTick())
	case "runs":
		m.leaveChat()
		m.pane = paneRuns
		m.setStatus("", false)
		m.reload()
	case "help":
		m.helpChat, m.helpRoom = m.mode == modeChat, m.inRoom()
		m.leaveChat()
		m.pane = paneHelp
		m.setStatus("", false)
	case "run":
		path, ok := m.resolve(cmd.Agent)
		if !ok {
			return nil
		}
		if err := m.o.Submit(path, cmd.Rest); err != nil {
			m.setStatus(agentErr(path, err), true)
		} else {
			m.setStatus("tarefa enviada para "+oneLine(path), false)
		}
		m.reload()
		return m.armTick()
	case "stop":
		if path, ok := m.targetAgent(cmd.Agent); ok {
			m.stop(path)
		}
	case "spaces":
		m.leaveChat()
		m.pane = paneSpaces
		m.setStatus("", false)
		m.reload()
	case "providers":
		if m.opts.Providers == nil {
			m.setStatus(providersUnavailable, true)
			return nil
		}
		return m.openProviders()
	case "update":
		return m.updateCommand()
	case "sound":
		return m.toggleSound()
	case "panel":
		m.togglePanel()
	case "voice":
		if m.opts.Voice == nil {
			m.setStatus(voiceUnavailable, false)
			return nil
		}
		m.openVoice()
	case "mcp":
		if m.opts.MCP == nil {
			m.setStatus(mcpUnavailable, true)
			return nil
		}
		return m.openMCP()
	case "usage":
		if m.opts.Usage == nil {
			m.setStatus(usageUnavailable, true)
			return nil
		}
		return m.openUsage()
	case "space edit", "space rename", "space delete":
		return m.spaceCommand(cmd)
	case "flows", "flow edit", "flow new", "flow run", "flow show", "flow stop", "flow delete":
		return m.flowCommand(cmd)
	case "channel":
		m.openChannelNamed(cmd.Channel)
	case "newchannel":
		m.openChannelForm(nil)
	case "add", "remove", "lead", "resume":
		if !m.inRoom() {
			m.setStatus(channelNeedsRoom, true)
			return nil
		}
		return m.roomCommand(m.chanName, cmd)
	case "move":
		path, ok := m.targetAgent(cmd.Agent)
		if !ok || m.fixed(path) {
			return nil
		}
		return m.startMove(path, cmd.Rest)
	case "newspace":
		if m.opts.CreateSpace == nil {
			m.setStatus(spaceUnavailable, true)
			return nil
		}
		if m.creatingSpace {
			m.setStatus("criando um espaço; aguarde", true)
			return nil
		}
		m.askSpaceName()
	case "delete":
		if m.opts.DeleteAgent == nil {
			m.setStatus("apagar agentes não está disponível nesta tela", true)
			return nil
		}
		if m.deleting {
			m.setStatus("apagando um agente; aguarde", true)
			return nil
		}
		path, ok := m.targetAgent(cmd.Agent)
		if !ok || m.fixed(path) {
			return nil
		}
		m.confirmDel = path
		m.setStatus(deletePrompt(path), false)
	case "clear":
		if m.opts.ClearHistory == nil {
			m.setStatus("limpar o histórico não está disponível nesta tela", true)
			return nil
		}
		if m.clearing {
			m.setStatus("limpando um histórico; aguarde", true)
			return nil
		}
		// Only on the agent of the open conversation: no agent to name or select.
		if m.mode != modeChat || m.chat == "" {
			m.setStatus(clearOutsideChat, true)
			return nil
		}
		m.confirmClear = m.chat
		m.setStatus(clearPrompt(m.chat), false)
	case "edit":
		if m.opts.UpdateAgent == nil || m.opts.LoadAgent == nil {
			m.setStatus("editar agentes não está disponível nesta tela", true)
			return nil
		}
		path, ok := m.targetAgent(cmd.Agent)
		if !ok || m.fixed(path) {
			return nil
		}
		cur, err := m.opts.LoadAgent(path)
		if err != nil {
			m.setStatus("não foi possível ler o agente "+oneLine(path)+": "+oneLine(err.Error()), true)
			return nil
		}
		m.openAgentFormFor(&cur, path)
	case modelCommand:
		return m.setModel(cmd.Rest)
	case "new":
		if m.opts.CreateAgent == nil {
			m.setStatus("criar agentes não está disponível nesta tela", true)
			return nil
		}
		m.openAgentForm()
	case "logs":
		if cmd.Agent == "" && m.mode == modeChat && m.chat != "" {
			cmd.Agent = m.chat // in a conversation: the events of its agent
		}
		if cmd.Agent != "" {
			path, ok := m.resolve(cmd.Agent)
			if !ok {
				return nil
			}
			if !m.selectAgent(path) {
				m.setStatus(agentErr(cmd.Agent, orchestrator.ErrUnknownAgent), true)
				return nil
			}
		}
		m.leaveChat()
		m.pane = paneLogs
		m.setStatus("", false)
		m.reload()
		if !m.has && m.headerSelected() {
			m.setStatus(selectAgentHint, false)
		}
	case "quit":
		return m.quit()
	}
	return nil
}

func (m *model) stop(path string) {
	// An agent at rest that waits for its commands in the background: the
	// wait is what there is to stop. One that waits for its turn, or for an
	// answer of the user, has that stopped first, as always.
	if m.opts.StopBackground != nil {
		for _, s := range m.list {
			if s.Path == path && s.WaitsJobs > 0 && (s.State == orchestrator.StateDone || s.State == orchestrator.StateIdle || s.State == orchestrator.StateFailed) {
				n := m.opts.StopBackground(path)
				m.setStatus(fmt.Sprintf("%d comando(s) em segundo plano de %s encerrado(s)", n, oneLine(path)), false)
				m.reload()
				return
			}
		}
	}
	if err := m.o.Stop(path); err != nil {
		m.setStatus(agentErr(path, err), true)
		return
	}
	m.setStatus("interrompendo "+oneLine(path), false)
	m.reload()
}

// agentErr turns an orchestrator error into a user-facing message.
func agentErr(name string, err error) string {
	name = oneLine(name)
	switch {
	case errors.Is(err, orchestrator.ErrBackground):
		return "o agente tem um comando rodando em segundo plano; espere terminar ou encerre com /stop " + name
	case errors.Is(err, orchestrator.ErrBusy):
		return "o agente está ocupado; aguarde ou use /stop"
	case errors.Is(err, orchestrator.ErrUnknownAgent):
		return "agente desconhecido: " + name
	case errors.Is(err, orchestrator.ErrClosed):
		return "a Veronica está encerrando"
	}
	return "erro: " + oneLine(err.Error())
}

// problemsNotice is the one-line notice about agent definition files that
// failed to load, or "" when there are none.
func (m *model) problemsNotice() string {
	ps := m.o.Problems()
	if len(ps) == 0 {
		return ""
	}
	return capRunes(fmt.Sprintf("%d arquivo(s) de agente com problema: %s", len(ps), oneLine(ps[0])), maxProblemRunes)
}

func (m *model) setStatus(s string, isErr bool) {
	m.status, m.statusErr = s, isErr
	m.statusSeq++
}

// reload refreshes the list (and the spaces) and keeps the selection on
// the same agent path or header; a selection that is gone takes the visible
// row nearest its old position.
func (m *model) reload() {
	prev, hadPrev := m.selectedPath()
	hdr, hadHdr := m.selHdr, m.headerSelected()
	near := visibleIndex(m.visibleRows(), m.selRow())
	if !hadPrev && !hadHdr {
		near = -1 // nothing selected yet: the first agent
	}
	m.setList()
	m.sel, m.selHdr = -2, "" // matches no row
	switch {
	case hadPrev:
		m.selectIndex(prev)
	case hadHdr:
		m.sel, m.selHdr = -1, hdr
	}
	m.fixSelection(near)
	m.loadSelected()
	m.sample()
	m.sampleDashboard()
	m.syncRuns()
	if m.mode == modeChat {
		if !m.has || m.snap.Path != m.chat {
			// Removed by a refresh (e.g. deleted on disk).
			m.setStatus("o agente "+ui.SafeText(m.chat)+" não existe mais", true)
			m.leaveChat()
			return
		}
		m.syncHistory()
		m.syncLive()
	}
}

// setList reads the agents and the spaces and lays them out as the tree.
func (m *model) setList() {
	m.list, m.rows, m.spaces = buildTreeOrdered(m.o.List(), m.spaceInfos(), m.order)
	m.rows = append(m.withTaskRows(m.rows), m.channelRows()...)
}

// selectIndex moves the selection to path when it is listed.
func (m *model) selectIndex(path string) {
	for i, s := range m.list {
		if s.Path == path {
			m.sel = i
			return
		}
	}
}

// selectAgent moves the selection to path, reporting whether it exists. A
// collapsed group holding it opens.
func (m *model) selectAgent(path string) bool {
	if _, ok := m.o.Get(path); !ok {
		return false
	}
	m.setList()
	m.sel, m.selHdr = 0, ""
	m.selectIndex(path)
	m.reveal(m.selRow())
	return true
}

// syncRuns gathers the finished runs of every agent, newest first, while
// the Execuções page (/runs) is shown.
func (m *model) syncRuns() {
	m.runs = nil
	if m.pane != paneRuns {
		return
	}
	for _, s := range m.list {
		snap, ok := m.o.Get(s.Path)
		if !ok {
			continue
		}
		for _, r := range snap.Runs {
			m.runs = append(m.runs, runRow{agent: s.Path, Run: r})
		}
	}
	sort.SliceStable(m.runs, func(i, j int) bool { return m.runs[i].Started.After(m.runs[j].Started) })
}

func (m *model) loadSelected() {
	m.snap, m.has = orchestrator.Snapshot{}, false
	if path, ok := m.selectedPath(); ok {
		m.snap, m.has = m.o.Get(path)
	}
}

// sample reads the optional resource gauges.
func (m *model) sample() {
	if m.opts.MemoryMB != nil {
		m.memMB = m.opts.MemoryMB()
	}
	if m.opts.ClaudeProcs != nil {
		m.procs = m.opts.ClaudeProcs()
	}
}

// sampleDashboard stores the data the dashboard shows, so View never calls
// the Orchestrator for it.
func (m *model) sampleDashboard() {
	m.stats = m.o.Stats(m.now())
	m.recentRuns = m.o.RecentRuns(dashRecentRuns)
	m.recentLines = m.o.RecentLines(dashRecentLines)
	m.storeErr = m.o.StoreErr()
	r := m.stats.Runs24
	m.manim = m.manim.observe(r.Done, r.Failed, m.stats.Working > 0 || m.anyWorking(), m.mascotShown())
}
