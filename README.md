# Veronica

Um app para criar agentes de IA e conversar com eles. Cada agente tem nome, instruções, modelo, ferramentas e pasta de trabalho; os agentes conversam entre si, em grupos e por tarefas, e tudo fica salvo na sua máquina.

O código é público para **uso não comercial** (veja [Licença](#licença)).

> **Atenção:** os agentes trabalham na sua máquina (comandos, arquivos e endereços da internet). Leia [Segurança](#segurança) antes de começar.

![Conversa com um agente que pergunta antes de seguir](docs/img/conversa-mach.png)

## Telas

Os prints usam dados de demonstração.

### Grupos de agentes

![Grupo em que os agentes montam juntos um plano de lançamento](docs/img/grupo-mach.png)

### Workflows

![Workflow com agentes, condição e aprovação](docs/img/workflows-mach.png)

### Quadros

![Quadro de tarefas com responsáveis, prazos e prioridades](docs/img/quadros-mach.png)

### Consumo

![Limites da conta e custo por dia e por modelo](docs/img/consumo-mach.png)

## Instalar

A Veronica é um app para Windows, Linux e Mac. Na [página de versões](https://github.com/lucas-dev3/veronica/releases/latest):

- **Windows:** baixe `Veronica-windows-x64-setup.exe`. Instala só para você, sem administrador. O Windows avisa que o instalador não é assinado.
- **Linux e Mac:**

      curl -fsSL https://raw.githubusercontent.com/lucas-dev3/veronica/main/install.sh | sh

  No Linux (x86_64) vai para `~/.local/bin/veronica`; no Mac, para `~/Applications`. O download é conferido (SHA256).

Seus dados ficam em `~/.config/veronica`; apague essa pasta só se quiser perder agentes, conversas e contas.

## Atualizar

O app avisa quando há versão nova e **pergunta antes de instalar**; também dá para procurar em Configurações, Sobre. A atualização é conferida por assinatura antes de ser instalada.

## Primeiro agente

1. Em Configurações, Provedores, baixe um provedor (Claude, ChatGPT, Muse ou Gemini) e entre na sua conta.
2. Crie um agente: nome, conta, modelo, instruções, ferramentas e pasta de trabalho.
3. Converse com ele. A agente fixa, **Veronica**, também cria e organiza agentes, espaços e grupos quando você pede.

No Windows, a Veronica pode rodar no próprio Windows ou numa distribuição do WSL (Configurações, "Onde a Veronica roda").

Skills, apps conectados e como desenvolver estão em [desktop/README.md](desktop/README.md).

## Segurança

- Um agente pergunta antes de executar comandos e alterar arquivos, a não ser que esteja com as permissões liberadas. Liberado, ele usa a máquina sem pedir.
- O que os agentes fazem vai para o registro `audit.jsonl`, na pasta de dados.
- Os logins ficam na sua máquina, mas um agente com a ferramenta de comandos consegue ler os arquivos do seu usuário. Só dê comandos a quem você confiaria essas contas.

## Licença

[PolyForm Noncommercial 1.0.0](LICENSE). Você pode usar, modificar e redistribuir para fins **não comerciais**. Uso comercial, inclusive no trabalho dentro de uma empresa, precisa de autorização do autor.

O código de terceiros incluído está em [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). Veronica não é um produto da Anthropic nem tem ligação com ela.
