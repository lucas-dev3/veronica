package cli

import (
	"os"
	"strings"
	"testing"
)

func TestReadme_ProvidersSectionExistsAndNoStaleNewFlowText(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	if !strings.Contains(readme, "\n## Provedores e contas\n") {
		t.Fatal("README lacks the section \"Provedores e contas\"")
	}
	_, sec, _ := strings.Cut(readme, "\n## Provedores e contas\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	for _, want := range []string{"providers.yaml", "0600", "providers.yaml.bad-<hora>", "NÃO guarda credencial",
		"`claude`", "`api`", "Codex", "`/providers`", "`Outro modelo`", "`/new`", "`/new space`", "Ctrl+S", "Tab", "Esc", "Ctrl+C",
		"tecle `r`", "`R`", "sessão nova", "conta padrão do tipo", "juntá-lo", "claude-code", "segundo login real", "nenhum agente roda",
		"Um único select `Provedor / Modelo` lista, por conta, os modelos das contas claude-code e da `api` (contas codex ainda não aparecem)",
		"Ctrl+C interrompe o turno do agente selecionado, como no resto da tela; o formulário continua aberto (Esc cancela)."} {
		if !strings.Contains(sec, want) {
			t.Errorf("section lacks %q", want)
		}
	}
	// /new is a one-screen form now: no separate process, no question wizard.
	for _, stale := range []string{"processo separado", "assistente de perguntas", "mago de perguntas", "sair da tela", "saindo da tela", "deixa a tela", "sai da tela para", "Ctrl+C também cancela", "um select de provedor (a conta) e um select de modelo"} {
		if strings.Contains(strings.ToLower(readme), strings.ToLower(stale)) {
			t.Errorf("README still says %q", stale)
		}
	}
	if !strings.Contains(readme, "/new                     cria um agente num formulário na própria tela") {
		t.Error("README must describe /new as an in-screen form")
	}
}

func TestReadme_ModelsSection(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sec, _ := strings.Cut(string(b), "\n## Provedores e contas\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	if !strings.Contains(sec, "\n### Modelos de cada conta\n") {
		t.Fatal("section lacks \"### Modelos de cada conta\"")
	}
	_, models, _ := strings.Cut(sec, "\n### Modelos de cada conta\n")
	models, _, _ = strings.Cut(models, "\n### ")
	for _, want := range []string{
		"`codex debug models`",
		"API de modelos da Anthropic",
		"o `claude` não lista modelos e o login dele não pode ser lido",
		"a lista vem da Veronica",
		"`opus`, `sonnet`, `haiku`",
		"o modelo precisa ser escolhido",
		"`models:` que já estão no `providers.yaml` continuam valendo",
		"editados à mão no arquivo",
		"digita em `Outro modelo` do `/new`",
		"tecla `m`",
		"tecla `u`",
		"Espaço",
		"Ctrl+S",
		"Desligar não bloqueia",
		"`Outro modelo` aceita qualquer id",
		"Modelos novos entram ligados",
		"continua desligado",
		"`/new`",
		"atualização é manual",
		"agentes Codex ainda não rodam",
		"segundo login real",
		"nunca exercitado com o `codex` real nem com a API real",
		"só cria o agente com o `Outro modelo` preenchido",
		"na conta padrão do primeiro tipo que roda nesta máquina",
		"binários da Veronica anteriores a esta versão tratam um `providers.yaml` com `catalog`, `disabled` ou `builtins` como inválido e o movem para `providers.yaml.bad-<hora>`",
	} {
		if !strings.Contains(models, want) {
			t.Errorf("models section lacks %q", want)
		}
	}
}

