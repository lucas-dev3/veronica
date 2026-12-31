// The services the engine connects to: how each one reads in the store.
export interface Field {
  key: string;
  label: string;
  hint: string;
  secret: boolean;
  required: boolean;
  options: [value: string, label: string][];
  /** The field shows only while each of these has one of the values. */
  when: [key: string, values: string[]][];
  value: string;
  /** A secret already kept. */
  kept: boolean;
}

/** What the form shows with what is in it. */
export const visible = (fields: Field[], values: Record<string, string>) => fields.filter((f) => f.when.every(([key, allowed]) => allowed.includes(values[key])));

/** A key kept need not be typed again. */
export const filled = (shown: Field[], values: Record<string, string>) => shown.every((f) => !f.required || f.kept || !!values[f.key]?.trim());

export interface App {
  id: string;
  name: string;
  state: "disconnected" | "connected" | "error";
  /** Why it is in error; empty otherwise. */
  reason: string;
  /** Set up with a form in place of a login in the browser. */
  form?: Field[];
  /** A server of the user's own. */
  own?: boolean;
  /** One of the user's own that enters through the browser. */
  browser?: boolean;
  /** Uses a program of the computer, with the login it already has. */
  cli?: boolean;
  /** The app an added account is of. */
  of?: string;
  /** The name of the account; none for a first one never renamed. */
  account?: string;
}

/** The app an id is an account of, as `linear_2`; itself when it is not one. */
export const baseOf = (id: string) => id.replace(/(?<=.)_\d+$/, "");

/** How an account reads where the others of its app may be beside it. */
export const label = (app: App) => (app.account ? `${app.name} · ${app.account}` : app.name);

/** The first account of an app, followed by the others. */
export const accounts = (apps: App[], id: string) => [...apps.filter((a) => a.id === id), ...apps.filter((a) => a.of === id)];

/** Every account, each beside the others of its app. */
export const together = (apps: App[]) => apps.filter((a) => !a.of).flatMap((a) => accounts(apps, a.id));

/** One card for each app in the store: it is as its worst account that has a
 * login, so an added one that works or fails is not hidden. */
export function cards(apps: App[]): App[] {
  return apps.filter((a) => !a.of).map((first) => {
    const all = accounts(apps, first.id);
    const shown = all.find((a) => a.state === "error") ?? all.find((a) => a.state === "connected") ?? first;
    return { ...first, state: shown.state, reason: shown.reason };
  });
}

/** The accounts of an app a request can go to. */
export const usable = (apps: App[], id: string) => accounts(apps, id).filter((a) => a.state === "connected").map((a) => a.id);

/** How many agents have any of these accounts. The mark of a removed one is not
 * among them. */
export const users = (marked: Record<string, string[]>, ids: string[]) => Object.values(marked).filter((apps) => apps.some((a) => ids.includes(a))).length;

/** Whether connecting it is filling its form. */
export const byForm = (app: App) => !!app.form && !app.browser;

export const categories = ["Produtividade", "Reuniões", "Documentos", "Design", "Desenvolvimento", "Observabilidade", "Dados", "Marketing", "Negócios", "Meus servidores"];

const info: Record<string, [category: string, about: string]> = {
  atlassian: ["Produtividade", "Cards do Jira e páginas do Confluence"],
  clickup: ["Produtividade", "Tarefas, listas e documentos"],
  monday: ["Produtividade", "Quadros e itens da equipe"],
  trello: ["Produtividade", "Quadros, listas e cartões"],
  todoist: ["Produtividade", "Suas tarefas e projetos"],
  fireflies: ["Reuniões", "Transcrições e resumos de reuniões"],
  granola: ["Reuniões", "Notas das suas reuniões"],
  notion: ["Documentos", "Páginas e bases de dados"],
  coda: ["Documentos", "Documentos, páginas e tabelas"],
  dropbox: ["Documentos", "Arquivos e pastas"],
  canva: ["Design", "Designs e apresentações"],
  miro: ["Design", "Quadros brancos e diagramas"],
  linear: ["Desenvolvimento", "Issues, projetos e ciclos"],
  vercel: ["Desenvolvimento", "Projetos, deploys e logs"],
  netlify: ["Desenvolvimento", "Sites e deploys"],
  supabase: ["Desenvolvimento", "Bancos, tabelas e projetos"],
  neon: ["Desenvolvimento", "Bancos Postgres"],
  meta: ["Marketing", "Campanhas e anúncios no Facebook e Instagram"],
  stripe: ["Negócios", "Clientes, pagamentos e faturas"],
  zapier: ["Negócios", "Ações em milhares de outros apps"],
  github: ["Desenvolvimento", "Repositórios, pull requests e issues"],
  gitlab: ["Desenvolvimento", "Projetos, merge requests e issues"],
  gh: ["Desenvolvimento", "O gh, com o login que já existe"],
  glab: ["Desenvolvimento", "O glab, com o login que já existe"],
  sentry: ["Observabilidade", "Erros e desempenho das suas aplicações"],
  elevenlabs: ["Produtividade", "A voz da ligação com os agentes, sem chave"],
  grafana: ["Observabilidade", "Painéis, métricas, logs e alertas"],
  datadog: ["Observabilidade", "Métricas, logs, traces e monitores"],
  kafka: ["Dados", "Tópicos, mensagens e grupos de consumo"],
};

