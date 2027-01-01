// The messages between the app and its engine.

export interface Agent {
  path: string;
  name: string;
  space?: string;
  state: string;
  waiting?: string;
  task?: string;
  lastTool?: string;
  started?: string;
  responsabilidade?: string;
  description?: string;
  account?: string;
  model?: string;
  avatar?: string;
  avatarCor?: string;
  last?: string;
  lastAt?: string;
  fixed?: boolean;
  /** Acts without asking before commands and file changes. */
  liberado?: boolean;
  /** How many commands it has running in the background. */
  commands?: number;
}

export interface Space {
  path: string;
  description?: string;
}

/** A group: the engine calls it a channel. */
export interface Channel {
  name: string;
  description?: string;
  members: string[];
  lead?: string;
  working?: number;
  /** How many of its tasks ended well, and how many failed. */
  done?: number;
  failed?: number;
  /** A member waits for the user to allow something. */
  asking?: boolean;
}

export interface RoomMessage {
  id: string;
  kind: "user" | "agent" | "system";
  author?: string;
  text: string;
  to?: string[];
  at?: string;
  answers?: Answer[];
}

/** What an agent did with a message of the user: 👀, ✅ or 🤔. */
export interface Answer {
  agent?: string;
  emoji: string;
}

export interface RoomTask {
  owner: string;
  state: string;
}

export interface Room {
  type: "channel";
  name: string;
  reset?: boolean;
  messages: RoomMessage[];
  tasks: RoomTask[];
  routing?: boolean;
  permits?: GroupPermission[];
}

/** A block of an interface an agent built (show_ui). */
export type UiBlock =
  | { type: "text"; text: string }
  | { type: "fields"; items: { label: string; value: string }[] }
  | { type: "table"; columns: string[]; rows: string[][] };

export interface UiField {
  name: string;
  label: string;
  type: "text" | "longtext" | "number" | "date" | "boolean" | "choice" | "multichoice";
  required?: boolean;
  help?: string;
  options?: string[];
  value?: string | number | boolean | string[];
}

/** The fields that wait to be filled; `id` tells one form from the next. */
export interface UiForm {
  id: string;
  title: string;
  fields: UiField[];
}

export interface SentFile {
  id: string;
  name: string;
  size: number;
}

export interface Entry {
  /** The answer changed files: its turn in the code tab. */
  code?: { id: string; files: number };
  kind: "user" | "text" | "tool" | "toolError" | "info" | "error" | "ask" | "agent" | "ui";
  /** A card: kind "ui". */
  title?: string;
  blocks?: UiBlock[];
  text?: string;
  name?: string;
  result?: string;
  from?: string;
  id?: string;
  expects?: boolean;
  replyTo?: string;
  failed?: boolean;
  at?: string;
  /** Kind "tool": when its result came back. */
  end?: string;
  /** What a message of the user went with. */
  files?: SentFile[];
}

export type Line = Entry & { index: number };

export interface Question {
  question: string;
  header?: string;
  options: { label: string; description?: string }[];
  multiSelect?: boolean;
}

export interface Pending {
  questions: Question[];
  waiting?: string[];
}

/** A call of a tool that waits for the user. */
export interface Permission {
  id: string;
  tool: string;
  input: { command?: string; minutes?: number; path?: string; content?: string; old?: string; new?: string };
  /** Whether it can be allowed for good, and the folder that covers. */
  always: boolean;
  folder: string;
  /** The file that will really be touched, and whether it is outside that folder. */
  target: string | null;
  outside: boolean;
  /** The app and account a call of an app goes to. */
  app?: string | null;
}

/** What a member of a group waits to do: `path` is its conversation there. */
export interface GroupPermission extends Permission {
  member: string;
  path: string;
}

export interface Activity {
  queued?: boolean;
  since: string;
  runningTool?: string;
  /** What the running tool was given, as JSON: only what tells what it is about. */
  runningInput?: string;
  /** The end of what the model says it is thinking. */
  thought?: string;
  /** The answer is being written. */
  writing?: boolean;
}

export interface Conversation {
  type: "conversation";
  path: string;
  reset?: boolean;
  history?: Entry[];
  lines?: Line[];
  state: string;
  error?: string;
  question?: Pending;
  form?: UiForm;
  permit?: Permission;
      taskPermits?: TaskPermission[];
      notes?: number;
      held?: string[];
  activity?: Activity;
}

/** What `provider.updates` says of one provider: `update` when a newer version is out. */
export interface ProviderUpdate {
  kind: string;
  installed: boolean;
  version: string | null;
  latest: string | null;
  update: boolean;
}

export interface FieldError {
  field: string;
  message: string;
}

export interface BoardSummary {
  id: string;
  name: string;
  cards: number;
}