func TestReadme_APIKeySection(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sec, _ := strings.Cut(string(b), "\n## Provedores e contas\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	if !strings.Contains(sec, "\n### Contas com chave de API\n") {
		t.Fatal("section lacks \"### Contas com chave de API\"")
	}
	_, keys, _ := strings.Cut(sec, "\n### Contas com chave de API\n")
	keys, _, _ = strings.Cut(keys, "\n### ")
	if strings.Contains(string(b), "Modelos extras") {
		t.Error("README still mentions the removed Modelos extras field")
	}
	for _, want := range []string{
		"`Provedor` (só Claude e Codex)",
		"`Chave da API (opcional)`",
		"A chave é opcional: vazia, a conta usa login",
		"Claude** com chave preenchida = conta de chave de API",
		"a chave fica guardada para quando os agentes Codex rodarem",
		"`secrets.yaml`", "`0600`", "texto simples", "só com os ids das contas e as chaves",
		"nunca em `providers.yaml` nem nos backups dele",
		"`secrets.yaml.bad-<hora>`",
		"`Acesso: chave de API (…1234)`",
		"A chave nunca vai para log, mensagem de erro, linha de status",
		"A tecla `k`",
		"Remover a conta (`d`) apaga a chave dela",
		"A chave trocada só vale para um agente já aberto depois de reabri-lo",
		"Duas Veronicas gravando ao mesmo tempo podem perder uma alteração: a última gravação vale.",
		"como o `api_key` do `config.yaml`",
		"A chave do Codex ainda não é usada",
		"Nada disso foi exercitado com chaves ou contas reais",
		"As contas de chave de API ignoram as variáveis de ambiente do SDK da Anthropic",
		"A conta embutida `api` das versões anteriores foi removida",
	} {
		if !strings.Contains(keys, want) {
			t.Errorf("api key section lacks %q", want)
		}
	}
	if !strings.Contains(sec, "`k` troca a chave de API da conta") {
		t.Error("the /providers keys lack k")
	}
	// The old claim that every key lives in the environment is gone.
	if strings.Contains(sec, "Chaves e logins ficam onde sempre ficaram") {
		t.Error("README still says every key stays in ANTHROPIC_API_KEY/config.yaml")
	}
}

func TestReadme_SecretsSecurityAndRecovery(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	_, sec, _ := strings.Cut(readme, "\n## Segurança\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	for _, want := range []string{
		"as ferramentas dos agentes conseguem ler `config.yaml` e `secrets.yaml` (e os backups `secrets.yaml.bad-*`) como qualquer outro arquivo seu",
		"A `shell` não tem restrição",
		"não dê a agentes ferramentas em que você não confia com as suas chaves",
		"`read_file`, `write_file` e `edit_file` recusam `secrets.yaml`, os backups `secrets.yaml.bad-*` e os temporários `.secrets-*`",
		"proteção parcial: a `shell` (e o que ela rodar) NÃO é coberta",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("Segurança lacks %q", want)
		}
	}
	_, keys, _ := strings.Cut(readme, "\n### Contas com chave de API\n")
	keys, _, _ = strings.Cut(keys, "\n### ")
	want := "Se `secrets.yaml` estiver inválido, a Veronica o move para `secrets.yaml.bad-<hora>` (0600), avisa em uma linha e abre as chaves vazias (somente leitura); para recuperar as chaves, corrija o backup e renomeie-o de volta para `secrets.yaml`."
	if !strings.Contains(keys, want) {
		t.Errorf("api key section lacks the recovery sentence")
	}
}

// The add-account form has no folder field: the README must not tell the
// user to type a Pasta there, and must explain who decides the folder.
func TestReadme_AddFormHasNoPastaField(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sec, _ := strings.Cut(string(b), "\n## Provedores e contas\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	_, form, _ := strings.Cut(sec, "Ao adicionar uma conta (`a` em `/providers`)")
	form, _, _ = strings.Cut(form, "\n")
	if form == "" || strings.Contains(form, "Pasta") {
		t.Errorf("add-form paragraph missing or still mentions Pasta: %q", form)
	}
	for _, stale := range []string{"a `Pasta` é a pasta desse login", "a `Pasta` some do formulário", "e `Pasta`"} {
		if strings.Contains(sec, stale) {
			t.Errorf("README still says %q", stale)
		}
	}
	for _, want := range []string{
		"`Provedor` (só Claude e Codex), `Rótulo`, `Id` e `Chave da API (opcional)`",
		"O formulário não pergunta a pasta da conta: a Veronica decide.",
		"`<config>/accounts/<id>`",
		"a primeira conta Codex usa a pasta do próprio programa",
		"editar o `home:` da conta em `providers.yaml` à mão (caminho absoluto, exclusivo dessa conta)",
		"O comando de login mostrado em `Detalhes` já inclui a pasta.",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("section lacks %q", want)
		}
	}
}

