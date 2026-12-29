import type { TaskPermission, Job, TaskSummary, TaskView, GroupPermission, Activity, Agent, Channel, Entry, Line, Message, Pending, Room, RoomMessage, RoomTask, Space, ThreadSummary, ThreadView, Mark, Login, Permission, BoardSummary, BoardView, UiForm, WorkflowSummary, WorkflowView, RunView } from "./protocol";

export interface Chat {
  path: string;
  history: Entry[];
  lines: Map<number, Line>;
  state: string;
  error?: string;
  question?: Pending;
  form?: UiForm;
  permit?: Permission;
  taskPermits?: TaskPermission[];
  /** How many notes the agent keeps. */
  notes?: number;
  /** With whom there are messages that wait for the user. */
  held?: string[];
  activity?: Activity;
}

export interface OpenRoom {
  name: string;
  /** False until the engine sends the transcript. */
  loaded: boolean;
  messages: RoomMessage[];
  tasks: RoomTask[];
  routing: boolean;
  permits: GroupPermission[];
}

export interface State {
  /** How far the download of a voice model is. */
  voice?: { model: string; percent: number };
  version: string;
  agents: Agent[];
  spaces: Space[];
  channels: Channel[];
  room: OpenRoom | null;
  problems: string[];
  chat: Chat | null;
  threads: ThreadSummary[];
  /** The thread the engine sends: the one last opened. */
  thread: ThreadView | null;
  tasks: TaskSummary[];
  jobs: Job[];
  /** The task the engine sends: the one last opened. */
  task: TaskView | null;
  /** By conversation: an agent's path, "#group" or "thread:id". */
  marks: Record<string, Mark[]>;
  /** What the agent of `path` did with each message of the user, by its time. */
  answers: { path: string; by: Record<string, string> };
  /** The last line of each download, by provider. */
  downloads: Record<string, string>;
  /** What each login that waits is showing, by account. */
  logins: Record<string, Login>;
  /** The address each login of an app that waits is showing. */
  appLogins: Record<string, string>;
  /** The kanban boards; the engine says nothing while there was never one. */
  boards: BoardSummary[];
  /** The board the engine sends: the one last opened. */
  board: BoardView | null;
  /** The engine says nothing while there was never one. */
  workflows: WorkflowSummary[];
  /** The workflow and the run the engine sends: the ones last opened. */
  workflow: WorkflowView | null;
  workflowRun: RunView | null;
}

export const initial = (): State => ({ version: "", agents: [], spaces: [], channels: [], room: null, problems: [], chat: null, threads: [], thread: null, tasks: [], jobs: [], task: null, marks: {}, answers: { path: "", by: {} }, downloads: {}, logins: {}, appLogins: {}, boards: [], board: null, workflows: [], workflow: null, workflowRun: null });

export const open = (state: State, path: string | null): State => ({
  ...state,
  chat: path === null ? null : { path, history: [], lines: new Map(), state: "" },
});

export const openRoom = (state: State, name: string): State => ({
  ...state,
  room: { name, loaded: false, messages: [], tasks: [], routing: false, permits: [] },
});

function inRoom(state: State, m: Room): State {
  const room = state.room;
  if (!room || room.name !== m.name) return state;
  const messages = [...(m.reset ? [] : room.messages), ...m.messages];
  return { ...state, room: { name: room.name, loaded: true, messages, tasks: m.tasks, routing: !!m.routing, permits: m.permits ?? [] } };
}

export function reduce(state: State, m: Message): State {
  switch (m.type) {
    case "hello":
      return { ...state, version: m.version };
    case "agents":
      return { ...state, agents: m.agents, spaces: m.spaces, channels: m.channels ?? [], problems: m.problems };
    case "voice":
      return { ...state, voice: { model: m.model, percent: m.percent } };
    case "provider":
      return { ...state, downloads: { ...state.downloads, [m.kind]: m.line } };
    case "login":
      return { ...state, logins: { ...state.logins, [m.id]: { url: m.url, code: m.code, paste: m.paste } } };
    case "app":
      return { ...state, appLogins: { ...state.appLogins, [m.id]: m.url } };
    case "marks":
      return { ...state, marks: m.marks };
    case "answers":
      return { ...state, answers: { path: m.path, by: Object.fromEntries(m.answers.map((a) => [a.at, a.emoji])) } };
    case "threads":
      return { ...state, threads: m.threads };
    case "jobs":
      return { ...state, jobs: m.jobs };
    case "boards":
      // Deleting the open board sends nothing about it: it only leaves the list.
      return { ...state, boards: m.boards, board: m.boards.some((b) => b.id === state.board?.id) ? state.board : null };
    case "board":
      return { ...state, board: m };
    case "workflows": {
      // Deleting the open one sends nothing about it: it only leaves the list.
      const there = (id?: string) => m.workflows.some((w) => w.id === id);
      return {
        ...state,
        workflows: m.workflows,
        workflow: there(state.workflow?.id) ? state.workflow : null,
        workflowRun: there(state.workflowRun?.workflow) ? state.workflowRun : null,
      };
    }
    case "workflow":
      return { ...state, workflow: m };
    case "workflowRun":
      return { ...state, workflowRun: m };
    case "tasks":
      return { ...state, tasks: m.tasks };
    case "task":
      return { ...state, task: m };
    case "thread":
      return { ...state, thread: m };
    case "channel":
      return inRoom(state, m);
    case "conversation": {
      const chat = state.chat;
      if (!chat || chat.path !== m.path) return state;
      const lines = new Map(m.reset ? [] : chat.lines);
      for (const line of m.lines ?? []) lines.set(line.index, line);
      return {
        ...state,
        chat: {
          path: chat.path,
          history: m.reset ? (m.history ?? []) : chat.history,
          lines,
          state: m.state,
          error: m.error,
          question: m.question,
          form: m.form,
          permit: m.permit,
          taskPermits: m.taskPermits,
          notes: m.notes,
          held: m.held,
          activity: m.activity,
        },
      };
    }
    default:
      return state;
  }
}

/** The open conversation, oldest first. */
export function entries(state: State): Entry[] {
  if (!state.chat) return [];
  const lines = [...state.chat.lines.values()].sort((a, b) => a.index - b.index);
  return [...state.chat.history, ...lines];
}
