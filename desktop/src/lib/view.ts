// What the screen shows, worked out from what the engine sends. No rules of
// veronica here: only words and grouping.
import { baseOf } from "./apps";
import type { icons } from "./icons";
import type { Agent, Entry, Failure, Space } from "./protocol";

const matching = (agents: Agent[], search: string) => {
  const q = search.trim().toLowerCase();
  return agents.filter((a) => !q || `${a.path} ${a.responsabilidade ?? ""}`.toLowerCase().includes(q));
};

/** The favorites, shown apart at the top, in the order of the list. */
export const starred = (agents: Agent[], search: string, favorites: string[]) =>
  matching(agents, search).filter((a) => favorites.includes(a.path));

/** The other agents: those with no space first, then the spaces in the user's order, by name without one. */
export function groups(agents: Agent[], spaces: Space[], search: string, order: string[] = [], favorites: string[] = []) {
  const found = matching(agents, search).filter((a) => !favorites.includes(a.path));
  const named = [...new Set([...spaces.map((s) => s.path), ...found.map((a) => a.space ?? "")])].filter(Boolean).sort();
  const rank = (space: string) => (order.indexOf(space) + 1 || order.length + 1);
  return ["", ...named.sort((x, y) => rank(x) - rank(y))]
    .map((space) => ({ space, agents: found.filter((a) => (a.space ?? "") === space) }))
    // A space with no agent at all shows too, to be seen once made.
    .filter((g) => g.agents.length > 0 || (!!g.space && !search.trim() && !agents.some((a) => a.space === g.space || a.space?.startsWith(g.space + "/"))));
}

/** What was typed as a name of space or group: lowercase, digits and hyphens. */
export const slug = (text: string) =>
  text
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-/, "")
    .slice(0, 40);

/** The name of the agent at path. */
export const lastName = (path: string) => path.slice(path.lastIndexOf("/") + 1);

/** The order with `from` taken to where `to` is. */
export function moveSpace(order: string[], from: string, to: string) {
  const at = order.indexOf(to);
  if (at < 0 || !order.includes(from)) return order;
  const rest = order.filter((s) => s !== from);
  rest.splice(at, 0, from);
  return rest;
}

/** Who the empty window offers to talk to: the favorites, or everyone without one. */
export function starters(agents: Agent[], favorites: string[]) {
  const starred = agents.filter((a) => favorites.includes(a.path));
  return starred.length ? starred : agents;
}

/** Who a new conversation is with, before the user chooses. */
export const startAgent = (agents: Agent[], last: string | null) => agents.find((a) => a.path === last) ?? agents.find((a) => a.fixed) ?? agents[0];

const asking = "esperando você";
export const openElsewhere = "ocupado (outra Veronica)";

export const busy = (state: string) => ["trabalhando", "aguardando vaga", "em espera"].includes(state);

export function preview(a: Agent): { text: string; attention: boolean } {
  const attention = a.state === asking || a.state === "com falha";
  if (a.state === "aguardando vaga") return { text: "Na fila", attention };
  if (a.state === openElsewhere) return { text: "Aberto em outra Veronica", attention };
  if (a.state === "trabalhando") return { text: a.last || a.task || "Trabalhando…", attention };
  if (a.commands && !attention) return { text: a.commands === 1 ? "1 comando em segundo plano" : `${a.commands} comandos em segundo plano`, attention };
  // What it answers for stands next to the name, not here.
  return { text: a.last || a.description || (attention ? a.state : "Pronto para começar"), attention };
}

/** A name as it is read: "maria-hill" is "Maria Hill"; "alpha-5" stays together. */
export const displayName = (name: string) =>
  name
    .split("-")
    .filter(Boolean)
    .reduce((out, part) => {
      const word = part[0].toUpperCase() + part.slice(1);
      return out ? out + (/^\d/.test(part) ? "-" : " ") + word : word;
    }, "");

const months = ["jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"];

export function shortTime(iso: string | undefined, now = new Date()): string {
  if (!iso) return "";
  const at = new Date(iso);
  const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const days = Math.round((day(now) - day(at)) / 86_400_000);
  const two = (n: number) => String(n).padStart(2, "0");
  if (days <= 0) return `${two(at.getHours())}:${two(at.getMinutes())}`;
  if (days === 1) return "ontem";
  if (at.getFullYear() !== now.getFullYear()) return `${two(at.getDate())}/${two(at.getMonth() + 1)}/${at.getFullYear() % 100}`;
  return `${at.getDate()} de ${months[at.getMonth()]}.`;
}