// The "Agentes que conversam" section (MSG-55) describes the tools, the
// limits and the risk of gerencia_agentes, and says it was never run with the
// real model.
func TestReadme_AgentMessagingSection(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	if strings.Count(readme, "\n## Agentes que conversam\n") != 1 {
		t.Fatal("README lacks the section \"Agentes que conversam\" (or has it twice)")
	}
	_, sec, _ := strings.Cut(readme, "\n## Agentes que conversam\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	for _, want := range []string{
		"`send_message`", "`list_agents`",
		"caixa de entrada", "as mensagens que estão esperando se perdem quando a Veronica fecha",
		"20 mensagens", "8000 caracteres",
		"8 saltos", "a mensagem do usuário zera a contagem",
		"`Stop`", "corta a cadeia inteira",
		"`fala_com_agentes`", "ligado por padrão", "`fala_com_agentes: false`",
		"`gerencia_agentes`", "desligado por padrão", "`create_agent`", "`update_agent`",
		"só num turno iniciado por você",
		"pode ter mais poder que o agente que o criou",
		"o histórico acompanha",
		"os comentários do YAML se perdem",
		"`de <remetente> ›`", "`/runs`", "`/new`",
		"nada disso foi exercitado com o modelo real",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("section lacks %q", want)
		}
	}
	// The README must not promise what the feature does not do.
	for _, stale := range []string{"agentes que delegam tarefas a outros"} {
		if strings.Contains(readme, stale) {
			t.Errorf("README still says %q", stale)
		}
	}
}

// The "Fluxos de trabalho" section describes the format, the commands and
// the risks of the flows.
func TestReadme_FlowsSection(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	if strings.Count(readme, "\n## Fluxos de trabalho\n") != 1 {
		t.Fatal("README lacks the section \"Fluxos de trabalho\" (or has it twice)")
	}
	_, sec, _ := strings.Cut(readme, "\n## Fluxos de trabalho\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	for _, want := range []string{
		"`agente`", "`condicao`", "`aprovacao`", "`para_cada`",
		"`{{nome}}`", "`{{item}}`", "só para a frente", "`fim`",
		"`/flows`", "`/flow new`", "`/flow run", "`/flow show", "`/flow stop", "`/flow delete",
		"`/flow edit <fluxo>`",
		"conversa nova", "histórico vazio", "não é gravado na conversa do agente",
		"pasta do Claude da conta",
		"só as ferramentas do próprio agente", "`send_message`",
		"precedido de uma `aprovacao`", "só na tela",
		"Fechar a Veronica para as execuções abertas",
		"`<base>/workflows/<nome>.yaml`", "0600", "texto simples", "`workflows/runs.jsonl`",
		"o texto dos resultados dos passos não vai para esse arquivo",
		"acesso TOTAL",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("section lacks %q", want)
		}
	}
	_, tela, _ := strings.Cut(readme, "\n## Tela da Veronica\n")
	tela, _, _ = strings.Cut(tela, "\n## ")
	if !strings.Contains(tela, "/flows ") || !strings.Contains(tela, "/flow new") {
		t.Error("Tela da Veronica lacks the flow commands")
	}
}

// The MCP section is honest about what "only the user grants mcp" covers,
// says tool results go to the audit, and has the refresh and flow steps of
// the manual test.
func TestReadme_MCPSection(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sec, _ := strings.Cut(string(b), "\n## Jira e Confluence (MCP)\n")
	sec, _, _ = strings.Cut(sec, "\n## ")
	for _, want := range []string{
		"um agente com `write_file`, `edit_file` ou `shell` pode editar o YAML",
		"o resultado inteiro da chamada",
		"ponha o `expiry` do servidor no passado",
		"`refresh_token` mudaram",
		"Repita o passo 8 com um agente do modo conta (`claude-code`)",
		"rode um fluxo com um passo de um agente com `mcp: atlassian` logado",
		"nenhuma ferramenta de leitura disponível",
		"tente de novo mais tarde",
	} {
		if !strings.Contains(sec, want) {
			t.Errorf("section lacks %q", want)
		}
	}
	if strings.Contains(sec, "Só o usuário concede `mcp`: as ferramentas") {
		t.Error("section still claims only the user grants mcp without the file caveat")
	}
}