export interface Status {
  id: string;
  name: string;
  /** A card here is finished: it is never overdue. */
  done: boolean;
}

export type Priority = 0 | 1 | 2 | 3;

/** A card as the board carries it: the description is asked apart. */
export interface Card {
  id: string;
  status: string;
  title: string;
  priority: Priority;
  /** "YYYY-MM-DD", or "". */
  due: string;
  tags: string[];
  /** An agent's path, "@user" or "". */
  assignee: string;
  hasDescription: boolean;
  /** The first words of the description, without the marks. */
  excerpt?: string;
  /** The boxes of the description; absent when it has none. */
  checks?: { done: number; total: number };
  /** Absent when there is none. */
  commentCount?: number;
  attachmentCount?: number;
  createdBy: string;
  created: string;
  updatedBy: string;
  updated: string;
}

/** What card.get answers. */
export interface WholeCard extends Omit<Card, "hasDescription" | "excerpt" | "checks"> {
  board: string;
  description: string;
  /** Oldest first, as are the attachments. */
  comments: Comment[];
  attachments: Attachment[];
}

export interface Comment {
  id: string;
  /** "@user", or the path of an agent that may be gone. */
  author: string;
  text: string;
  created: string;
  /** "" when never edited. */
  edited: string;
}

export interface Attachment {
  id: string;
  name: string;
  /** In bytes. */
  size: number;
  author: string;
  created: string;
}

/** The open board; its cards come column by column, in order. */
export interface BoardView {
  type: "board";
  id: string;
  name: string;
  statuses: Status[];
  cards: Card[];
}

export type StepKind = "trigger" | "agent" | "condition" | "approval";

/** What a step does; an empty field is one still to fill. */
export type StepData =
  | { kind: "trigger"; cron: string }
  | { kind: "agent"; agent: string; task: string }
  | { kind: "condition"; agent: string; rule: string }
  | { kind: "approval"; question: string };

export type GraphNode = { id: string; name: string; x: number; y: number } & StepData;

export interface GraphEdge {
  id: string;
  from: string;
  to: string;
  /** The side of the condition the arrow leaves from; only those have one. */
  branch?: "yes" | "no";
}

export interface Graph {
  nodes: GraphNode[];
  edges: GraphEdge[];
}

export interface WorkflowSummary {
  id: string;
  name: string;
  /** "" runs only by hand. */
  cron: string;
  paused: boolean;
  /** Why Veronica paused it; "" when it did not. */
  halted: string;
  nextDue: string | null;
  /** The open run. */
  run?: { id: string; waiting: boolean };
}

export type RunState = "running" | "done" | "failed" | "stopped" | "skipped";
export type StepState = "queued" | "running" | "approval" | "done" | "failed" | "stopped" | "skipped";

export interface RunSummary {
  id: string;
  number: number;
  source: "manual" | "schedule" | "step";
  state: RunState;
  error: string;
  started: string;
  ended: string | null;
  waiting?: boolean;
}

/** The open workflow. */
export interface WorkflowView {
  type: "workflow";
  id: string;
  name: string;
  revision: number;
  graph: Graph;
  nextDue?: string;
  /** Steps tied to the trigger that lack a field. */
  missing?: string[];
  /** Newest first. */
  runs?: RunSummary[];
}

/** A step of a run; one not started has none. */
export interface RunStep {
  node: string;
  /** "" but for an agent step: the graph says who. */
  agent: string;
  state: StepState;
  input: string;
  output: string;
  error: string;
  careful: boolean;
  waiting?: boolean;
}

/** The open run, with the copy of the graph it follows. */
export interface RunView extends RunSummary {
  type: "workflowRun";
  workflow: string;
  graph: Graph;
  steps: RunStep[];
}

export type Message =
  | { type: "gone"; kind: "agent" | "channel"; path: string; to?: string }
  | { type: "hello"; protocol: number; version: string }
  | { type: "agents"; agents: Agent[]; spaces: Space[]; channels?: Channel[]; problems: string[] }
  | Conversation
  | Room
  | { type: "threads"; threads: ThreadSummary[] }
  | ThreadView
  | { type: "boards"; boards: BoardSummary[] }
  | BoardView
  | { type: "workflows"; workflows: WorkflowSummary[] }
  | WorkflowView
  | RunView
  | { type: "tasks"; tasks: TaskSummary[] }
  | { type: "jobs"; jobs: Job[] }
  | TaskView
  | { type: "marks"; marks: Record<string, Mark[]> }
  | { type: "answers"; path: string; answers: { at: string; emoji: string }[] }
  | { type: "provider"; kind: string; line: string }
  | { type: "voice"; model: string; percent: number }
  | ({ type: "call" } & import("./calling").Heard)
  | ({ type: "login"; id: string } & Login)
  | { type: "app"; id: string; url: string; open?: boolean }
  | { type: "terminal"; id: number; data: string; bytes: number }
  | { type: "terminal.end"; id: number; code: number | null }
  | { type: "response"; id: number; result?: unknown; error?: { message: string; fields?: FieldError[] } };