/** What the user last saw of each agent: a first sight counts as seen. */
export type Seen = Record<string, string>;

export function see(seen: Seen, agents: Agent[], shown?: string): Seen {
  let next = seen;
  for (const a of agents) {
    const at = a.lastAt ?? "";
    if (!(a.path in next) || (a.path === shown && next[a.path] !== at)) next = { ...next, [a.path]: at };
  }
  return next;
}

export const unseen = (a: Agent, seen: Seen) => !!a.lastAt && a.path in seen && (!seen[a.path] || Date.parse(a.lastAt) > Date.parse(seen[a.path]));

export type Block = { kind: "entry"; entry: Entry } | { kind: "tools"; items: Entry[] };

export function blocks(entries: Entry[]): Block[] {
  const out: Block[] = [];
  for (const entry of entries) {
    if (entry.kind !== "tool" && entry.kind !== "toolError") {
      out.push({ kind: "entry", entry });
      continue;
    }
    const last = out[out.length - 1];
    if (last?.kind === "tools") last.items.push(entry);
    else out.push({ kind: "tools", items: [entry] });
  }
  return out;
}

// The saved history carries the input as JSON; the live lines, a summary.
export function toolTarget(e: Entry): string {
  const text = e.text ?? "";
  try {
    const input = JSON.parse(text);
    // A skill is told by its name, not by the file read in it.
    if (e.name === "read_skill" && input.name) return input.file ? `${input.name} (${input.file})` : String(input.name);
    if (e.name === "install_skill" && input.source) return String(input.source);
    return String(input.path ?? input.file_path ?? input.command ?? input.url ?? text);
  } catch {
    return text;
  }
}

type IconName = keyof typeof icons;

interface Verb {
  icon: IconName;
  /** "Leu", followed by the target or by how many. */
  done: string;
  /** "ler", after "Não conseguiu". */
  todo: string;
  /** "Lendo", while it runs. */
  doing: string;
  one: string;
  many: string;
}

const verb = (icon: IconName, done: string, todo: string, doing: string, one: string, many = `${one}s`): Verb => ({ icon, done, todo, doing, one, many });

