// What the card of a call that waits for the user shows.
import { appTool } from "./apps";
import { plain, plainKept, plainLine } from "./plain";
import { teamCard } from "./team";
import { workflowCard } from "./workflow-card";

export type PermitCard = { title: string; allow: string; deny: string; always: boolean } & (
  | { kind: "team"; warning?: string; rows: string[][] }
  | { kind: "skill"; name: string; description: string; source: string; files: string[]; warning?: string }
  | { kind: "file" }
  | { kind: "document"; library: string; path: string; content: string; target?: string }
  | { kind: "command" }
  | { kind: "app"; app: string; tool: string; raw: string }
  | { kind: "unknown"; raw: string }
);

const commands: Record<string, string> = {
  shell: "Executar este comando?",
  start_background: "Deixar este comando rodando em segundo plano?",
};

const files: Record<string, string> = {
  write_file: "Gravar este arquivo?",
  edit_file: "Alterar este arquivo?",
  delete_file: "Apagar este arquivo?",
};

// The two of the cards of a board: each call is asked, never allowed for good.
const attachments: Record<string, string> = {
  attach_file: "Anexar este arquivo ao cartão?",
  get_attachment: "Gravar este anexo na pasta?",
};

/** A tool it does not know is shown as it came, never as a file or a command. */
/** `account` is how the engine names the app a call goes to. */
export function permitCard(tool: string, input: Record<string, unknown>, account?: string | null): PermitCard {
  const usual = { allow: "Permitir", deny: "Negar", always: true };
  if (tool === "install_skill") {
    const { name, description, source, files: listed, exists } = input;
    if (typeof name === "string" && typeof description === "string" && typeof source === "string" && Array.isArray(listed)) {
      return {
        kind: "skill", title: "Instalar a skill?", allow: "Instalar", deny: "Agora não", always: false,
        name: plain(name), description: plainLine(description), source: plain(source), files: listed.map((f) => plain(String(f))),
        warning: exists ? `Já existe uma skill ${plain(name)}: instalar substitui a que está lá.` : undefined,
      };
    }
  }
  if (tool === "library_write") {
    const { library, path, content, base, target } = input;
    if (typeof library === "string" && typeof path === "string" && typeof content === "string") {
      return {
        kind: "document", title: base ? "Substituir este documento da Biblioteca?" : "Criar este documento na Biblioteca?",
        allow: "Gravar", deny: "Negar", always: false,
        library: plainLine(library), path: plain(path),
        // What is written is read before it is allowed, with nothing unseen.
        content: content.split("\n").map((line) => plainKept(line.replace(/\r$/, "").replaceAll("\t", "    "))).join("\n"),
        target: typeof target === "string" ? plain(target) : undefined,
      };
    }
  }
  const of = appTool(tool);
  if (of) {
    // What goes to the service is read before it is allowed.
    const raw = JSON.stringify(input, null, 2).split("\n").map((line) => plain(line)).join("\n");
    // The one that takes any command is asked each time.
    const always = !(tool === "gh__executar" || tool === "glab__executar");
    return { ...usual, always, kind: "app", title: `Alterar pelo ${account || of.app}?`, app: account || of.app, tool: plain(of.tool), raw };
  }
  const flow = workflowCard(tool, input);
  // What runs later is asked each time.
  if (flow) return { ...usual, kind: "team", always: false, ...flow };
  const team = teamCard(tool, input);
  if (team) return { ...usual, kind: "team", ...team };
  if (Object.hasOwn(commands, tool)) return { ...usual, kind: "command", title: commands[tool] };
  if (Object.hasOwn(files, tool)) return { ...usual, kind: "file", title: files[tool] };
  if (Object.hasOwn(attachments, tool)) return { ...usual, kind: "file", title: attachments[tool], always: false };
  return { ...usual, kind: "unknown", title: `Usar ${tool}?`, always: false, raw: JSON.stringify(input, null, 2) };
}