export interface AgentDefinition {
  name: string;
  space: string;
  description: string;
  responsabilidade: string;
  instructions: string;
  provider: string;
  backend: string;
  model: string;
  effort: string;
  workdir: string;
  mcp: string[] | null;
  falaComAgentes: boolean | null;
  /** "liberado" acts without asking; empty asks. */
  permissoes: string;
  /** What was allowed for good; only read. */
  liberados?: { kind: "command" | "files" | "app"; value: string }[];
  confereTermino: boolean | null;
  maxChamadas: number;
  gerenciaAgentes: boolean;
  apagaAgentesSemUsuario: boolean;
  gerenciaSemUsuario: boolean;
  avatar: string;
  avatarCor: string;
  /** The voice in a call: the gender ("f", "m" or empty) and the one chosen of each service. */
  vozGenero?: string;
  voz?: string;
  vozLocal?: string;
}

export interface Model {
  provider: string;
  backend: string;
  model: string;
  label: string;
}

export interface FormOptions {
  models: Model[];
  efforts: string[];
}

// Why there is no engine (Failure in src-tauri).
export type Failure =
  | { kind: "stopped"; detail: string }
  | { kind: "place"; distro: string; detail: string };

/** What a login shows while it waits. */
export interface Login {
  url: string;
  code: string;
  /** The page may show a code to be typed back. */
  paste: boolean;
}

/** A provider account. The key itself never comes to the app. */
export interface Account {
  id: string;
  kind: "claude-code" | "api" | "codex" | "muse" | "gemini";
  label: string;
  default?: boolean;
  keyHint?: string;
  /** The command that logs the account in, on a terminal. */
  login?: string;
  agents: string[];
  models: { id: string; name?: string; enabled: boolean }[];
}

export interface AccountStatus {
  state: string;
  detail?: string;
  email?: string;
}

/** A message of the chat that a thread was opened from. */
export interface Quote {
  kind: "user" | "text";
  text: string;
  at?: string;
}

export interface ThreadSummary {
  id: string;
  agent: string;
  root: Quote;
  replies: number;
  working?: boolean;
  asking?: boolean;
  /** How its last turn ended. */
  done?: boolean;
  failed?: boolean;
}

export interface ThreadView {
  type: "thread";
  id: string;
  agent: string;
  root: Quote;
  messages: { kind: "user" | "agent" | "error"; text: string; at: string; answers?: Answer[] }[];
  working?: boolean;
  /** What waits for the user; `path` is the thread's conversation. */
  permit?: Permission & { path: string };
}

export interface TaskSummary {
  id: string;
  agent: string;
  title: string;
  state: string;
  outcome: string;
  asking?: boolean;
}

/** What one task was asked and answered. */
export interface TaskView {
  type: "task";
  id: string;
  agent: string;
  title: string;
  state: string;
  outcome: string;
  entries: { kind: "brief" | "followup" | "answer" | "note"; text: string; at: string }[];
}

/** What a task waits to do: `path` is its conversation. */
export interface TaskPermission extends Permission {
  task: string;
  path: string;
}

/** One note an agent keeps beyond its conversation. */
export interface Note {
  id: string;
  text: string;
  essential: boolean;
  at: string;
}

/** A conversation that was put away. */
export interface Past {
  id: string;
  at: string;
  messages: number;
  preview: string;
}

/** What the user did to a message; root is the message as it was said. */
export interface Mark {
  id: string;
  root: Quote;
  reactions?: string[];
  pinned?: boolean;
  edited?: string;
  removedAt?: string;
}

export interface Change {
  react?: string;
  /** Sends the reaction as a message at once. */
  act?: boolean;
  /** What was missing, with 👎. */
  reason?: string;
  pin?: boolean;
  edit?: string;
  remove?: boolean;
}

/** A command an agent left running; `interrupted` when the app closed on it. */
export interface Job {
  id: string;
  agent: string;
  command: string;
  since: string;
  minutes: number;
  interrupted: boolean;
}

/** A library of documents in Markdown. */
export interface Library {
  name: string;
  folder: string;
  /** The folder is the user's own: removing the library keeps it. */
  linked: boolean;
  available: boolean;
}

/** What is in a library, by the paths inside it. */
export interface Tree {
  folders: string[];
  documents: string[];
  /** Documents past the limit, left out. */
  omitted: number;
}
