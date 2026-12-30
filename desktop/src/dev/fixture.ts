// A canned engine, to see the screens in a plain browser. Development only.
import session from "./session.json";
import type { EngineEvent, Transport } from "../lib/client";
import type { Mark } from "../lib/protocol";
import { kanban } from "./kanban";
import { workflows } from "./workflows";

const now = new Date().toISOString();
const agent = (name: string, space: string, state: string, responsabilidade: string, last: string, avatar = "", avatarCor = "") => ({
  avatar, avatarCor,
  path: space ? `${space}/${name}` : name, name, space, state, responsabilidade, last, lastAt: now, model: "sonnet",
});

function codeView(kind: string) {
  const view = { root: "/home/voce/projeto", head: "feat/ajuste", base: "main", bases: ["main", "origin/main"], from: "a", to: "b" };
  if (kind === "files") return { ...view, files: [".gitignore", "README.md", "package.json", "Dockerfile", "app.py", "tsconfig.json", "eslint.config.mjs", "docs/guia.md", "src/main.rs", "src/lib/git.rs", "test/main.test.rs"], ignored: [".env", "dist/", "uploads/"] };
  return { ...view, changes: [{ path: "src/main.rs", status: "M", added: 2, removed: 1, binary: false }, { path: "src/lib/git.rs", status: "A", added: 80, removed: 0, binary: false }, { path: "docs/guia.md", status: "A", added: 12, removed: 0, binary: false }, { path: "src/lib/antigo.rs", status: "D", added: 0, removed: 41, binary: false }, { path: "README.md", status: "M", added: 3, removed: 3, binary: false }] };
}