const verbs: Record<string, Verb> = {
  read_file: verb("file", "Leu", "ler", "Lendo", "arquivo"),
  write_file: verb("save", "Mudou", "escrever", "Escrevendo", "arquivo"),
  edit_file: verb("edit", "Mudou", "editar", "Editando", "arquivo"),
  delete_file: verb("trash", "Apagou", "apagar", "Apagando", "arquivo"),
  attach_file: verb("clip", "Anexou", "anexar", "Anexando", "arquivo"),
  get_attachment: verb("clip", "Pegou", "pegar", "Pegando", "anexo"),
  shell: verb("code", "Rodou", "rodar", "Rodando", "comando"),
  start_background: verb("code", "Iniciou em segundo plano", "iniciar", "Iniciando", "comando"),
  stop_background: verb("power", "Encerrou", "encerrar", "Encerrando", "comando"),
  fetch_url: verb("link", "Acessou", "acessar", "Acessando", "página"),
  read_skill: verb("book", "Leu", "ler", "Lendo", "skill"),
  install_skill: verb("book", "Pediu a instalação de", "instalar", "Instalando", "skill"),
  send_message: verb("thread", "Enviou", "enviar", "Enviando", "mensagem", "mensagens"),
  channel_reply: verb("thread", "Respondeu", "responder", "Respondendo", "mensagem", "mensagens"),
  channel_history: verb("thread", "Consultou", "consultar", "Consultando", "histórico"),
  history_search: verb("search", "Pesquisou", "pesquisar", "Pesquisando", "histórico"),
  history_read: verb("search", "Consultou", "consultar", "Consultando", "histórico"),
  start_task: verb("agent", "Delegou", "delegar", "Delegando", "tarefa"),
  message_task: verb("agent", "Orientou", "orientar", "Orientando", "tarefa"),
  channel_assign: verb("agent", "Delegou", "delegar", "Delegando", "tarefa"),
  channel_transfer: verb("agent", "Transferiu", "transferir", "Transferindo", "tarefa"),
  close_task: verb("check", "Encerrou", "encerrar", "Encerrando", "tarefa"),
  remember: verb("spark", "Anotou", "anotar", "Anotando", "lembrança"),
  forget_memory: verb("spark", "Esqueceu", "esquecer", "Esquecendo", "lembrança"),
  search_memories: verb("search", "Pesquisou", "pesquisar", "Pesquisando", "memória"),
  list_boards: verb("columns", "Consultou", "consultar", "Consultando", "lista de quadros", "listas de quadros"),
  read_board: verb("columns", "Consultou", "consultar", "Consultando", "quadro"),
  create_board: verb("columns", "Criou", "criar", "Criando", "quadro"),
  create_card: verb("columns", "Criou", "criar", "Criando", "cartão", "cartões"),
  update_card: verb("columns", "Atualizou", "atualizar", "Atualizando", "cartão", "cartões"),
  comment_card: verb("columns", "Comentou em", "comentar em", "Comentando em", "cartão", "cartões"),
  delete_card: verb("trash", "Apagou", "apagar", "Apagando", "cartão", "cartões"),
  list_workflows: verb("columns", "Consultou", "consultar", "Consultando", "lista de workflows", "listas de workflows"),
  save_workflow: verb("columns", "Gravou", "gravar", "Gravando", "workflow"),
  list_team: verb("group", "Consultou", "consultar", "Consultando", "equipe"),
  get_call: verb("speaker", "Consultou", "consultar", "Consultando", "ligação", "ligações"),
  set_call: verb("speaker", "Configurou", "configurar", "Configurando", "ligação", "ligações"),
  install_local_voice: verb("speaker", "Baixou", "baixar", "Baixando", "voz local", "vozes locais"),
  connect_elevenlabs: verb("speaker", "Abriu o login da", "abrir o login da", "Abrindo o login da", "ElevenLabs"),
  list_models: verb("chip", "Consultou", "consultar", "Consultando", "lista de modelos", "listas de modelos"),
  get_agent: verb("group", "Consultou", "consultar", "Consultando", "agente"),
  create_agent: verb("group", "Criou", "criar", "Criando", "agente"),
  update_agent: verb("group", "Alterou", "alterar", "Alterando", "agente"),
  delete_agent: verb("trash", "Excluiu", "excluir", "Excluindo", "agente"),
  create_space: verb("folder", "Criou", "criar", "Criando", "espaço"),
  update_space: verb("folder", "Alterou", "alterar", "Alterando", "espaço"),
  delete_space: verb("trash", "Excluiu", "excluir", "Excluindo", "espaço"),
  create_channel: verb("group", "Criou", "criar", "Criando", "canal", "canais"),
  update_channel: verb("group", "Alterou", "alterar", "Alterando", "canal", "canais"),
  delete_channel: verb("trash", "Excluiu", "excluir", "Excluindo", "canal", "canais"),
  show_ui: verb("blocks", "Montou", "montar", "Montando", "interface"),
};

// A tool of an app is "id__tool"; a server the user added, "mcp-name-code__tool".
function appTool(name: string) {
  const at = name.indexOf("__");
  if (at < 1) return;
  const id = name.slice(0, at);
  const own = id.startsWith("mcp-") ? id.slice(4).replace(/-[a-z0-9]+$/, "") : baseOf(id);
  return { app: displayName(own), tool: name.slice(at + 2).replace(/[_-]+/g, " ") };
}

function verbOf(name: string): Verb {
  if (verbs[name]) return verbs[name];
  const app = appTool(name);
  if (app) return verb("plug", "Usou", "usar", "Usando", app.app, app.app);
  return verb("blocks", "Usou", "usar", "Usando", "ferramenta");
}

const object = (text: string): Record<string, unknown> | null => {
  try {
    const value = JSON.parse(text);
    return value && typeof value === "object" && !Array.isArray(value) ? value : null;
  } catch {
    return null;
  }
};

// What a call is about, when its input has no path, command or address.
const about = ["name", "title", "query", "to", "agent", "path", "text"];


