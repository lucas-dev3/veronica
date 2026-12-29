// The boards of the canned engine: enough of the rules to see the screen answer
// and refuse. `#sem-quadros` starts with none; `#lento` takes its time to answer.
// Development only.
import type { Card, Status, WholeCard } from "../lib/protocol";

type Kept = Omit<WholeCard, "board">;
type Board = { id: string; name: string; statuses: Status[]; cards: Kept[] };

export function kanban(say: (m: object) => void) {
  let made = 0;
  const id = (kind: string) => `${kind}${++made}`;
  const ago = (days: number) => new Date(Date.now() - days * 86_400_000);
  const day = (days: number) => ago(days).toLocaleDateString("sv");
  const card = (status: string, title: string, more: Partial<Kept> = {}): Kept => ({
    id: id("c"), status, title, description: "", priority: 0, due: "", tags: [], assignee: "", comments: [], attachments: [],
    createdBy: "@user", created: ago(3).toISOString(), updatedBy: "@user", updated: ago(1).toISOString(), ...more,
  });
  const fresh = (name: string): Board => ({
    id: id("b"), name, cards: [],
    statuses: [["A fazer", false], ["Fazendo", false], ["Feito", true]].map(([n, done]) => ({ id: id("s"), name: n as string, done: done as boolean })),
  });

  const boards: Board[] = [];
  /** The content of each attachment, in base64. */
  const bytes = new Map<string, string>();
  if (location.hash !== "#sem-quadros") {
    const launch = fresh("Lançamento de março");
    const [todo, doing, done] = launch.statuses.map((s) => s.id);
    launch.cards = [
      card(todo, "Escrever o anúncio da abertura", { priority: 3, due: day(2), tags: ["texto", "site"], assignee: "empresa/redator", description: "Três parágrafos sobre a abertura, com preço e data.\n\n- [x] Rascunho\n- [x] Revisar o tom\n- [ ] Aprovar\n- [ ] Publicar" }),
      card(todo, "Levantar os números de março do ano passado", { priority: 2, due: day(0), tags: ["vendas"], description: "Comparar as vendas semana a semana.\n\n- [x] Exportar\n- [ ] Conferir", assignee: "empresa/analista", updatedBy: "empresa/analista", updated: ago(0).toISOString() }),
      card(todo, "Escolher as fotos", { due: day(-9) }),
      card(doing, "Página de inscrição", { priority: 1, tags: ["site"], assignee: "@user", description: "Formulário, confirmação por e-mail e página de obrigado.\n\n- [x] Formulário\n- [x] Domínio\n- [x] Preço\n- [ ] E-mail" }),
      card(done, "Definir o preço", { due: day(12), tags: ["vendas"], assignee: "@user" }),
    ];
    const [announce] = launch.cards;
    const said = (author: string, days: number, text: string, edited = "") => ({ id: id("m"), author, text, created: ago(days).toISOString(), edited });
    announce.comments = [
      said("empresa/redator", 2, "Rascunho pronto. Ficaram **duas dúvidas**:\n\n- o preço entra no texto?\n- cito a data da abertura?"),
      said("@user", 1, "Entra, sim. A data também.", ago(0).toISOString()),
      said("empresa/estagiario", 0, "Conferi os números antes de sair. Veja <https://example.com/relatorio-com-um-endereco-bem-comprido-que-precisa-quebrar-a-linha-para-caber>."),
    ];
    const held = (name: string, author: string, data: string) => {
      const made = { id: id("a"), name, size: atob(data).length, author, created: ago(1).toISOString() };
      bytes.set(made.id, data);
      return made;
    };
    announce.attachments = [
      held("foto-da-vitrine.png", "@user", "iVBORw0KGgoAAAANSUhEUgAAAAgAAAAICAIAAABLbSncAAAAEklEQVR4nGNQmeSIFTEMLQkACWJXARfc+5MAAAAASUVORK5CYII="),
      held("anuncio-rascunho-com-um-nome-comprido-para-testar-o-corte.md", "empresa/redator", btoa("# Abertura\n")),
    ];
    boards.push(launch, fresh("Casa"));
  }
  let open = "";

  // As the engine sums a description up.
  const summary = (text: string) => {
    const boxes = [...text.matchAll(/^\s*[-*] \[([ xX])\]/gm)];
    const excerpt = text.split("\n").filter((l) => !l.trim().startsWith("#")).map((l) => l.replace(/^\s*[-*] (\[[ xX]\])?/, "").replace(/[*`]/g, "").trim()).filter(Boolean).join(" ").slice(0, 140);
    return { ...(excerpt && { excerpt }), ...(boxes.length && { checks: { done: boxes.filter((b) => b[1] !== " ").length, total: boxes.length } }) };
  };

  const push = () => {
    say({ type: "boards", boards: boards.map((b) => ({ id: b.id, name: b.name, cards: b.cards.length })) });
    const b = boards.find((x) => x.id === open);
    if (!b) return;
    const cards: Card[] = b.statuses.flatMap((s) => b.cards.filter((c) => c.status === s.id)).map(({ description, comments, attachments, ...c }) => ({
      ...c,
      hasDescription: !!description,
      ...summary(description),
      ...(comments.length && { commentCount: comments.length }),
      ...(attachments.length && { attachmentCount: attachments.length }),
    }));
    say({ type: "board", id: b.id, name: b.name, statuses: b.statuses, cards: structuredClone(cards) });
  };

  const refuse = (message: string): never => {
    throw new Error(message);
  };
  const boardOf = (status: string) => boards.find((b) => b.statuses.some((s) => s.id === status)) ?? refuse("o status não existe mais");
  const find = (cardId: string) => {
    const board = boards.find((b) => b.cards.some((c) => c.id === cardId)) ?? refuse("o cartão não existe mais");
    return { board, card: board.cards.find((c) => c.id === cardId)! };
  };
  const named = (name: string, what: string, others: string[]) => {
    const n = (name ?? "").trim();
    if (!n) refuse(`o nome do ${what} está vazio`);
    if (others.some((o) => o.toLowerCase() === n.toLowerCase())) refuse(`já existe um ${what} com o nome "${n}"`);
    return n;
  };
  const touch = (c: Kept) => Object.assign(c, { updatedBy: "@user", updated: new Date().toISOString() });

  const holder = (what: "comments" | "attachments", one: string, gone: string) => {
    const card = boards.flatMap((b) => b.cards).find((c) => c[what].some((x) => x.id === one)) ?? refuse(gone);
    return { card, at: card[what].findIndex((x) => x.id === one) };
  };
  const words = (text: string) => {
    if (!text?.trim()) refuse("o comentário está vazio");
    if (text.length > 5000) refuse("o comentário passa de 5000 caracteres");
    return text;
  };

  function notes(method: string, p: any): unknown {
    const now = new Date().toISOString();
    if (method === "comment.add") {
      const { card } = find(p.card);
      const text = words(p.text);
      if (text.includes("recuse")) refuse("o cartão já tem 200 comentários, o máximo");
      const made = { id: id("m"), author: "@user", text, created: now, edited: "" };
      card.comments.push(made);
      touch(card);
      // An agent answers a while later, to see a comment arrive on an open card.
      if (text.includes("responda")) {
        setTimeout(() => {
          card.comments.push({ id: id("m"), author: "empresa/analista", text: "Anotado. Volto a escrever quando terminar.", created: new Date().toISOString(), edited: "" });
          Object.assign(card, { updatedBy: "empresa/analista", updated: new Date().toISOString() });
          push();
        }, 3000);
      }
      return { id: made.id };
    }
    if (method.startsWith("comment.")) {
      const { card, at } = holder("comments", p.id, "o comentário não existe mais");
      if (method === "comment.update") Object.assign(card.comments[at], { text: words(p.text), edited: now });
      else card.comments.splice(at, 1);
      touch(card);
      return null;
    }
    if (method === "attachment.add") {
      const { card } = find(p.card);
      if (card.attachments.length >= 20) refuse("o cartão já tem 20 anexos, o máximo");
      const made = { id: id("a"), name: p.name, size: atob(p.data).length, author: "@user", created: now };
      bytes.set(made.id, p.data);
      card.attachments.push(made);
      touch(card);
      return { id: made.id };
    }
    const { card, at } = holder("attachments", p.id, "o anexo não existe mais");
    const one = card.attachments[at];
    if (method === "attachment.get") return { name: one.name, data: bytes.get(one.id) };
    if (method === "attachment.path") return { path: `/home/voce/.config/veronica/anexos/${one.id}/${one.name}` };
    card.attachments.splice(at, 1);
    bytes.delete(one.id);
    touch(card);
    return null;
  }

  function run(method: string, p: any): unknown {
    if (method.startsWith("comment.") || method.startsWith("attachment.")) return notes(method, p);
    const board = boards.find((b) => b.id === (p.board ?? p.id));
    switch (method) {
      case "board.open":
        open = board?.id ?? refuse("o quadro não existe mais");
        return null;
      case "board.close":
        open = "";
        return null;
      case "board.create": {
        const b = fresh(named(p.name, "quadro", boards.map((x) => x.name)));
        boards.push(b);
        return { id: b.id };
      }
      case "board.rename":
        board!.name = named(p.name, "quadro", boards.filter((x) => x !== board).map((x) => x.name));
        return null;
      case "board.delete":
        boards.splice(boards.indexOf(board!), 1);
        return null;
      case "status.add": {
        const status = { id: id("s"), name: named(p.name, "status", board!.statuses.map((s) => s.name)), done: false };
        board!.statuses.push(status);
        return { id: status.id };
      }
    }
    if (method.startsWith("status.")) {
      const b = boardOf(p.id);
      const at = b.statuses.findIndex((s) => s.id === p.id);
      const status = b.statuses[at];
      if (method === "status.update") {
        if (p.name !== undefined) status.name = named(p.name, "status", b.statuses.filter((s) => s !== status).map((s) => s.name));
        if (p.done !== undefined) status.done = p.done;
      } else if (method === "status.move") {
        b.statuses.splice(at, 1);
        b.statuses.splice(p.index, 0, status);
      } else {
        if (b.statuses.length === 1) refuse("o quadro precisa de pelo menos um status");
        const held = b.cards.filter((c) => c.status === p.id);
        if (held.length && !p.moveTo) refuse("o status tem cartões: escolha o status que vai recebê-los");
        b.cards = [...b.cards.filter((c) => c.status !== p.id), ...held.map((c) => ({ ...c, status: p.moveTo }))];
        b.statuses.splice(at, 1);
      }
      return null;
    }
    if (p.title !== undefined && !p.title.trim()) refuse("o título está vazio");
    if (p.title?.length > 200) refuse("o título passa de 200 caracteres");
    if (method === "card.create") {
      const { status, title, ...rest } = p;
      const made = card(status, title ?? refuse("o título está vazio"), { ...rest, created: new Date().toISOString(), updated: new Date().toISOString() });
      boardOf(status).cards.push(made);
      return { id: made.id };
    }
    const found = find(p.id);
    if (method === "card.get") return structuredClone({ ...found.card, board: found.board.id });
    if (method === "card.update") {
      const { id: _, ...fields } = p;
      Object.assign(touch(found.card), fields);
    } else if (method === "card.move") {
      if (!found.board.statuses.some((s) => s.id === p.status)) refuse("o status não existe mais");
      const rest = found.board.cards.filter((c) => c !== found.card);
      const column = rest.filter((c) => c.status === p.status);
      column.splice(p.index ?? column.length, 0, Object.assign(touch(found.card), { status: p.status }));
      found.board.cards = [...rest.filter((c) => c.status !== p.status), ...column];
    } else if (method === "card.delete") {
      found.board.cards = found.board.cards.filter((c) => c !== found.card);
    }
    return null;
  }

  return {
    start: push,
    /** Answers a kanban request, the new picture first; false for the others. */
    send(r: { id: number; method: string; params?: object }) {
      if (!/^(board|status|card|comment|attachment)\./.test(r.method)) return false;
      const answer = () => {
        try {
          const result = run(r.method, r.params ?? {});
          push();
          say({ type: "response", id: r.id, result });
        } catch (e) {
          push();
          say({ type: "response", id: r.id, error: { message: (e as Error).message } });
        }
      };
      if (location.hash === "#lento") setTimeout(answer, 1500);
      else answer();
      return true;
    },
  };
}