export const fixture: Transport = (() => {
  const noted: Record<string, Mark[]> = {};
  const chosen = { provider: "claude", model: "sonnet", effort: "high" };
  let on: (e: EngineEvent) => void = () => {};
  const say = (m: object) => on({ kind: "line", line: JSON.stringify(m) });
  const boards = kanban(say);
  /** The accounts asked and not logged in yet. */
  const waiting = new Map<string, { id: string; name: string; of: string; account: string; state: string; reason: string }>();
  let accountsAdded = 0;
  const flows = workflows(say);
  const apps = [
    { id: "grafana", name: "Grafana", state: "disconnected", reason: "", form: [
      { key: "url", label: "Endereço do Grafana", hint: "https://empresa.grafana.net", secret: false, required: true, options: [], when: [], value: "", kept: false },
      { key: "token", label: "Token de conta de serviço", hint: "Em Administração, Contas de serviço.", secret: true, required: true, options: [], when: [], value: "", kept: false },
      { key: "write", label: "O que os agentes podem fazer", hint: "", secret: false, required: false, options: [["no", "Só consultar"], ["yes", "Consultar e alterar (pede permissão)"]], when: [], value: "", kept: false },
    ] },
    { id: "atlassian", name: "Atlassian", state: "disconnected", reason: "" },
    { id: "clickup", name: "ClickUp", state: "disconnected", reason: "" },
    { id: "monday", name: "monday.com", state: "disconnected", reason: "" },
    { id: "trello", name: "Trello", state: "disconnected", reason: "" },
    { id: "todoist", name: "Todoist", state: "disconnected", reason: "" },
    { id: "fireflies", name: "Fireflies", state: "disconnected", reason: "" },
    { id: "granola", name: "Granola", state: "disconnected", reason: "" },
    { id: "notion", name: "Notion", state: "error", reason: "o serviço não respondeu ao pedido do token" },
    { id: "coda", name: "Coda", state: "disconnected", reason: "" },
    { id: "dropbox", name: "Dropbox", state: "disconnected", reason: "" },
    { id: "canva", name: "Canva", state: "disconnected", reason: "" },
    { id: "miro", name: "Miro", state: "disconnected", reason: "" },
    { id: "linear", name: "Linear", state: "connected", reason: "" },
    { id: "vercel", name: "Vercel", state: "disconnected", reason: "" },
    { id: "netlify", name: "Netlify", state: "disconnected", reason: "" },
    { id: "supabase", name: "Supabase", state: "disconnected", reason: "" },
    { id: "neon", name: "Neon", state: "disconnected", reason: "" },
    { id: "stripe", name: "Stripe", state: "disconnected", reason: "" },
    { id: "zapier", name: "Zapier", state: "disconnected", reason: "" },
    { id: "meta", name: "Meta Ads", state: "disconnected", reason: "", form: [
      { key: "app_id", label: "ID do app da Meta", hint: "Cadastre nele o retorno http://localhost:53682/callback.", secret: false, required: true, options: [], when: [], value: "", kept: false },
    ] },
    { id: "sentry", name: "Sentry", state: "disconnected", reason: "" },
    { id: "datadog", name: "Datadog", state: "disconnected", reason: "" },
    { id: "kafka", name: "Kafka", state: "disconnected", reason: "" },
  ];
  const skills = [
    { name: "agenda", description: "Marca e remarca compromissos da equipe.", problem: "" },
    { name: "quebrada", description: "", problem: "falta o arquivo SKILL.md" },
    { name: "relatorio-semanal", description: "Monta o resumo de vendas da semana para a diretoria, com os números por canal e o que mudou desde a anterior.", problem: "" },
    { name: "resumo", description: "Resume textos longos em cinco linhas.", problem: "" },
    { name: "revisar", description: "Use quando pedirem revisão de texto.", problem: "" },
  ];
  const previews = new Map<string, { token: string; name: string; description: string; files: string[]; exists: boolean }>();
  const channels = [{ name: "lancamento", description: "Campanha de março", members: ["empresa/redator", "empresa/analista"], lead: "empresa/redator" }];
  // What the agent "agenda" built with show_ui: a card, and a form that waits.
  const card = {
    kind: "ui", title: "Horários livres", at: now,
    blocks: [
      { type: "text", text: "Achei **3 horários** em comum. Texto com <img src=https://example.com/a.png> fica como foi escrito.\n\n![sem imagem](https://example.com/b.png)" },
      { type: "fields", items: [{ label: "Sala", value: "Azul" }, { label: "Participantes", value: "Redação e Dados" }, { label: "Observação", value: "primeira linha\nsegunda linha" }] },
      { type: "table", columns: ["Dia", "Começa", "Termina", "Sala", "Quem confirmou", "O que falta", "Endereço da chamada"], rows: [
        ["29/12", "10h00", "11h00", "Azul", "Redação, Dados e Vendas", "Confirmar o projetor com a recepção", "https://example.com/reunioes/sala-azul-planejamento-semanal"],
        ["30/12", "14h00", "15h00", "Verde", "Redação", "Nada", "https://example.com/reunioes/sala-verde"],
      ] },
    ],
  };
  const meeting = (id: string) => ({
    id, title: "Marcar reunião",
    fields: [
      { name: "assunto", label: "Assunto", type: "text", required: true, help: "Aparece no convite." },
      { name: "pauta", label: "Pauta", type: "longtext" },
      { name: "minutos", label: "Duração em minutos", type: "number", required: true, value: 45 },
      { name: "dia", label: "Dia", type: "date", value: "2026-12-29" },
      { name: "gravar", label: "Gravar a reunião?", type: "boolean" },
      { name: "sala", label: "Sala", type: "choice", options: ["Azul", "Verde"] },
      { name: "avisar", label: "Quem avisar", type: "multichoice", options: ["Redação", "Dados", "Vendas"] },
    ],
  });
  let forms = 1;
  let form: ReturnType<typeof meeting> | undefined = meeting("form-1");
  return {
    async start(fn) {
      on = fn;
      say({ type: "hello", protocol: 1, version: "dev" });
      const ago = (s: number) => new Date(Date.now() - s * 1000).toISOString();
      say({
        type: "jobs",
        jobs: [
          { id: "job-1", agent: "empresa/redator", command: "npm run build -- --watch", since: ago(185), minutes: 30, interrupted: false },
          { id: "job-2", agent: "empresa/redator", command: "cargo test", since: ago(4000), minutes: 120, interrupted: true },
        ],
      });
      say({
        type: "agents",
        spaces: [{ path: "empresa" }, { path: "marketing" }],
        channels,
        problems: location.hash === "#problemas" ? ["ruim.yaml: informe as instruções do agente"] : [],
        agents: [
          agent("agenda", "empresa", "esperando você", "Reuniões", "Marcar reunião", "voxel:agenda"),
          agent("redator", "empresa", "esperando você", "Textos", "Qual formato a diretoria prefere?", "voxel:redator"),
          agent("analista", "empresa", "trabalhando", "Dados", "Lendo vendas da semana…", "voxel:analista"),
          agent("revisor", "empresa", "aguardando vaga", "Revisão", "", "voxel:revisor"),
          agent("vendas", "empresa", "com falha", "Vendas", "Não consegui abrir a planilha.", "controller"),
          { ...agent("arquivo", "empresa", "parado", "Arquivo", "", "watering-can", "#1fbf68"), commands: 1 },
          agent("veronica", "", "terminou", "Gerente", "Criei o canal conteudo."),
        ],
      });
      boards.start();
      flows.start();
    },
    async send(line) {
      const r = JSON.parse(line);
      if (boards.send(r) || flows.send(r)) return;
      const reply = (result?: unknown) => say({ type: "response", id: r.id, result });
      if (r.method === "draft.suggest") return reply({ text: "Pode ser uma página, com os números por canal." });
      if (r.method === "draft.starters") {
        return reply({ starters: [
          { icon: "calendar", label: "Marcar a reunião de planejamento", text: "Marque a reunião de planejamento" },
          { icon: "checklist", label: "Listar as pendências da semana", text: "Liste as pendências da semana" },
          { icon: "edit", label: "Escrever a pauta", text: "Escreva a pauta da próxima reunião" },
        ] });
      }
      if (r.method === "draft.refine") return void setTimeout(() => reply({ text: `Refinado: ${r.params.text}` }), 800);
      if (r.method === "agent.duplicate") return reply({ path: r.params.path + "-copia" });
      if (r.method === "space.get") return reply({ path: r.params.path, description: "A empresa", context: "Vendemos pão.", workdir: "" });
      if (r.method === "channel.get") return reply({ ...channels[0], instructions: "Seja breve." });
      if (r.params?.path === "empresa/agenda") {
        const tell = (more: object) => say({ type: "conversation", path: r.params.path, state: form ? "esperando você" : "terminou", form, ...more });
        if (r.method === "open") {
          return tell({ reset: true, history: [{ kind: "user", text: "Marque uma reunião de planejamento.", at: now }, card, { kind: "text", text: "Preciso de alguns dados para marcar.", at: now }] });
        }
        if (r.method === "form.send") {
          // "recusar" shows what a refusal of the engine looks like.
          if (r.params.values.assunto === "recusar") return say({ type: "response", id: r.id, error: { message: "o agente não está esperando resposta" } });
          form = undefined;
          const lines = [{ index: 0, kind: "user", text: ["Marcar reunião", ...Object.entries(r.params.values).map(([k, v]) => `${k} → ${v}`)].join("\n"), at: now }];
          tell({ lines });
          return reply();
        }
        if (r.method === "stop") {
          form = undefined;
          tell({});
          return reply();
        }
        // Another message drops the form; here the agent asks again, anew.
        if (r.method === "send") {
          form = meeting(`form-${++forms}`);
          tell({});
          return reply();
        }
      }
      if (r.method === "open") {
        say({ type: "answers", path: r.params.path, answers: [{ at: now, emoji: r.params.path.endsWith("analista") ? "👀" : "✅" }] });
        say({
          type: "conversation", path: r.params.path, reset: true,
          state: r.params.path.endsWith("analista") ? "trabalhando" : location.hash === "#reagir" ? "terminou" : "esperando você",
          activity: r.params.path.endsWith("analista")
            ? { since: now, thought: "Os totais batem com a planilha. Falta conferir se a revenda entrou na soma por canal.", runningTool: "shell", runningInput: '{"command":"python3 scripts/soma.py vendas/semana-51.csv --por canal","description":"Somando as vendas da semana por canal"}' }
            : undefined,
          // veronica has said nothing yet: the greeting of an empty conversation.
          history: r.params.path === "veronica" ? [] : [
            { kind: "user", text: "Escreva o resumo de vendas da semana para a diretoria.", at: now },
            { kind: "text", text: "Vou ler os números antes de escrever.", at: now },
            { kind: "tool", name: "read_file", text: '{"path":"vendas/semana-51.csv"}' },
            { kind: "tool", name: "read_file", text: '{"path":"modelos/resumo.md"}' },
            { kind: "text", text: "Agora confiro os totais.", at: now },
            { kind: "tool", name: "shell", text: '{"command":"python3 scripts/soma.py vendas/semana-51.csv --por canal","description":"Somando as vendas da semana por canal"}' },
            { kind: "tool", name: "edit_file", text: '{"path":"relatorios/diretoria.md","description":"Atualizando o total no relatório da diretoria"}', result: "edited relatorios/diretoria.md (line 12)" },
            { kind: "tool", name: "fetch_url", text: '{"url":"https://example.com/metas/2026"}' },
            { kind: "toolError", text: "fetch_url: fetch_url: o servidor respondeu 404" },
            { kind: "agent", from: "empresa/analista", text: "Os três canais fecharam a semana." },
            { kind: "text", text: "Os dados estão **completos**. Três pontos:\n\n1. Os três canais fecharam.\n2. A loja online puxou o resultado.\n3. Falta decidir o tamanho.\n\nDetalhes em [exemplo](https://example.com)." },
            // #reagir: a question a yes answers.
            ...(location.hash === "#reagir" ? [{ kind: "text", text: "Posso enviar o resumo para a diretoria?", at: now }] : []),
          ],
          // #instalar: an agent asks to install a skill; #substituir: one that is there.
          permit: ["#instalar", "#substituir"].includes(location.hash)
            ? { id: "instalar", tool: "install_skill", always: false, folder: "", target: null, outside: false, input: { source: "https://github.com/exemplo/skills/tree/main/planilha", name: location.hash === "#substituir" ? "resumo" : "planilha", description: "Monta a planilha de vendas da semana, com os números por canal e o que mudou desde a anterior.", files: ["SKILL.md", "ref/colunas.md", "scripts/monta.sh"], exists: location.hash === "#substituir" } }
            : undefined,
          question: r.params.path.endsWith("redator") && !["#instalar", "#substituir", "#reagir"].includes(location.hash)
            ? { questions: [{ question: "Qual formato a diretoria prefere?", options: [{ label: "Uma página", description: "com os números por canal" }, { label: "Cinco linhas", description: "só o essencial" }] }, { question: "Quais canais entram no resumo?", multiSelect: true, options: [{ label: "Loja online" }, { label: "Loja física" }, { label: "Revenda", description: "inclui os distribuidores" }] }, { question: "Quando você precisa dele?", options: [{ label: "Hoje", description: "com os números parciais de sexta" }, { label: "Segunda", description: "com a semana fechada" }] }] }
            : undefined,
        });
      }
      if (r.method === "channel.open") {
        say({
          type: "channel", name: r.params.name, reset: true,
          messages: [
            { id: "1", kind: "user", text: "@todos preciso do plano de lançamento.", at: now, answers: [{ agent: "empresa/analista", emoji: "✅" }, { agent: "empresa/redator", emoji: "👀" }] },
            { id: "2", kind: "agent", author: "empresa/analista", text: "Os números de **março** do ano passado mostram pico na segunda semana.", at: now },
            { id: "3", kind: "system", text: "redator escolhido para responder", at: now },
            { id: "4", kind: "agent", author: "empresa/redator", text: "Rascunho:\n\n1. Teaser\n2. Abertura\n3. Última chamada", at: now },
          ],
          tasks: [{ owner: "empresa/redator", state: "trabalhando" }],
        });
      }
      if (r.method === "permit" && r.params.id === "instalar") {
        const lines = r.params.answer === "allow" ? [{ index: 0, kind: "info", text: "Skill planilha instalada" }] : [];
        say({ type: "conversation", path: r.params.path, state: "terminou", lines });
        return reply();
      }
      if (r.method === "usage.get") {
        const now = Math.floor(Date.now() / 1000);
        const spent = (input: number, output: number, cost: number | null) => ({ input, output, cache: input * 9, cost, partial: cost === null });
        const row = (i: number) => {
          const opus = ((i * 7) % 11) * 0.31;
          const sonnet = ((i * 5) % 7) * 0.18;
          return {
            date: new Date((now - i * 86400) * 1000).toISOString().slice(0, 10),
            ...spent(((i * 7) % 11) * 40_000, ((i * 5) % 7) * 6_000, opus + sonnet),
            models: { "claude-opus-5": opus, "claude-sonnet-5-5": sonnet },
          };
        };
        return reply({
          limits: [{ account: "a", label: "Claude (assinatura)", kind: "claude-code", cap: null, five: { used: 0.64, resets: now + 9000, seen: now - 180 }, week: { used: 0.48, resets: now + 260_000, seen: now - 180 } }],
          days: Array.from({ length: 14 }, (_, i) => row(13 - i)),
          weeks: Array.from({ length: 8 }, (_, i) => row((7 - i) * 7 + 1)),
          agents: [
            { path: "veronica", ...spent(1_240_000, 84_000, 9.42) },
            { path: "empresa/analista", ...spent(610_000, 48_000, 3.1) },
            { path: "empresa/redator", ...spent(310_000, 22_000, 1.05) },
            { path: "empresa/revisor", ...spent(4_000, 900, 0.004) },
            { path: "marketing/pauta", ...spent(190_000, 15_000, null) },
          ],
          models: [
            { model: "claude-opus-5", ...spent(1_500_000, 110_000, 10.2) },
            { model: "claude-sonnet-5-5", ...spent(664_000, 44_900, 3.37) },
            { model: "gpt-5", ...spent(190_000, 15_000, null) },
          ],
        });
      }
      if (r.method === "usage.limit") {
        const now = Math.floor(Date.now() / 1000);
        return reply({ account: "a", label: "Claude (assinatura)", kind: "claude-code", cap: null, five: { used: 0.64, resets: now + 9000, seen: now - 180 }, week: { used: 0.48, resets: now + 260_000, seen: now - 180 } });
      }
      if (r.method === "account.usage") return reply();
      if (r.method === "code.enabled") return reply({ enabled: true });
      if (r.method === "code.status") return reply({ state: "ok" });
      if (r.method === "code.view") return reply(codeView(r.params.kind));
      if (r.method === "code.folder") return reply({ names: [`${r.params.folder}/app.js`] });
      if (r.method === "code.branches") return reply({ current: "feat/ajuste", local: ["feat/ajuste", "main"], remotes: ["origin/main", "origin/release"], upstream: "origin/feat/ajuste", ahead: 2, behind: 0, remote_exists: true });
      if (r.method === "code.diff") return reply({ text: "@@ -1,3 +1,4 @@\n fn main() {\n-    println!(\"oi\");\n+    let nome = \"Veronica\";\n+    println!(\"oi, {nome}\");\n }\n", binary: false, large: false });
      if (r.method === "code.file") return reply({ text: "// Começo\nuse std::io;\n\nstruct Agente {\n    nome: String,\n    turnos: u32,\n}\n\nfn main() {\n    let a = Agente { nome: \"Veronica\".into(), turnos: 3 };\n    println!(\"oi, {}\", a.nome);\n}\n", binary: false, large: false });
      if (r.method === "team.limits") return reply({ agents: 3, messages: 20 });
      if (r.method === "skill.list") return reply({ skills, omitted: location.hash === "#omitidas" ? 4 : 0 });
      // A link to a whole repository offers a choice; "errada" is refused.
      if (r.method === "skill.inspect") {
        const source: string = r.params.source;
        const refuse = (message: string) => say({ type: "response", id: r.id, error: { message } });
        if (source.includes("errada")) return refuse("description precisa ter de 1 a 1024 caracteres");
        if (/^https:\/\/github\.com\/[^/]+\/[^/]+$/.test(source)) {
          return reply({ choices: ["skills/planilha", "skills/resumo"].map((path) => ({ path, source: `${source}/tree/HEAD/${path}` })) });
        }
        const name = source.split(/[\\/]/).filter(Boolean).pop() ?? "nova";
        const preview = { token: `t${previews.size}`, name, description: `Faz o que a skill ${name} diz.`, files: ["SKILL.md", "ref/nota.txt", "scripts/monta.sh"], exists: skills.some((s) => s.name === name) };
        previews.set(preview.token, preview);
        // Takes a while, as a download does.
        setTimeout(() => reply({ skill: preview }), 800);
        return;
      }
      if (r.method === "skill.install") {
        const found = previews.get(r.params.token)!;
        const at = skills.findIndex((s) => s.name === found.name);
        const made = { name: found.name, description: found.description, problem: "" };
        if (at < 0) skills.push(made);
        else skills[at] = made;
        skills.sort((a, b) => a.name.localeCompare(b.name));
        return reply({ name: found.name });
      }
      if (r.method === "skill.remove") {
        skills.splice(skills.findIndex((s) => s.name === r.params.name), 1);
        return reply(null);
      }
      // Three accounts, one of them asleep; the fixture only reads them.
      if (r.method === "provider.list") return reply([{ kind: "claude-code", installed: true }, { kind: "codex", installed: true }, { kind: "muse", installed: !!window.sessionStorage.getItem("muse") }]);
      if (r.method === "provider.install") {
        say({ type: "provider", kind: r.params.kind, line: r.params.kind === "muse" ? "==> Downloading Muse Code" : "==> Updating Claude Code" });
        // Takes a while, as a download does.
        setTimeout(() => (window.sessionStorage.setItem(r.params.kind === "muse" ? "muse" : `updated ${r.params.kind}`, "1"), say({ type: "response", id: r.id })), 4000);
        return;
      }
      // Claude Code is behind until it is installed again.
      if (r.method === "provider.updates") {
        const behind = !window.sessionStorage.getItem("updated claude-code");
        return reply([{ kind: "claude-code", installed: true, version: behind ? "2.1.0" : "2.1.5", latest: "2.1.5", update: behind }, { kind: "codex", installed: true, version: "0.9.0", latest: null, update: false }]);
      }
      if (r.method === "account.add") {
        const counted = window as { adds?: number };
        counted.adds = (counted.adds ?? 0) + 1;
        return say({ type: "response", id: r.id });
      }
      if (r.method === "app.list") return reply(apps);
      if (r.method === "app.form") {
        const field = (key: string, label: string, more: object = {}) => ({ key, label, hint: "", secret: false, required: false, options: [], when: [], value: "", kept: false, ...more });
        return reply([
          field("kind", "Onde está o servidor", { options: [["url", "Em um endereço na internet"], ["command", "É um programa neste computador"]] }),
          field("url", "Endereço", { required: true, hint: "https://exemplo.com/mcp", when: [["kind", ["url"]]] }),
          field("command", "Comando", { required: true, hint: "npx -y @exemplo/servidor-mcp", when: [["kind", ["command"]]] }),
        ]);
      }
      if (r.method === "app.connect") {
        (window as { app?: number }).app = r.id;
        say({ type: "app", id: r.params.id, url: "https://mcp.linear.app/authorize?response_type=code&client_id=exemplo&redirect_uri=http%3A%2F%2F127.0.0.1%3A49152%2Fcallback&state=exemplo" });
        // An added account logs in by itself, to see the screens after it.
        const added = waiting.get(r.params.id);
        if (added) setTimeout(() => (waiting.delete(added.id), apps.push(added), say({ type: "response", id: r.id })), 1500);
        return;
      }
      if (r.method === "app.cancel") {
        say({ type: "response", id: (window as { app?: number }).app!, error: { message: "login cancelado" } });
        return reply(null);
      }
      if (r.method === "app.account") {
        const of = apps.find((a) => a.id === r.params.id)!;
        const id = `${of.id}_${++accountsAdded + 1}`;
        waiting.set(id, { id, name: of.name, of: of.id, account: r.params.name, state: "connected", reason: "" });
        return reply({ id });
      }
      if (r.method === "app.rename") {
        Object.assign(apps.find((a) => a.id === r.params.id)!, { account: r.params.name });
        return reply(null);
      }
      if (r.method === "app.disconnect") {
        const at = apps.findIndex((a) => a.id === r.params.id && "of" in a);
        if (at >= 0) {
          apps.splice(at, 1);
          return reply(null);
        }
        Object.assign(apps.find((a) => a.id === r.params.id)!, { state: "disconnected", reason: "" });
        return reply(null);
      }
      if (r.method === "account.cancel") {
        const waits = window as { login?: number };
        say({ type: "response", id: waits.login!, error: { message: "login cancelado" } });
        return reply(null);
      }
      if (r.method === "account.login") {
        (window as { login?: number }).login = r.id;
        say({ type: "login", id: r.params.id, url: "https://claude.ai/oauth/authorize", code: "", paste: true });
        return;
      }
      if (r.method === "account.list") {
        const models = [{ id: "claude-fable-5-2", enabled: true }, { id: "claude-opus-5-5", enabled: true }, { id: "claude-sonnet-5-5", enabled: true }, { id: "claude-haiku-5-5", enabled: false }, { id: "opus", name: "alias: opus", enabled: true }, { id: "sonnet", name: "alias: sonnet", enabled: true }, { id: "haiku", name: "alias: haiku", enabled: false }];
        return reply([
          { id: "claude", kind: "claude-code", label: "Claude", default: true, login: "claude auth login", agents: ["veronica", "empresa/analista", "empresa/redator"], models },
          { id: "claude-2", kind: "claude-code", label: "Claude trabalho", login: "CLAUDE_CONFIG_DIR='/home/eu/.config/veronica/accounts/claude-2' claude auth login", agents: [], models },
          { id: "anthropic", kind: "api", label: "Anthropic", default: true, keyHint: "…a1b2", agents: ["empresa/revisor"], models },
        ]);
      }
      if (r.method === "account.check") {
        return reply(r.params.id === "claude-2" ? { state: "sem login" } : r.params.id === "claude" ? { state: "logada", email: "voce@exemplo.com" } : { state: "logada", detail: "chave configurada" });
      }
      if (r.method === "archive.list") {
        say({ type: "response", id: r.id, result: [{ id: "a", at: "2026-12-22T16:18:00-03:00", messages: 12, preview: "Monte o plano da semana e distribua entre o time." }, { id: "b", at: "2026-12-17T12:09:00-03:00", messages: 3, preview: "Quanto gastamos com anúncios em novembro?" }] });
        return;
      }
      if (r.method === "archive.read") {
        say({ type: "response", id: r.id, result: [{ kind: "user", text: "Monte o plano da semana e distribua entre o time.", at: "2026-12-22T15:02:00-03:00" }, { kind: "text", text: "Feito. O plano tem **três frentes**: vendas, conteúdo e suporte.", at: "2026-12-22T15:03:00-03:00" }] });
        return;
      }
      if (r.method === "agent.get") {
        say({ type: "response", id: r.id, result: { name: r.params.path, provider: chosen.provider, backend: "claude-code", model: chosen.model, effort: chosen.effort } });
        return;
      }
      if (r.method === "model.set") {
        Object.assign(chosen, r.params);
        say({ type: "response", id: r.id });
        return;
      }
      if (r.method === "mark.set") {
        const { conv, id, root, change } = r.params;
        const list = (noted[conv] ??= []);
        let m = list.find((x) => x.id === id || (!id && x.root.text === root.text));
        if (!m) list.push((m = { id: `m${list.length}`, root }));
        if (change.act) say({ type: "conversation", path: conv, state: "trabalhando", lines: [{ index: 900, kind: "user", text: change.react === "👎" ? `👎 Não é isso: ${change.reason}` : "👍 Sim, pode seguir." }] });
        if (change.react) m.reactions = m.reactions?.includes(change.react) ? m.reactions.filter((x) => x !== change.react) : [...(m.reactions ?? []), change.react];
        if (change.pin !== undefined) m.pinned = change.pin;
        if (change.edit) m.edited = change.edit;
        if (change.remove !== undefined) m.removedAt = change.remove ? new Date().toISOString() : undefined;
        say({ type: "marks", marks: structuredClone(noted) });
        say({ type: "response", id: r.id });
        return;
      }
      if (r.method === "thread.create") {
        const at = new Date().toISOString();
        const id = "t1";
        say({ type: "response", id: r.id, result: { id } });
        say({ type: "threads", threads: [{ id, agent: r.params.path, root: r.params.root, replies: 2 }] });
        say({ type: "thread", id, agent: r.params.path, root: r.params.root, messages: [{ kind: "user", text: r.params.text, at }, { kind: "agent", text: "Claro. Sobre **esse ponto**: a loja online puxou o resultado, com @redator cuidando do texto.", at }] });
        return;
      }
      if (r.method === "form") {
        return reply({ ...(session.responses["5"].result as object), efforts: ["low", "medium", "high"], models: ["sonnet", "opus"].flatMap((model) => ["claude", "claude-2"].map((provider) => ({ provider, backend: "claude-code", model, label: model }))) });
      }
      if (r.method === "agent.get") return reply(session.responses["7"].result); // any agent's definition
      if (r.method === "agent.create") {
        return say({ type: "response", id: r.id, error: { message: "nome de agente inválido", fields: [{ field: "name", message: "Use letras minúsculas, números e hífen." }] } });
      }
      reply();
    },
  };
})();