const titles: Record<string, string> = {
  atlassian: "Atlassian", clickup: "ClickUp", monday: "monday.com", trello: "Trello", todoist: "Todoist",
  fireflies: "Fireflies", granola: "Granola", notion: "Notion", coda: "Coda", dropbox: "Dropbox",
  canva: "Canva", miro: "Miro", linear: "Linear", vercel: "Vercel", netlify: "Netlify",
  supabase: "Supabase", neon: "Neon", stripe: "Stripe", zapier: "Zapier", meta: "Meta Ads",
  github: "GitHub", gitlab: "GitLab", gh: "GitHub CLI", glab: "GitLab CLI",
  sentry: "Sentry", elevenlabs: "ElevenLabs", grafana: "Grafana", datadog: "Datadog", kafka: "Kafka",
};

/** The app and the tool of a call named `<app>__<tool>`; null for the rest. */
export function appTool(name: string): { app: string; tool: string } | null {
  const at = name.indexOf("__");
  const id = baseOf(name.slice(0, at));
  // The end of the id of a server of the user's own only tells it from another.
  const app = Object.hasOwn(titles, id) ? titles[id] : /^mcp-[a-z0-9-]+$/.test(id) ? id.slice(4).replace(/-[0-9a-f]{4}$/, "") : null;
  return at > 0 && app ? { app, tool: name.slice(at + 2) } : null;
}

/** How a rule of "always" of an app reads, with the account it is of. */
export function ruleName(value: string, apps: App[]): string {
  const of = appTool(value);
  if (!of) return value;
  const account = apps.find((a) => a.id === value.slice(0, value.indexOf("__")));
  return `${account ? label(account) : of.app}: ${of.tool}`;
}

