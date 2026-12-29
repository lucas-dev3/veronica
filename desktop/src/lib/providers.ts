// The three providers the app installs and logs in.
import type { Client } from "./client";
import type { Account, AccountStatus } from "./protocol";
import { slug } from "./view";

export type Provider = "claude-code" | "codex" | "muse" | "gemini";

export const providers: { kind: Provider; name: string; color: string; about: string }[] = [
  { kind: "claude-code", name: "Claude", color: "#d97757", about: "Claude Code, da Anthropic. Usa o seu plano Claude." },
  { kind: "codex", name: "ChatGPT", color: "var(--text)", about: "Codex, da OpenAI. Usa o seu plano ChatGPT." },
  { kind: "muse", name: "Muse", color: "#3b8cff", about: "Muse Code, da Meta. Usa o seu plano Meta." },
  { kind: "gemini", name: "Gemini", color: "#8ab4f8", about: "Gemini CLI, do Google. Usa uma chave de API, paga pelo uso." },
];

/** The id and name of one more account of a provider. */
export function newAccount(kind: Provider, taken: string[]): { id: string; label: string } {
  const base = providers.find((p) => p.kind === kind)!.name;
  for (let n = 1; ; n++) {
    const label = n > 1 ? `${base} ${n}` : base;
    const id = slug(kind === "codex" ? (n > 1 ? `codex ${n}` : "codex") : label);
    if (!taken.includes(id)) return { id, label };
  }
}

export function stateText(s: AccountStatus | undefined): string {
  if (!s) return "Conferindo…";
  if (s.state === "logada") return s.email ? `Pronto · ${s.email}` : "Pronto";
  return s.detail || (s.state === "sem login" ? "Falta entrar" : s.state);
}

export type AccountKind = Account["kind"];

/** Logs in; however it ends, `stands` learns how the account is. */
export async function signIn(call: Client["call"], id: string, stands: (s: AccountStatus) => void) {
  try {
    stands(await call<AccountStatus>("account.login", { id }));
  } catch (e) {
    stands(await call<AccountStatus>("account.check", { id }).catch(() => ({ state: "erro", detail: "não deu para conferir" })));
    throw e;
  }
}

/** How a model of an account reads: its name, what is under it, and whether
    it is a shortcut to whatever version is newest. */
export function modelName(m: Account["models"][number]): { name: string; detail: string; alias: boolean } {
  const title = (word: string) => word[0].toUpperCase() + word.slice(1);
  if (m.name?.startsWith("alias: ")) return { name: title(m.id), detail: "sempre a versão mais nova", alias: true };
  const version = /^claude-([a-z]+)-(\d+(?:-\d+)?)$/.exec(m.id);
  const name = m.name || (version ? `${title(version[1])} ${version[2].replace("-", ".")}` : m.id);
  return { name, detail: name === m.id ? "" : m.id, alias: false };
}