// The tools that are asked for the words of what they do. In any other, a
// "description" is something the call writes, not what is said of it.
const explained = ["read_file", "write_file", "edit_file", "shell", "fetch_url", "start_background"];

export interface Step {
  icon: IconName;
  /** What the agent said it was doing; empty when it said nothing. */
  note: string;
  action: string;
  /** Short, to stand on the line. */
  target: string;
  /** All of it, when the line cannot hold it. */
  full: string;
  /** The path or address as it came, told when the pointer rests on the line. */
  hint: string;
  result: string;
  error: string;
  /** When it ran, and when it ended if that is known. */
  at?: string;
  end?: string;
}

const short = (t: string) => (/\s/.test(t) ? t.replace(/\s+/g, " ").trim() : (t.replace(/\/+$/, "").split("/").pop() || t));

function step(call: Entry): Step & { name: string } {
  const name = call.name ?? "";
  const v = verbOf(name);
  const app = appTool(name);
  const text = call.text ?? "";
  const input = object(text);
  let target = toolTarget(call);
  if (input && target === text) target = String(about.map((k) => input[k]).find((x) => typeof x === "string" && x) ?? "");
  // A page is told by its address, not by the last piece of it.
  const line = name === "fetch_url" ? target.replace(/^https?:\/\//, "") : short(target);
  const known = !!verbs[name];
  const action = app ? `${app.app}: ${app.tool}` : known ? (target ? v.done : `${v.done} ${v.one}`) : `Usou ${name.replace(/_/g, " ")}`;
  let full = target.includes("\n") || target.length > 60 ? target : "";
  if (input && (!known || app) && Object.keys(input).length) full = JSON.stringify(input, null, 2);
  // What an edit answers only repeats the path.
  const at = /^(?:edited|wrote) .*\(line (\d+)\)$/.exec(call.result ?? "");
  const result = at ? `A partir da linha ${at[1]}` : (call.result ?? "");
  const note = explained.includes(name) && typeof input?.description === "string" ? input.description.trim() : "";
  return { name, note, icon: v.icon, action, target: line, full, hint: target, result, error: "", at: call.at, end: call.end };
}

/** What a running tool is doing, in words; `given` is its input, as JSON. */
export function toolRunning(name: string, given = ""): string {
  // The engine itself waits, and says for what.
  if (name.includes(" ")) return name[0].toUpperCase() + name.slice(1);
  const v = verbOf(name);
  const app = appTool(name);
  const { note, target } = step({ kind: "tool", name, text: given === "{}" ? "" : given });
  if (note) return target ? `${note} · ${target}` : note;
  if (app) return target ? `Usando ${app.app}: ${app.tool} · ${target}` : `Usando ${app.app}…`;
  if (v !== verbs[name]) return "Usando uma ferramenta…";
  if (!target) return `${v.doing} ${v.one}…`;
  return explained.includes(name) ? `${v.doing} ${target}` : `${v.doing} ${v.one} · ${target}`;
}

/** The last sentence the model finished of what it is thinking: one still
 * being written would grow under the eyes. */
export function thoughtLine(thought: string): string {
  const lines = thought.replace(/`/g, "").split("\n");
  const said = lines.flatMap((line, i) => {
    const title = /^\s*(?:\*\*.+\*\*|#+ .+)\s*$/.test(line);
    const pieces = line.replace(/\*\*/g, "").replace(/^\s*#+ /, "").split(/(?<=[.!?…:])\s+/).map((p) => p.trim()).filter(Boolean);
    return pieces.map((text, n) => ({ text, whole: title || i < lines.length - 1 || n < pieces.length - 1 || /[.!?…:]$/.test(text) }));
  });
  return (said.filter((p) => p.whole).at(-1) ?? said.at(-1))?.text ?? "";
}

/** The calls of a run of tools, each with its failure when it is clear whose it is. */
export function toolSteps(items: Entry[]): Step[] {
  const out: (Step & { name: string })[] = [];
  for (const e of items) {
    if (e.kind === "tool") {
      out.push(step(e));
      continue;
    }
    const text = e.text ?? "";
    const name = /^([\w-]+): /.exec(text)?.[1] ?? "";
    let error = text;
    while (name && error.startsWith(`${name}: `)) error = error.slice(name.length + 2);
    // Successes say nothing, so with two calls of a name no one can tell which failed.
    const calls = out.filter((s) => s.name === name);
    const v = verbOf(name);
    const app = appTool(name);
    const failed = app ? `Falha em ${app.app}: ${app.tool}` : verbs[name] ? `Não conseguiu ${v.todo} ${v.one}` : "Falha";
    if (calls.length === 1 && !calls[0].error) {
      const s = calls[0];
      s.error = error;
      s.action = app ? failed : verbs[name] ? `Não conseguiu ${v.todo}${s.target ? "" : ` ${v.one}`}` : `Falha em ${name.replace(/_/g, " ")}`;
    } else {
      out.push({ name, note: "", icon: v.icon, action: failed, target: "", full: "", hint: "", result: "", error, at: e.at });
    }
  }
  return out.map(({ name: _, ...s }) => s);
}

/** A run of tools on one line: how many of each thing was done. */
export function toolsSummary(items: Entry[]): { title: string; failures: number } {
  const calls = items.filter((e) => e.kind === "tool");
  const failures = items.length - calls.length;
  // A failure with no call to it says itself what it was.
  if (!calls.length) return { title: failures === 1 ? toolSteps(items)[0].action : `${failures} falhas`, failures };
  const kinds = new Map<string, { v: Verb; n: number }>();
  for (const c of calls) {
    const v = verbOf(c.name ?? "");
    const key = `${v.done} ${v.one}`;
    kinds.set(key, { v, n: (kinds.get(key)?.n ?? 0) + 1 });
  }
  const said = [...kinds.values()].map(({ v, n }) => (v.icon === "plug" ? `${v.done} ${v.one}` : `${v.done} ${n} ${n > 1 ? v.many : v.one}`));
  return { title: said.map((t, i) => (i ? t[0].toLowerCase() + t.slice(1) : t)).join(", "), failures };
}

/** The answers as the engine takes them, or null while one is missing. */
export function answersFor(picked: number[][], other: string[]) {
  const answers = picked.map((p, i) => ({ picked: p, other: (other[i] ?? "").trim() }));
  return answers.every((a) => a.picked.length > 0 || a.other) ? answers : null;
}

export function failureText(f: Failure): { title: string; detail: string } {
  switch (f.kind) {
    case "stopped":
      return { title: "O motor parou", detail: f.detail };
    case "place":
      return { title: `A Veronica não está rodando no ${f.distro}`, detail: f.detail };
  }
}

/** What the composer says the agent may do on the machine. */
export const access = (a: Agent | undefined) => (a?.liberado ? "Acesso total" : "Pede permissão");

export const accessHint = (a: Agent | undefined) =>
  a?.liberado ? "O agente usa a máquina sem pedir permissão" : "O agente pergunta antes de executar comandos e alterar arquivos";

/** How a task stands, in words. */
export const taskState = (t: { state: string; outcome: string; asking?: boolean }) =>
  t.asking ? "esperando você" : t.state === "parada" && t.outcome ? t.outcome : t.state;

/** What the composer calls the agent's working folder. */
export const folderName = (path: string) => (path ? (path.split(/[\\/]/).filter(Boolean).pop() ?? path) : "Pasta padrão");

/** How long something has been running, as of `now` (milliseconds). */
export function elapsed(since: string, now: number): string {
  const s = Math.max(0, Math.floor((now - Date.parse(since)) / 1000));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.floor(s / 60)} min ${String(s % 60).padStart(2, "0")} s`;
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`;
}

/** The time of day of a step, with the day when it was not today. */
export function stepTime(at: string, now = new Date()): string {
  const d = new Date(at);
  const time = d.toLocaleTimeString("pt-BR");
  return d.toDateString() === now.toDateString() ? time : `${d.toLocaleDateString("pt-BR", { day: "2-digit", month: "2-digit" })} ${time}`;
}

/** How long a step took. */
export const took = (at: string, end: string) => (Date.parse(end) - Date.parse(at) < 1000 ? "<1 s" : elapsed(at, Date.parse(end)));

/** Where the empty conversation can send the user. */
export type Visit = "apps" | "skills" | "boards" | "new";