/** Requests that show what each service is for; they go to the message box. */
const prompts: Record<string, [string, string, string]> = {
  atlassian: ["Quais cards do Jira abertos estão comigo?", "Encontre no Confluence a página sobre o nosso processo de release e resuma.", "Crie um card no Jira para o bug de login, com os passos para reproduzir."],
  clickup: ["Quais tarefas minhas vencem esta semana?", "Resuma o que mudou hoje na lista do projeto.", "Crie uma tarefa para revisar a proposta até sexta."],
  monday: ["Quais itens estão atrasados nos meus quadros?", "Resuma o andamento do quadro da equipe.", "Adicione um item para a reunião de planejamento."],
  trello: ["Quais cartões estão comigo?", "Resuma o que está em andamento no quadro.", "Crie um cartão para corrigir o formulário de contato."],
  todoist: ["O que tenho para fazer hoje?", "Organize as tarefas atrasadas por prioridade.", "Adicione uma tarefa para ligar para o cliente amanhã."],
  fireflies: ["O que ficou decidido na última reunião?", "Liste os próximos passos das reuniões desta semana.", "Em quais reuniões falamos sobre o orçamento?"],
  granola: ["Resuma as notas da minha última reunião.", "Quais pendências ficaram comigo nas reuniões da semana?", "O que o cliente pediu na última conversa?"],
  notion: ["Encontre a página sobre onboarding e resuma.", "O que está em aberto na base de projetos?", "Crie uma página com a pauta da próxima reunião."],
  coda: ["Encontre o documento do planejamento e resuma.", "Quais linhas da tabela de tarefas estão atrasadas?", "Adicione uma linha com a entrega desta semana."],
  dropbox: ["Ache o contrato mais recente e resuma.", "Quais arquivos mudaram nesta semana?", "Liste o que há na pasta do projeto."],
  canva: ["Quais designs editei recentemente?", "Encontre a apresentação de vendas.", "Crie uma apresentação sobre os resultados do mês."],
  miro: ["Resuma o quadro do planejamento.", "Que ideias apareceram no último brainstorming?", "Desenhe um diagrama do fluxo de cadastro."],
  linear: ["Quais issues abertas estão comigo?", "Resuma o que falta no ciclo atual.", "Crie uma issue para o erro de login, com os passos para reproduzir."],
  vercel: ["Liste meus projetos e o último deploy de cada um.", "Por que o último deploy falhou?", "Procure erros nos logs de hoje."],
  netlify: ["Liste meus sites e o último deploy de cada um.", "Por que o último build falhou?", "Quais variáveis de ambiente o site usa?"],
  supabase: ["Quais tabelas o meu projeto tem?", "Quantos usuários se cadastraram nesta semana?", "Há algum aviso de segurança no banco?"],
  neon: ["Quais bancos eu tenho?", "Mostre o esquema do banco principal.", "Quais consultas estão mais lentas?"],
  stripe: ["Quais pagamentos falharam nesta semana?", "Quanto entrou neste mês?", "Crie um link de pagamento para a consultoria."],
  github: ["Quais pull requests esperam a minha revisão?", "Resuma as issues abertas do repositório.", "Abra uma issue para o erro de login, com os passos para reproduzir."],
  gitlab: ["Quais merge requests esperam a minha revisão?", "Resuma as issues abertas do projeto.", "Por que o último pipeline falhou?"],
  gh: ["Revise o último pull request deste repositório.", "Por que a última execução do Actions falhou?", "Abra um pull request do meu branch atual."],
  glab: ["Revise o último merge request deste projeto.", "Por que o último pipeline falhou?", "Abra um merge request do meu branch atual."],
  // Asked of Veronica: the app gives no tools to the agents.
  elevenlabs: ["Configure a ligação para falar com a voz da ElevenLabs.", "Quais vozes eu posso usar na ligação?", "Troque a voz da ligação."],
  sentry: ["Quais erros novos apareceram hoje?", "Explique o erro mais frequente desta semana.", "Em que versão este problema começou?"],
  grafana: ["Há algum alerta disparado agora?", "Mostre o uso de CPU e memória da última hora.", "Procure erros nos logs de hoje."],
  datadog: ["Quais monitores estão em alerta?", "Procure erros nos logs da última hora.", "Qual serviço está mais lento hoje?"],
  kafka: ["Quais tópicos existem no cluster?", "Algum grupo de consumo está atrasado?", "Mostre as últimas mensagens de um tópico."],
  meta: ["Como foram as minhas campanhas nos últimos 7 dias?", "Quais anúncios estão gastando sem dar resultado?", "Crie uma campanha pausada para eu revisar."],
  zapier: ["Que ações eu posso usar pelo Zapier?", "Envie uma linha nova para a planilha de leads.", "Avise a equipe de que o relatório está pronto."],
};

export const examples = (id: string): string[] => prompts[id] ?? [];

const mine = (id: string) => id.startsWith("mcp-");
export const about = (id: string) => (mine(id) ? "Servidor MCP que você adicionou" : (info[id]?.[1] ?? ""));
export const category = (id: string) => (mine(id) ? "Meus servidores" : (info[id]?.[0] ?? "Outros"));

export function appState(app: App): string {
  if (app.state === "connected") return "Conectado";
  if (app.state === "error") return `Erro: ${app.reason || "não deu para usar o app"}`;
  return "Desconectado";
}

const plain = (text: string) => text.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase();

export type Tab = "all" | "connected" | "attention" | "available";

export const tabs: [Tab, string][] = [["all", "Todos"], ["connected", "Conectados"], ["attention", "Precisam de atenção"], ["available", "Disponíveis"]];

const inTab: Record<Tab, (app: App) => boolean> = {
  all: () => true,
  connected: (app) => app.state === "connected",
  attention: (app) => app.state === "error",
  available: (app) => app.state === "disconnected",
};

export interface Shelf {
  title: string;
  apps: App[];
}

/** The apps a search and a category leave: the search looks in the name, the
 * description and the category. */
export function matching(apps: App[], search: string, only: string | null): App[] {
  const q = plain(search.trim());
  return apps.filter((a) => (!only || category(a.id) === only) && plain(`${a.name} ${about(a.id)} ${category(a.id)}`).includes(q));
}

export const count = (apps: App[], tab: Tab) => apps.filter(inTab[tab]).length;

/** What the store shows of them in one tab: a shelf for each category, and in
 * each who has a login comes first. */
export function shelves(apps: App[], tab: Tab): Shelf[] {
  const found = apps.filter(inTab[tab]).sort((a, b) => Number(a.state === "disconnected") - Number(b.state === "disconnected"));
  return [...categories, "Outros"].map((title) => ({ title, apps: found.filter((a) => category(a.id) === title) })).filter((s) => s.apps.length);
}
