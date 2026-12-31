// The card of a change Veronica wants to make to the team.
const titles: Record<string, (input: Record<string, unknown>) => string> = {
  create_agent: (i) => `Criar o agente ${i.name}?`,
  update_agent: (i) => `Alterar o agente ${i.agent}?`,
  delete_agent: (i) => `Excluir o agente ${i.agent}?`,
  create_space: (i) => `Criar o espaço ${i.path}?`,
  update_space: (i) => `Alterar o espaço ${i.path}?`,
  delete_space: (i) => `Excluir o espaço ${i.path}?`,
  create_channel: (i) => `Criar o canal ${i.name}?`,
  update_channel: (i) => `Alterar o canal ${i.name}?`,
  delete_channel: (i) => `Excluir o canal ${i.name}?`,
  set_call: () => "Mudar a ligação?",
  install_local_voice: () => "Baixar a voz local?",
  connect_elevenlabs: () => "Conectar a ElevenLabs?",
};

const labels: Record<string, string> = {
  name: "Nome",
  space: "Espaço",
  new_path: "Novo caminho",
  description: "Descrição",
  context: "Contexto",
  responsabilidade: "Responsabilidade",
  instructions: "Instruções",
  model: "Modelo",
  provider: "Conta",
  effort: "Esforço",
  workdir: "Pasta de trabalho",
  tools: "Ferramentas",
  falaComAgentes: "Fala com outros agentes",
  members: "Membros",
  lead: "Líder",
  history: "Apagar a conversa",
  speaker: "Quem fala",
  voice: "Voz",
  localVoice: "Voz local",
  ears: "Quem ouve",
};

function said(value: unknown): string {
  if (Array.isArray(value)) return value.join(", ") || "(nenhum)";
  if (typeof value === "boolean") return value ? "sim" : "não";
  return String(value ?? "") || "(vazio)";
}

/** Null for the tools that are not of the team. */
export function teamCard(tool: string, input: Record<string, unknown>) {
  if (!Object.hasOwn(titles, tool)) return null;
  const title = titles[tool];
  // What the title already says is not repeated.
  const inTitle = tool.endsWith("_agent") && tool !== "create_agent" ? "agent" : tool.endsWith("_space") ? "path" : "name";
  return {
    title: title(input),
    warning: input.aviso as string | undefined,
    rows: Object.entries(input)
      .filter(([key]) => key !== inTitle && key !== "aviso")
      .map(([key, value]) => [labels[key] ?? key, said(value)]),
  };
}
