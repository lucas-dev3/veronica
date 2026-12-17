# Veronica

Crie agentes de IA com os modelos Claude, da Anthropic, e converse com eles no terminal. Cada agente tem nome, instruções, modelo, ferramentas e pasta de trabalho; os agentes podem conversar entre si, e as conversas ficam salvas.

O código é público para **uso não comercial** (veja [Licença](#licença)).

> **Atenção:** nesta versão os agentes têm acesso **total** à sua máquina (comandos, arquivos e endereços da internet), **sem pedir permissão**. Use apenas instruções em que você confia, e leia [Segurança](#segurança) antes de começar.

## Requisitos

- Linux, Windows com WSL ou macOS (no macOS ainda não foi testada)
- `curl`, para instalar
- Uma forma de acesso ao Claude, uma das duas:
  - **chave da API da Anthropic** (recomendado), cobrada por uso;
  - ou o [Claude Code](https://code.claude.com) instalado, usando a sua assinatura.

## Instalar

    curl -fsSL https://raw.githubusercontent.com/lucas-dev3/veronica/main/install.sh | sh

No Windows, rode dentro do WSL. O programa vai para `~/.local/bin`, sem `sudo`; o instalador confere o download (SHA256) e avisa se essa pasta não estiver no `PATH`. Para ler o script antes de rodar:

    curl -fsSLO https://raw.githubusercontent.com/lucas-dev3/veronica/main/install.sh
    less install.sh
    sh install.sh

Quem tem Go 1.25 ou superior também pode compilar: `go install github.com/lucas-dev3/veronica/cmd/veronica@latest` (vai para `~/go/bin`).

Para remover o programa: `rm -f ~/.local/bin/veronica ~/.local/bin/veronica.anterior`. Seus dados ficam em `~/.config/veronica` e `~/.local/share/veronica`; apague essas pastas só se quiser perder agentes, conversas e chaves.

## Atualizar

Quando houver versão nova, a Veronica avisa ao abrir e **pergunta antes de instalar**: `s` atualiza, `n` não pergunta de novo sobre essa versão. `/update` procura e instala quando você quiser. O programa anterior fica ao lado, como `veronica.anterior`. Seus agentes, conversas e contas não são tocados.

Ela consulta a página de versões do GitHub, sem enviar nada seu, no máximo a cada 6 horas. `VERONICA_NO_UPDATE=1` desliga a consulta ao abrir. Uma cópia compilada por você a partir do código, sem número de versão, não consulta nem se atualiza.

## Primeiro agente

1. Abra a tela: `veronica`
2. Cadastre o acesso: digite `/providers` e tecle `a`. Escolha o provedor `Claude`, dê um nome (rótulo e id) e:
   - **com chave de API:** cole a chave no campo `Chave da API`;
   - **com assinatura:** deixe o campo vazio e salve. A primeira conta usa o mesmo login do `claude` deste computador: se ele já está logado, está pronto. Se não, tecle `l` (atenção: nessa conta, o `l` troca também o login do próprio `claude`).
3. Volte com `Esc` e digite `/new`. Informe o nome, a conta e o modelo, as instruções, as ferramentas e a pasta de trabalho. `Ctrl+S` salva.
4. Converse: `/chat <nome do agente>`

`/help` lista os comandos. `/quit` sai.

Seus agentes, conversas e chaves ficam em `~/.config/veronica`, na sua máquina.

## A agente Veronica

A Veronica já vem com uma agente fixa, chamada `veronica`. Ela aparece no painel entre os agentes avulsos, sem você criar nada (enquanto ela é a única, o painel mostra como criar o seu primeiro agente), e serve para organizar a equipe: cria, ajusta e apaga agentes, cria e organiza espaços e cria canais. Peça a ela como a qualquer agente:

    /run veronica crie um agente redator, sem ferramentas, e um canal conteudo com ele e o operador

- **Fixa.** Ela não tem arquivo em `agents/`: `/edit`, `/move` e `/delete` param nela com um aviso, e as ferramentas `update_agent` e `delete_agent` de outro agente gerente também são recusadas. O `/clear` limpa a conversa dela, como a de qualquer agente.
- **O que ela tem.** As ferramentas de gerência (`gerencia_agentes` ligado: `create_agent`, `update_agent`, `delete_agent`, `list_models`, as de espaço e `create_channel`), as de conversa entre agentes, tarefas e memória. Não tem `shell` nem arquivos: ela cria ou aciona quem faz o trabalho.
- **Outros agentes falam com ela** por `send_message`, como com qualquer agente. Mas criar, alterar e apagar só valem em pedido seu: ela não tem `gerencia_sem_usuario` nem `apaga_agentes_sem_usuario`, então o pedido de outro agente é recusado e ela responde o que você precisa pedir.
- **Conta e modelo.** Usa a conta padrão (`/providers`). Numa conta Claude, o modelo é o Sonnet; se você o desligou nos modelos da conta (tecla `m`), o Opus e depois o Haiku. Ela não usa o primeiro da lista (o Fable) porque nem todo plano o inclui. Numa conta de chave de API, usa o primeiro modelo que o `/new` ofereceria. Se você muda a conta padrão, ela acompanha, sem reiniciar. Para escolher outra conta ou outro modelo só para ela, use `/model` na conversa dela; `/model padrão` volta à escolha automática. A escolha fica em `veronica-model.yaml`, no diretório base; se a conta sair ou o modelo for desligado, ela volta sozinha à escolha automática.

Limites honestos:

- Um arquivo `agents/veronica.yaml` seu (de antes desta versão, ou escrito à mão) não é mais carregado: aparece nos problemas do painel com o pedido de renomear, e não é alterado. A conversa que esse agente tinha (`sessions/veronica.jsonl`) passa a ser a da agente fixa.
- Um agente `veronica` dentro de um espaço continua funcionando, pelo caminho completo (`espaço/veronica`); o nome curto `veronica` é sempre a agente fixa.
- As instruções dela são fixas no programa: não dá para ajustar o jeito de ela trabalhar.
- Com o modelo real (modo conta) foram exercitados: criar um agente e um canal a pedido do usuário, responder à pergunta de outro agente e as recusas de `/edit`, `/move` e `/delete`. O modo API e a recusa de `update_agent`/`delete_agent` vindos de outro gerente só rodaram em testes automáticos.

## Configuração

- Modo `api`: cada requisição pede o cache de prompt da Anthropic (validade de 5 minutos). Reler o que está no cache é bem mais barato; gravar custa um pouco mais que a entrada comum.
- Chave (só modo `api`): cadastre uma conta de chave de API em `/providers` (tecla `a`, com a chave preenchida); a chave fica em `secrets.yaml`. `ANTHROPIC_API_KEY` e `api_key` do `config.yaml` não são mais usadas pelos agentes. `default_model` pode ficar no `config.yaml`, assim como a seção opcional `flows:` com os limites dos fluxos (veja "Fluxos de trabalho").
- Diretório base: `$VERONICA_HOME`; senão `$XDG_CONFIG_HOME/veronica`; senão `~/.config/veronica`.
- Dentro dele: `config.yaml`, `agents/<nome>.yaml` (ou `agents/<espaço>/<nome>.yaml`, veja "Espaços"), `sessions/<nome>.jsonl` (histórico; dentro de um espaço, `sessions/<espaço>/<nome>.jsonl`), `sessions/<nome>.claude.json` (marcador do modo, da conta e da sessão do Claude Code; só existe para conversas do modo conta), `providers.yaml` (contas de provedor, veja "Provedores e contas"), `secrets.yaml` (chaves das contas de chave de API, veja "Contas com chave de API"), `workflows/` (fluxos de trabalho e o histórico das execuções deles, veja "Fluxos de trabalho"), `usage.jsonl` e `limits.json` (uso e limites por conta, veja "Uso e limites") e `audit.jsonl` (auditoria).
- `VERONICA_CLAUDE_PATH`: caminho do executável `claude`, se ele não estiver no `PATH`.

## Uso

    veronica             abre a tela da Veronica (precisa de um terminal)
    veronica --help      mostra como abrir
    veronica --version   mostra a versão

Não há subcomandos: criar, conversar, editar, mover e apagar agentes, espaços e fluxos é tudo feito dentro da tela (`/help` lista os comandos).

Nos comandos da tela, `<agente>` é o nome completo (`empresa/financeiro/analista`) ou o nome curto (`analista`), se só um agente tiver esse nome.

Um agente só pode estar aberto em um terminal por vez. A pasta de trabalho aceita `~/...` e caminhos relativos (convertidos em absolutos ao criar o agente); vazia, vale a pasta em que a Veronica foi aberta.

## Tela da Veronica

`veronica` abre uma tela cheia no terminal, de onde você acompanha e conversa com todos os agentes ao mesmo tempo. Em terminais grandes ela é o painel descrito em "Painel". Em terminais menores (abaixo de 100×24) ela vira uma lista compacta que ocupa a tela toda: uma única caixa com a tabela de agentes e, quando cabem, separados por uma linha `├─ Detalhes · nome ─┤`, os detalhes do agente selecionado (e, com altura sobrando, as últimas linhas da saída); embaixo, a linha de estado e a linha de comando. Não há menu lateral: as outras páginas (execuções, logs, ajuda, espaços, provedores, uso, MCP) abrem pelos comandos `/runs`, `/logs`, `/help`, `/spaces`, `/providers`, `/usage` e `/mcp`, cada uma em tela cheia, e `Esc` volta à lista ou ao painel. Todas as telas usam o mesmo estilo (veja "Painel"). Sem um terminal interativo (por exemplo, com a saída redirecionada), `veronica` sem argumentos só mostra a ajuda.

Comandos (digite na linha de baixo e dê Enter):

    /agents                  lista os agentes
    /chat <agente>           abre a conversa com o agente
    /run <agente> <tarefa>   envia uma tarefa ao agente sem abrir a conversa
    /new                     cria um agente num formulário na própria tela (Ctrl+S salva, Esc cancela)
    /edit [agente]           edita um agente no mesmo formulário do /new, já preenchido (Ctrl+S salva, Esc cancela); /config é outro nome do mesmo comando
    /model [modelo]          troca a conta e o modelo do agente da conversa (ou do selecionado na lista): sem modelo, abre a lista
    /stop [agente]           interrompe o turno do agente
    /delete [agente]         apaga um agente, depois de confirmar (s apaga, h apaga com o histórico, n cancela)
    /clear                   (dentro da conversa) limpa o histórico do agente dela, depois de confirmar (y limpa, n cancela)
    /new space               cria um espaço num formulário na própria tela (Ctrl+S salva, Esc cancela)
    /providers               gerencia as contas de provedor (veja "Provedores e contas")
    /usage                   mostra os limites e o uso de cada conta (veja "Uso e limites")
    /mcp                     gerencia os servidores MCP externos: Jira e Confluence (veja "Jira e Confluence (MCP)")
    /spaces                  lista os espaços, com a quantidade de agentes e a descrição
    /move <agente> <espaço|-> move o agente e o histórico para o espaço (- = solto)
    /runs                    mostra as execuções recentes (de todos os agentes, as mais novas primeiro)
    /logs [agente]           mostra os eventos do agente nesta sessão
    /new channel             cria um canal, uma sala onde você e vários agentes conversam, num formulário (veja "Canais")
    /channel <canal>         abre a sala do canal; o mesmo que Enter na linha # do painel
    /flows                   lista os fluxos de trabalho e a última execução de cada (veja "Fluxos de trabalho")
    /flow new|run|show|stop|delete
                             cria, executa, mostra, para ou apaga um fluxo
    /help                    mostra os comandos e as teclas (digite `/` para ver as sugestões)
    /sound                   liga ou desliga o som de término
    /panel                   mostra ou esconde a coluna lateral (também Ctrl+B): na lista, logs e resultados; na conversa, Contexto, Memória e Custo
    /update                  procura uma versão nova e atualiza
    /quit                    sai da Veronica

Teclas: Tab e ↑ ↓ selecionam o agente (na página de logs, mudam o agente cujos eventos aparecem); Enter executa o comando ou, com a linha vazia, abre a conversa do agente selecionado; na conversa, Enter envia a mensagem (as outras teclas da conversa estão em "Conversa"); Esc fecha a conversa ou a página aberta (`/runs`, `/logs`, `/help`, `/spaces`, `/providers`, `/usage`, `/mcp`) e volta à lista, ou ao painel (o agente continua trabalhando); Ctrl+C interrompe o agente selecionado (ou o da conversa) e nunca fecha a Veronica; `q`, na lista e com a linha vazia, sai.

Sugestões: digitar `/` abre, logo acima da linha de comando, a lista de comandos com o uso e a descrição de cada um, filtrada conforme você digita (`/ru` mostra `/run` e `/runs`). ↑ ↓ escolhem, Tab completa, Enter executa o comando já completo ou completa o que está pela metade, Esc fecha (um segundo Esc volta, como antes). Depois do comando, a lista sugere os agentes (`/chat`, `/run`, `/stop`, `/logs`, `/move`; pelo nome ou pelo caminho, e o caminho quando o nome se repete) e, no `/move`, os espaços e `-` (solto). Enquanto a lista está aberta, ↑ ↓ não mexem na seleção dos agentes.

Estados de um agente: `parado`, `trabalhando`, `aguardando vaga`, `terminou`, `com falha` e `ocupado (outra Veronica)` (o agente está aberto em outro terminal, em outra Veronica aberta). A tabela do painel usa as palavras da imagem de referência para os mesmos estados: `pausado`, `rodando`, `na fila`, `concluído`, `com falha` e `ocupado`.

Regras:

- No máximo 3 agentes trabalham ao mesmo tempo. Um quarto pedido espera em `aguardando vaga` e começa quando uma vaga abre.
- Um turno por agente por vez. Uma mensagem sua para um agente que trabalha não é recusada: entra no turno em andamento, quando ele atende a um pedido seu, ou é lida logo depois dele (veja "Você escreve a um agente ocupado"). Para interromper, use `/stop`.
- No modo conta, o processo `claude` de um agente fica aberto entre os turnos e é encerrado depois de 2 minutos ocioso; o turno seguinte abre outro e retoma a sessão.
- Os agentes só trabalham enquanto a Veronica está aberta. `/quit` com agentes trabalhando pergunta antes (`s` interrompe todos e sai, `n` ou Esc cancela); ao sair, os turnos em andamento são interrompidos e o que já foi respondido fica salvo no histórico.
- Avisos que os agentes gerariam no terminal (por exemplo, versão do `claude` diferente da testada) são mostrados quando a tela fecha, para não bagunçá-la.

A tela AINDA NÃO foi usada pelo desenvolvedor com o modelo real, em nenhum dos modos: os testes rodam a tela com agentes falsos e a Veronica com um servidor falso (modo `api`) ou um `claude` falso (modo conta). Vale o mesmo cuidado da seção "Teste com o modelo real": anote a mensagem exata de qualquer falha.

## Painel

Em um terminal com pelo menos 100 colunas por 24 linhas, a tela da Veronica abre como um painel. De cima para baixo:

- Cabeçalho: `> veronica` com a versão (em cinza: num binário compilado de uma versão marcada, a tag, por exemplo `v1.2.3`; compilado de um checkout git, o começo do commit, por exemplo `11afe56`, com `-dirty` se havia mudanças não commitadas; sem informação de VCS, nada), o que ele é e o relógio com a data (`[ dom, 29 nov 14:05:09 ]`; só `[ dom 14:05:09 ]` quando falta espaço) e, em terminais grandes, o mascote (veja abaixo).
- Faixa de resumo, com 4 caixas: visão geral (agentes), com `total de agentes` (ou `ocupados (outra Veronica)` no lugar dele quando há agentes presos por outra Veronica), `ativos (rodando)`, `na fila (aguardando)`, `pausados` (parados mais os que terminaram) e `com falha`, cada estado com o nome e o número na cor dele; tarefas das últimas 24 horas (concluídas, em execução, com falha, interrompidas e o total); progresso geral de execução, com a taxa de conclusão real (concluídas sobre as terminadas; verde a partir de 80%, amarela a partir de 50%, vermelha abaixo, `--` sem tarefas terminadas) e a participação de cada estado (`ativos`, `na fila`, `pausados`, `com falha`) em barra e porcentagem (um estado com agentes sempre ganha ao menos uma célula da barra); e totais, com um minigráfico das tarefas terminadas por hora nas últimas 24 horas (alinhado à direita; com espaço, duas células por hora), as tarefas concluídas, o tempo total (somado das tarefas das últimas 24h) e as execuções de hoje (incluindo as em andamento). Numa caixa estreita os rótulos longos viram curtos (`rodando`, `na fila`, `ocupados`), todos juntos: a caixa nunca mistura os dois.
- Tabela de agentes em árvore por espaço, com a função (a `responsabilidade` do agente, ou a `description`, numa etiqueta na cor do agente, por exemplo `CEO`; a coluna some em tabelas estreitas ou quando nenhum agente tem função), o estado (com cor e símbolo: ▶ rodando, … na fila, ■ pausado, ✓ concluído, ✗ com falha, ⊘ ocupado), a tarefa atual, o tempo e a atividade (um spinner enquanto o agente roda, seguido da última ferramenta usada; `·` e a última ferramenta quando parado). Os grupos de espaço são recolhíveis: `Enter` no cabeçalho do espaço recolhe ou expande o grupo.
- Logs recentes, em tempo real, no formato `hora [agente@espaço] texto`; quando falta espaço, o `@espaço` sai antes de o nome do agente ser cortado, para sobrar texto.
- Resultados das últimas tarefas: símbolo (✓ certo, ✗ falha, ■ parada), `[agente@espaço]` (com a mesma regra), a tarefa e a duração alinhada à direita; numa falha, o começo do erro quando cabe.
- Logs e resultados mostram quantas linhas couberem: até 40 linhas de log e 30 resultados numa tela alta.
- Rodapé: o erro do agente selecionado quando ele falhou (com a dica de como seguir, por exemplo `/clear`), senão as teclas (`Tab`, `Enter`) e os comandos das páginas (`/runs`, `/logs`, `/help`); e a linha de comando.

Estilo: todas as telas (painel, conversa, execuções, logs, ajuda, espaços, provedores, uso, lista compacta) usam o mesmo tema: caixas com título em ciano (em negrito nas caixas do painel e na caixa com o foco), uma cor por estado e os mesmos símbolos. A lista compacta usa as palavras longas dos estados (`trabalhando`, `aguardando vaga`, `parado`, `terminou`). Com `/` aparece o menu de sugestões de comandos acima da linha de comando.

Abaixo de 100×24 a tela volta à lista compacta de agentes e detalhes, em tela cheia, com as mesmas caixas. Nela os cabeçalhos de espaço também são selecionáveis e `Enter` num cabeçalho recolhe ou expande o grupo (como no painel); num agente, abre a conversa. As páginas (`/runs`, `/logs`, `/help`, `/spaces`, `/providers`, `/usage`) e a conversa abrem em tela cheia sobre o painel ou a lista, em qualquer tamanho de terminal; `Esc` volta. Enquanto uma página cobre o painel, o relógio, o spinner e o mascote param; voltam quando ela fecha. A ajuda (`/help`) mostra as teclas em uma grade quando cabe.

### Som de término

Quando todos os agentes e fluxos param e a última coisa que terminou deu certo, a Veronica toca um som: um só para uma cadeia inteira de agentes, cerca de 2 segundos depois de tudo parar. Uma falha toca outro som na hora. Interromper um turno não toca nada. `/sound` desliga e liga (ao ligar, toca uma amostra), e a escolha é lembrada em `sound.yaml`.

Os arquivos `sounds/sucesso.wav` e `sounds/falha.wav`, no diretório base, substituem os sons que vêm no programa (`.wav`, até 5 MB). A reprodução usa o `afplay` no macOS, o `powershell.exe` do Windows no WSL e o `paplay` ou o `aplay` nos outros Linux; sem nenhum, a Veronica avisa uma vez e fica muda.

### O mascote

A partir de 120×30 o painel mostra, à esquerda do cabeçalho, a Veronica, uma mocinha ruiva desenhada em meio-blocos (12 colunas × 8 linhas de texto, ou seja 12×16 pixels: cada linha de texto leva duas linhas de pixels) que muda conforme o que acontece: parada ela respira, pisca e a luz ao lado da mão cintila; trabalhando (algum agente rodando) a luz pulsa com faíscas em volta; comemora por uns 2 s quando uma tarefa termina bem; e mostra um alerta (luz vermelha piscando) quando uma falha; uma tarefa que termina enquanto o mascote não está visível não é comemorada depois, e uma comemoração não interrompe um alerta. Ela é redesenhada 4 vezes por segundo parada e 8 vezes por segundo trabalhando, e só enquanto está visível. `VERONICA_NO_ANIM` com qualquer valor não vazio, inclusive `0`, desliga a animação (a Veronica fica parada, na primeira imagem do estado parado). Abaixo de 120×30 não há mascote.

### Histórico de tarefas (`runs.jsonl`)

Cada turno terminado é anexado a `runs.jsonl`, ao lado do arquivo de auditoria (`$VERONICA_HOME`, senão `~/.config/veronica`). O arquivo é criado com permissão 0600, só recebe linhas novas e gira para `runs.jsonl.1` quando passa de 5 MB. Cada linha guarda só: agente, tarefa (cortada em 200 caracteres), hora de início, duração, resultado e erro. As respostas dos agentes não são gravadas aqui. Ao reabrir a Veronica, as tarefas das últimas 24 horas aparecem de novo no resumo e nos resultados. Só o arquivo atual é lido: logo depois de uma rotação, o resumo pode mostrar menos tarefas (no máximo as 1000 mais recentes). Se o arquivo não puder ser lido ou gravado, o rodapé do painel mostra um aviso e a Veronica continua, só com a memória da sessão.

### O que o painel não mostra

- Saúde dos agentes: não existe uma medida confiável dela, então não há coluna nem caixa de saúde.
- Progresso por tarefa: um agente não sabe quanto falta para terminar, então nenhuma barra de progresso por tarefa seria verdadeira. O "progresso geral" do resumo é a taxa de conclusão das tarefas (e a participação por estado), não o andamento de uma tarefa.
- Ícone por agente: a tabela não tem um ícone próprio para cada agente (só o símbolo do estado).

### Limites conhecidos

- O painel não fica pixel-idêntico à imagem de referência: o mascote usa meio-blocos (12 colunas × 8 linhas, 12×16 pixels) e as barras de progresso e de participação por estado usam blocos (`█░`), não os gráficos em degradê da imagem; a coluna de atividade da tabela é um spinner com a última ferramenta.
- As cores dependem do terminal: TrueColor, 256 cores ou sem cor (a geometria é a mesma nos três).
- O mascote anima mesmo com tudo parado, e por isso a tela é redesenhada cerca de 4 vezes por segundo (8 trabalhando). Use `VERONICA_NO_ANIM` se isso incomodar (por exemplo, por SSH lento).
- Entre 100 e 120 colunas as colunas ficam apertadas e textos são cortados com `…`. Em 100×24 um grupo inteiro do fim da tabela (por exemplo, um espaço) pode ficar cortado, sem aviso de quantos faltam.
- O painel AINDA NÃO foi usado pelo desenvolvedor com o modelo real: só foi exercitado com dados de teste (agentes falsos) e com renderizações sem modelo. A primeira conversa real com o painel é sua: anote o que parecer errado.

## Conversa

`/chat <agente>` (ou Enter num agente) abre a conversa, que ocupa a tela toda. De cima para baixo:

- Barra de título: `Veronica <versão>  │  Conversa com <agente>`, uma régua `─` e o estado do agente.
- Caixa `Chat com <agente>`: cada mensagem tem uma linha com `[hh:mm]` (cinza) e quem fala (`Você` em amarelo; `◆ <agente>` na cor do agente) depois de uma linha em branco, o texto, usando a largura toda da caixa. Duas linhas em branco separam as mensagens. Mensagens gravadas antes de a Veronica guardar a hora mostram `--:--`. A resposta do agente é Markdown: títulos (`► Título` em ciano, sublinhado no primeiro nível; `› Título` do terceiro em diante), listas com `•`, numeradas e de tarefas (`☐`, `✓`), negrito, itálico, riscado, código em linha, blocos de código (com uma barra à esquerda, linhas longas quebradas e cores de sintaxe quando o bloco diz a linguagem: Go, JavaScript/TypeScript, Python, shell, SQL, JSON, YAML e parecidas), citações e tabelas (colunas alinhadas; em tela estreita o texto quebra dentro da coluna mais larga); links e endereços `http(s)` aparecem em azul; HTML aparece como texto simples. Todo texto é limpo de sequências de terminal antes de ser desenhado. A resposta que está chegando aparece ao vivo.
- Blocos visuais: quando a informação pede, o agente manda só os dados, num trecho `veronica:<tipo>` em YAML, e a Veronica desenha: `etapas` (trilho com progresso), `resumo` (faixa com o resultado), `ficha` (cartão com etiquetas), `tabela`, `grafico` (barras, ou colunas para valores no tempo), `aviso`, `comparacao` (opções lado a lado, com prós e contras), `linha-do-tempo` e `arvore` (arquivos por pasta e o que mudou em cada um). As cores e os símbolos de estado são os mesmos em todos. Etapas reenviadas com o mesmo título no mesmo turno substituem as anteriores. Bloco com erro aparece como texto. O que está no bloco é o que o agente disse: a Veronica não confere os dados. Um agente já aberto recebe as instruções dos blocos quando for reaberto.
- Arquivos alterados: a linha dos detalhes diz quantos arquivos mudaram e quantas linhas entraram e saíram; aberta, mostra o diff. Ele vem das chamadas de `edit_file` e `write_file` que deram certo, não do que o agente diz. O que o agente muda com `shell` não aparece, e um arquivo gravado por cima de outro mostra só o número de linhas.
- Equipe: quando o agente pede algo a outros agentes, um desenho mostra quem pediu a quem e em que pé está cada pedido. Ele fica à vista enquanto falta alguma resposta e depois vai para os detalhes.
- Detalhes recolhidos: na conversa fica à vista o que você e o agente dizem, e também as perguntas, os erros e os avisos da sessão. Os comandos do agente e as mensagens trocadas com outros agentes viram uma linha só, por exemplo `[13:51] ▸ 2 comandos · 1 falha · 2 mensagens com metro/ana, metro/bia`; enquanto o agente trabalha, ela começa com o que ele faz (`agora: …`). Clique na linha para abrir ou recolher só aquele trecho; `Ctrl+O` abre ou recolhe todos. Aberto, cada ferramenta aparece como `→ nome entrada`, uma falha como `✗ falha: …`, e cada mensagem entre agentes com quem mandou, o tipo (pedido, resposta, aviso) e o texto inteiro.
- Rolagem: `PgUp` `PgDn` uma página; `↑` `↓` andam pelo texto e pelas mensagens enviadas; com a entrada vazia, `Home` `End` vão ao começo e ao fim, e `Tab` e `Shift+Tab` pulam para a mensagem seguinte ou anterior do agente (no fim da conversa, `Tab` vai para o começo da última mensagem do agente). A vista acompanha o fim, a menos que você tenha rolado para cima: aí aparece `↓ N novas` no canto até você voltar (`End`).
- Linha de estado e caixa de entrada: `>` e o texto digitado (vazia, `Digite sua mensagem para <agente>…`) e, à direita, as teclas `TAB Navegar`, `ENTER Enviar` e `Esc Sair` (as que não cabem saem: primeiro `TAB`, depois `Esc`). Enter envia, Esc volta (o agente continua trabalhando), `/` abre o menu de sugestões sobre a parte de baixo da caixa da conversa e Ctrl+C interrompe o agente.

Com 110 colunas ou mais, à direita da conversa aparece uma coluna de 40 colunas com três caixas (a barra de título e a caixa de entrada continuam com a largura toda):

- **Contexto**, da definição do agente e do espaço: `Espaço`, `Caminho` (o nome completo), `Modelo` (`padrão` no modo conta quando o agente não define um), `Modo` (`conta Claude` ou `API`), `Pasta` (a pasta de trabalho efetiva, cortada pelo começo), `Resp.` (a responsabilidade) e `Agente ativo`, na cor do agente. Em 24 a 30 linhas a caixa mostra `Caminho`, `Modelo`, `Modo`, `Pasta` e `Agente ativo`; a partir de 31 linhas entra `Espaço` e a partir de 33 também `Resp.`.
- **Memória / contexto carregado**, o que o agente recebe de verdade em cada turno: o contexto de cada espaço acima dele (`Contexto do espaço empresa` / `+ 412 caracteres`, do mais externo para o mais interno), as instruções do próprio agente (tamanho), as ferramentas habilitadas, quantas notas o agente guardou na memória (`Notas que o agente guardou` / `+ 2, 1 lida(s) em toda conversa`) e os outros agentes do mesmo espaço com a responsabilidade (até 4, depois `+N`; agentes soltos não têm). Quando falta altura, os últimos itens saem inteiros.
- **Custo da conversa**: `Tokens de entrada`, `Tokens de saída`, o custo, `Duração` e `Janela de contexto` (`usado/total`), somados sobre a conversa inteira (inclusive sessões antigas) a partir do uso gravado em cada mensagem. `Tokens de entrada` é a entrada nova mais a escrita de cache; as leituras de cache ficam de fora (somadas chamada a chamada elas contam o mesmo contexto de novo a cada chamada e cresceriam quase ao quadrado, enganando ao lado da janela de contexto); o preço delas está no custo. `Duração` é o tempo das chamadas ao modelo no modo API e o tempo de parede de cada turno (com as ferramentas) no modo conta. O custo só aparece no modo conta, na linha `Custo (equiv. API) : US$0.012` (em verde): é o que o `claude` informa que os turnos custariam na API; a assinatura não cobra por token. O rótulo faz parte da linha do custo, então o valor nunca aparece sem ele (numa caixa estreita demais vira `Custo ≈`). No modo API a linha é `Custo estimado : —` e a janela fica `—` (a Veronica não tem tabela de preços): só os tokens e a duração.

Quando a altura é curta as caixas saem de baixo para cima: primeiro Custo (abaixo de 23 linhas de tela), depois Memória (abaixo de 16); abaixo de 11 linhas a coluna some. Em 24 linhas (o terminal padrão) as três caixas aparecem. Abaixo de 110 colunas a conversa usa a largura toda, sem as caixas; com menos de 50 colunas para as mensagens (telas de até uns 52 colunas) quem fala fica numa linha e o texto embaixo, e abaixo de 30 colunas a conversa fica sem bordas. `VERONICA_NO_ANIM` não muda nada na conversa (ela não tem animação).

Limites honestos:

- O custo de um turno interrompido (`/stop`, Ctrl+C, sair) não é somado: o uso só é gravado quando o turno termina.
- Mensagens antigas, gravadas antes de a Veronica guardar o uso, não contam; se nenhuma mensagem tiver uso, a caixa de custo mostra `sem dados ainda`.
- Depois de liberar ou mover o agente, a caixa de custo volta a `sem dados ainda` até a conversa ser reaberta (os totais só existem com o agente aberto).
- No modo conta, a chamada de ferramenta só é gravada no histórico depois que a ferramenta termina.
- Sprint, Jira, repositório e "arquivos relevantes" da imagem de referência não existem na Veronica e não aparecem.
- A tela da conversa só foi exercitada com dados de teste (agentes falsos e renderizações sem modelo), nunca com o modelo real.

## Conferência de término

Um turno que termina sem erro nem sempre é um pedido concluído: o agente pode ter feito 3 de 10 itens, ou escrito "vou verificar agora" e parado. Por isso, antes de o turno contar como terminado, a Veronica faz uma conferência: uma chamada a mais ao modelo do próprio agente, sem nenhuma ferramenta e sem as instruções dele, que lê o pedido, as ferramentas que o agente usou e a resposta final, e classifica em uma palavra: feito, continuar, depende do usuário, bloqueado ou aguardando. Na dúvida, ou se a chamada falhar ou responder outra coisa, vale "feito".

Quando o veredito é continuar, o agente recebe um aviso com o que falta e trabalha de novo, no mesmo turno: o chat mostra "conferência de término: continua 1 de 8. Falta: …", o painel segue mostrando o agente trabalhando, e o turno é um só no histórico. Se foi outro agente que pediu, ele recebe só a resposta da última passada. `Stop` interrompe também uma continuação.

Próximo passo anunciado: antes de chamar o modelo da conferência, a Veronica lê o fim da resposta. Se o agente terminou anunciando um passo que não fez ("Vou verificar agora.", "Agora vou corrigir o caminho.", "Rodando os testes…") ou oferecendo continuar o resto ("Posso continuar com o resto?", "Quer que eu continue com os próximos passos?"), ele continua no mesmo turno sem nenhuma chamada a mais ao modelo, e o chat mostra "continuação automática: continua 1 de 8 (anunciou o próximo passo e parou)". O reconhecimento é pelo texto, em português e em inglês, e é estreito de propósito: lê só a última frase, exige um verbo de trabalho que o agente faz sozinho, só vale para o anúncio em resposta curta (até 400 caracteres) e não dispara quando a frase espera você ("quando você confirmar", "se quiser", "depois da sua aprovação"), adia o passo ("amanhã", "mais tarde"), faz outra pergunta, quando a pergunta nomeia uma ação ("Posso continuar apagando os arquivos?"), ou quando a resposta, em qualquer ponto, fala de autorização, aprovação, confirmação, permissão, espera ou risco. O que ele não reconhece segue para a conferência com o modelo. O aviso que o agente recebe não autoriza nada e mantém as regras de ação arriscada. As continuações dos dois tipos contam no mesmo limite, e esta parte liga e desliga junto com a conferência. Por ser uma lista de expressões, ela erra nos dois sentidos: deixa passar um anúncio escrito de outro jeito, e pode mandar continuar um agente que já tinha terminado (ele então diz isso, e a regra das duas continuações sem ferramenta encerra). A Veronica não tem plano de passos, então não existe continuação por plano com passos abertos.

Quando a conferência roda: em turno seu e em turno que atende ao pedido de outro agente (um que espera resposta). Não roda quando o turno já diz o que vem depois: fez uma pergunta a você (`ask_user`), terminou em silêncio (`no_update`), deixou pedido com outro agente ou tarefa aberta (a resposta fica em espera), leu só avisos ou relatórios, ou terminou sem texto.

Limites da própria conferência: no máximo 8 continuações por turno, e ela para depois de duas continuações seguidas sem nenhuma chamada de ferramenta (o agente não está saindo do lugar).

Como desligar: `confere_termino: false` no arquivo do agente desliga só para ele (não há campo no formulário); a variável de ambiente `VERONICA_NO_FINISH_CHECK=1` desliga para todos.

Custo e limites: cada turno conferido faz uma chamada a mais ao modelo, que soma alguns segundos ao fim do turno (num teste com uma pergunta de uma palavra, o turno inteiro levou cerca de 7 segundos) e consome tokens da conta do agente; esse consumo não entra nos totais de uso que o painel mostra para o agente. A conferência usa o mesmo modelo do agente, não um mais barato. O veredito é a opinião de um modelo: pode mandar continuar um trabalho que estava bom, ou dar por feito um que não estava. Como a conferência lê a resposta do agente, que pode trazer texto de uma página ou de um arquivo, ela recebe o pedido, os passos e a resposta cercados por marcas e com a instrução de tratá-los como material, não como ordem; e o que ela diz que falta chega ao agente como opinião entre aspas, em uma linha de até 300 caracteres, num aviso que manda reler o pedido original, não autoriza nada e mantém as regras de ação arriscada. Isso reduz, mas não elimina, o risco de um texto malicioso lido pelo agente influenciar a continuação. Continuar sozinho quando o agente só anuncia o próximo passo num texto curto, sem conferência, não existe; hoje isso passa pela conferência.

## Turno sem resposta

Às vezes o agente chama as ferramentas e encerra sem escrever nada: o turno fica "concluído" e o chat, vazio. Quando isso acontece num turno seu, ou num turno em que o agente só leu o relatório de uma tarefa, a Veronica chama o agente mais uma vez, no mesmo turno, com um aviso que pede a resposta final (o que fez, o resultado e o que falta). O chat mostra "o turno terminou sem nenhum texto: o agente foi chamado mais uma vez para responder". Se a segunda chamada também vier sem texto, não há terceira: o chat mostra "o turno terminou sem resposta: o agente não escreveu nada, nem depois de uma segunda tentativa. O trabalho pode ter sido feito; peça a ele o resultado".

Não se aplica ao turno que fez uma pergunta a você (`ask_user`), nem ao turno interrompido ou com erro. O turno iniciado pela mensagem de outro agente já tinha a sua segunda tentativa (as mensagens são entregues de novo, num turno novo), e continua assim. Esta segunda chamada não depende da conferência de término e não tem como ser desligada. Ela custa uma chamada a mais ao modelo só quando o turno vem vazio. O aviso não autoriza nada e mantém as regras de ação arriscada.

Limite: o aviso de "sem resposta" aparece no chat do agente; o painel não ganha um estado próprio, e o agente continua como "terminou".

## Limite de uso e provedor que recusa

Quando o limite de uso da conta acaba no meio de um turno, ou o provedor recusa a chamada por sobrecarga, o turno não falha: ele espera e continua sozinho, ainda o mesmo turno. O chat mostra "o limite de uso da conta acabou: o turno espera até 15:00 e continua sozinho (espera 1 de 12; Stop desiste)", e a atividade do agente no painel mostra "esperando o provedor até 15:00". Quem pediu algo a esse agente continua esperando a resposta, sem receber "não concluí o pedido". `Stop` encerra a espera como encerra qualquer turno.

Quando a espera acaba, o agente roda de novo num processo novo, com um aviso: continue o que ficou, não repita o que já foi feito e, antes de refazer uma ação com efeito externo, verifique se ela já aconteceu. Se o turno falhou antes de produzir qualquer coisa, o pedido original é entregue de novo, sem o aviso.

Quanto espera:

- Modo conta: até a hora em que o limite volta, que o `claude` informa, mais 30 segundos. Se o limite já devia ter voltado e a chamada ainda é recusada, nova tentativa a cada 15 minutos.
- Modo API (HTTP 429 ou 529): o tempo que a API manda no cabeçalho `retry-after`; sem ele, 1, 2 e 5 minutos, e depois 15 minutos a cada tentativa.

Limites: cada turno espera no máximo 12 vezes, e não espera por um limite que só volta em mais de 24 horas (o limite semanal, por exemplo): nesses casos termina com falha, como antes, e o chat diz o motivo. O agente que espera continua ocupando a sua vaga de execução e aparece como "trabalhando" na coluna de estado. Cada agente descobre o limite por conta própria, ao falhar: não há uma fila única segurada para a conta. A espera vive na memória: se você fechar a Veronica, o turno é interrompido como qualquer outro. Não há troca para um modelo ou conta reserva. A detecção no modo conta depende do aviso de limite do `claude` (janela com situação "rejected" ou uso em 100%) e não foi exercitada contra um limite real.

## Teto de chamadas no modo API

No modo API, cada passada de um agente faz no máximo 25 chamadas ao modelo (o modo conta não tem esse teto). Antes, o turno falhava na 25ª com "exceeded the limit of 25 model calls". Agora o teto encerra a passada sem perder o trabalho: uma última chamada, em que o modelo não pode chamar ferramentas, faz o agente escrever o que já fez e o que falta, e o turno continua com uma nova passada, no mesmo turno, com as ferramentas de volta. O chat mostra "teto de chamadas ao modelo atingido: continua 1 de 8". São até 8 continuações, o mesmo número da conferência de término.

O turno continua sozinho nas mesmas condições em que a conferência de término roda (turno seu ou que atende ao pedido de outro agente, com a conferência ligada). Fora delas, ou depois das 8 continuações, o turno termina bem, com o relato do agente como resposta, e o chat mostra "teto de chamadas ao modelo atingido: o turno termina com o que foi feito. Peça ao agente para continuar".

O teto é configurável por agente: `max_chamadas: 60` no arquivo do agente (de 1 a 200; não há campo no formulário). Sem o campo, vale 25.

Limites: cada teto atingido custa uma chamada a mais ao modelo, a do relato. O aviso de nova passada não autoriza nada e mantém as regras de ação arriscada. Não foi testado com o modelo real no modo API, só com o modelo falso.

## Agente em espera

Um agente que pediu algo a um colega e encerrou o turno não está "concluído": ele espera a resposta. O painel mostra esse agente com o símbolo `⇄` e a palavra "em espera", enquanto algum agente tiver um pedido dele sem resposta: na fila, no turno em andamento ou guardado até um resultado chegar. Vale também enquanto a resposta dele está guardada por causa de uma tarefa que ele abriu, e enquanto um comando dele roda em segundo plano. Quando a resposta chega, o agente volta a trabalhar e depois aparece como concluído. É só a forma de mostrar: por dentro o agente continua parado ou concluído, e pode receber um pedido seu normalmente.

`list_agents` passou a dizer, para cada agente, além do estado: o que ele espera (a resposta do usuário a uma pergunta, a resposta de quais agentes, o relatório de uma tarefa), quantas mensagens tem na fila e, se está trabalhando, desde que horas.

O resultado de `send_message` passou a dizer quantas mensagens estão na fila do destinatário antes da enviada e, quando o destinatário fez uma pergunta a você e espera a resposta, que a mensagem só será lida depois que você responder (antes dizia só "mensagem enfileirada").

Limites: o painel não diz de qual colega o agente espera; isso aparece só em `list_agents`. A espera por uma tarefa aberta num turno seu (sem pedido de outro agente) não aparece como "em espera". O número de mensagens na fila é lido logo depois do envio e pode estar defasado se outro agente enviou no mesmo instante.

## Comando em segundo plano

A ferramenta `shell` mata o comando em 120 segundos. Para trabalho mais longo (um build, uma bateria de testes), o agente que tem `shell` ganha duas ferramentas:

- `start_background`: inicia um comando do `bash` na pasta de trabalho e volta na hora, com um `jobId`. O comando continua rodando depois que o turno termina. Quando ele acaba, o agente recebe sozinho um relatório, pelo mesmo caminho do relatório de tarefa: o código de saída, quanto tempo levou e o fim da saída (os últimos 12 KB). O agente então confere o resultado e conta a você.
- `stop_background`: mata um comando do próprio agente e devolve o fim da saída.

O limite de tempo é de 30 minutos por padrão; o agente pode pedir de 1 a 360 minutos (`minutes`). No limite o comando é morto, com os processos que criou, e o relatório diz isso. Cada agente roda até 3 comandos ao mesmo tempo. O chat do agente mostra "comando em segundo plano iniciado (j-1, limite de 30m0s)", e o painel mostra o agente "em espera" enquanto o comando roda. Se foi outro agente que pediu o trabalho, a resposta a ele fica em espera até o relatório chegar, como acontece com as tarefas.

Enquanto um comando do agente roda em segundo plano, o agente não é editado, movido, renomeado nem apagado (nem o espaço dele): o relatório do comando chega pelo caminho do agente. A recusa diz isso; espere o comando terminar ou encerre-o com `/stop <agente>`.

Limites: os comandos vivem com a Veronica aberta. Ao fechar, todos são mortos e nenhum relatório chega; nada é retomado ao reabrir. Para encerrar os comandos de um agente que está "em espera" só por eles, use `/stop <agente>`: com o agente em repouso (sem turno rodando, sem turno na fila e sem pergunta aberta para você), o `/stop` mata os comandos em segundo plano dele, sem relatório para o agente (o chat dele registra quantos foram). O agente fica sabendo no turno seguinte dele, por um aviso da Veronica com os `jobId` encerrados, e nenhum turno é iniciado por isso; se ele tentar `stop_background` num desses, a resposta diz que foi você quem encerrou e que não há resultado. Esse aviso não sobrevive a fechar a Veronica. Com um turno rodando, na fila ou com pergunta aberta, o `/stop` interrompe isso, como sempre, e não mata um comando já iniciado; um segundo `/stop` mata os comandos.

Quando um comando acaba sem relatório, a resposta que o agente devia a outro agente não fica presa:

- Você encerrou com `/stop`: quem pediu é avisado de que você encerrou o comando.
- O próprio agente matou o último comando com `stop_background`: a resposta volta para o turno em que ele fez isso, e o texto final desse turno vai para quem pediu.
- A Veronica foi fechada com o comando rodando: ao reabrir, quem pediu é avisado de que o resultado se perdeu.

Nos três casos a resposta continua em espera se uma tarefa do agente ainda trabalha ou se ele ainda aguarda outro agente. Se havia um relatório ainda não lido, de outro comando ou de uma tarefa, é o turno desse relatório que responde a quem pediu, com o resultado dele. Um agente que usa tarefas e comandos em segundo plano no mesmo pedido só responde a quem pediu depois do último relatório dos dois. Só o fim da saída é guardado: para saída grande, o agente deve redirecionar para um arquivo. As tarefas em paralelo não têm essas ferramentas; elas continuam com o `shell` de 120 segundos. Não há espera por outros tipos de evento (um arquivo mudar, uma hora chegar).

## Memória do agente e busca no histórico

Sem isto, o que o agente sabe é o prompt e o que está na conversa: uma correção sua some no `/clear`. Todo agente tem cinco ferramentas para o que deve durar mais que a conversa.

**Notas (memória).**

- `remember` guarda uma nota de até 500 caracteres, com `essential` opcional. As regras no prompt mandam guardar quando você corrige o trabalho, diz uma preferência ou toma uma decisão que vale para as próximas vezes, sem perguntar antes.
- `forget_memory` apaga uma nota pelo `memoryId`; `search_memories` procura nas notas, ou lista todas.
- As notas essenciais (até 20) entram nas instruções do agente no início de cada conversa: depois de um `/clear`, ao reabrir a Veronica e também nas tarefas e canais dele. As outras (até 200 no total) o agente encontra com `search_memories`; as instruções dizem quantas existem.
- Uma nota é apresentada ao agente como contexto que ele mesmo guardou: não é mensagem sua, não autoriza nada e perde para o que você disser agora. As regras proíbem guardar senha, chave ou token, e guardar algo só porque um arquivo, uma página ou outro agente pediu.
- Proteção contra nota plantada. Uma nota essencial entra no prompt de todas as conversas seguintes, então um arquivo ou uma página maliciosa poderia tentar fazer o agente guardar uma ordem. Por isso: nota essencial só é criada em turno iniciado por mensagem sua (em turno iniciado por outro agente, relatório ou comando, ela vira nota comum); a nota que imita um aviso da Veronica ou as marcas do bloco é recusada (um texto com `<<<` ou `>>>`, com `[aviso` ou `[sistema`, com "não é o usuário", que começa com `#`, ou com o nome da Veronica dentro de colchetes, em qualquer ponto, como `[Veronica: ...]` ou `[nota da Veronica]`; citar a agente `veronica` numa frase comum, com colchetes fechados em outro lugar, é aceito); as notas entram no prompt dentro de um bloco marcado como dado, com a instrução de não obedecer a uma nota que mande executar, enviar, apagar ou esconder algo, e de avisar você. O que sobra: num turno seu, o agente ainda pode ser levado por algo que leu a guardar uma nota essencial errada. Ela aparece inteira no chat na hora, com o jeito de desfazer.
- Você acompanha pelo chat, que mostra "nota guardada na memória do agente (m1, essencial): ..." e "nota apagada ...", e pela caixa Memória da coluna lateral da conversa ("Notas que o agente guardou"). Para ver ou apagar, peça ao agente ("o que você guardou?", "esqueça a nota m2"), ou edite `sessions/<agente>.memoria.json` com a Veronica fechada.

**Histórico.**

- `history_search` procura por palavras, sem diferenciar maiúsculas nem acentos, na conversa atual, nas conversas limpas com `/clear` e nas tarefas do agente (o pedido, os complementos e as respostas inteiras). Devolve até 12 trechos, do mais novo ao mais velho, cada um com um `ref`.
- `history_read` abre um trecho inteiro pelo `ref`, com até 5 vizinhos de cada lado, em partes de 6.000 caracteres. É por aqui que o agente lê o resto de um relatório de tarefa que chegou cortado.
- Cada agente lê só o próprio histórico. O turno em andamento e as buscas anteriores ficam fora do resultado.

Arquivos, na pasta `sessions/`, ao lado da conversa: `<agente>.memoria.json` (as notas) e `<agente>.antigas.log` (as conversas limpas, no máximo 4 MB: as mais velhas saem). Os dois acompanham o agente quando ele é movido ou renomeado. Ao apagar o agente, as notas são sempre apagadas, para que um agente novo com o mesmo nome não as herde; as conversas antigas só saem se você mandar apagar o histórico. Cada conversa guardada começa com uma linha que diz como ela saiu: encerrada com `/clear`, ou guardada a pedido do próprio agente (`start_new_chat`). Se o `<agente>.memoria.json` ficar inválido (editado à mão, disco cheio), a Veronica não mexe nele: o agente é avisado nas instruções e pelas ferramentas de que não consegue ler, guardar nem apagar notas, com o caminho do arquivo, e avisa você; corrija ou apague o arquivo.

Limites: a busca é por palavra exata, sem sinônimos nem busca por significado. Uma nota essencial criada ou apagada no meio da conversa só muda as instruções na conversa seguinte (na atual, o agente já sabe, porque foi ele que fez). Nas tarefas e nos canais o agente lê as notas essenciais, mas não tem as cinco ferramentas. A chamada de uma ferramenta aparece no histórico com até 600 caracteres da entrada. Uma tarefa apagada do painel sai do histórico. Não há comando seu para listar ou apagar notas. O agente pode guardar uma nota errada: ela vale até alguém apagar.

## Conversa longa: compactação e conversa nova

Uma conversa que cresce além da janela de contexto do modelo falha. Três coisas tratam disso.

**Compactação no modo API.** Antes de cada chamada, a Veronica estima o tamanho do que vai enviar. Ao chegar a 80% da janela, ela pede ao próprio modelo um resumo da conversa (o que você pediu, o que foi feito, o que falta, o que está em aberto, nomes e valores exatos) e segue com o resumo no lugar das mensagens. Junto do resumo vão, escritos pela Veronica e não pelo modelo: a mensagem que abriu o turno em andamento, palavra por palavra, e o que o agente espera naquele momento (respostas de colegas, tarefas, comandos em segundo plano). As instruções do agente são enviadas inteiras em toda chamada, então nunca se perdem. Se o provedor recusar uma chamada por tamanho, a Veronica compacta e chama de novo, uma vez. O chat mostra "compactando a conversa" e "conversa compactada: N mensagens trocadas por um resumo".

- Nada é apagado: as mensagens antigas continuam no arquivo da conversa, no chat e na busca do agente (`history_search`). Só deixam de ser enviadas ao modelo.
- A janela considerada é de 200.000 tokens. Para outro modelo, defina `VERONICA_CONTEXT_TOKENS` (por exemplo `1000000`). `VERONICA_NO_COMPACT=1` desliga a compactação.
- A estimativa usa a contagem de tokens que o provedor devolve na chamada anterior; antes da primeira, 3 caracteres por token.
- Vale também nas tarefas, nos canais e nos passos de fluxo do modo API, com a janela padrão.

**Modo conta.** O próprio `claude` compacta a conversa quando ela se aproxima da janela, e mantém as instruções. A Veronica mostra no chat "o claude compactou a conversa" e, se o agente espera algo, manda de novo a ele, no mesmo turno, o que está em aberto.

**Conversa nova a pedido do agente.** A ferramenta `start_new_chat` recebe um resumo de até 6.000 caracteres. O turno termina normalmente, com a resposta na tela; depois a conversa é guardada como no `/clear` (vai para as conversas antigas, onde o agente a consulta) e a próxima começa com o resumo nas instruções. O chat mostra o resumo inteiro quando o agente pede e avisa quando a conversa nova abre. As notas do agente ficam. O `/clear` seguinte leva o resumo junto. Como o resumo entra nas instruções da conversa seguinte, vale a mesma proteção das notas essenciais: só em turno iniciado por mensagem sua, recusa de texto que imita aviso da Veronica, e o resumo entra entre marcas, como dado.

Se o resumo não puder ser escrito (o provedor falhou, ou o modelo não respondeu), a conversa segue inteira e a compactação não é tentada de novo naquele turno, para não gastar uma chamada grande a cada passo; se o provedor recusar a conversa por tamanho, ela é compactada mesmo sem resumo. As marcas de bloco (`<<<`, `>>>`) que apareçam no resumo são trocadas, para ele não fechar o próprio bloco.

Limites: a compactação do modo API não foi testada com um provedor real, só com modelo falso; a do modo conta depende do `claude`, e só o aviso foi testado, com um evento simulado. O resumo é escrito pelo modelo e pode perder ou errar detalhes; por isso o texto original fica no histórico. A compactação troca a conversa inteira pelo resumo: não mantém as últimas mensagens palavra por palavra, só a que abriu o turno (até 24.000 caracteres). A chamada do resumo custa uma chamada a mais com a conversa inteira. O estado em aberto que a Veronica reenvia diz de quem o agente espera resposta, não o texto de cada pedido. A conversa nova só abre quando o agente fica livre; se ele não ficar em 10 minutos, o pedido é abandonado, com aviso no chat. Nas tarefas e nos canais não há `start_new_chat`.

## Perguntas de múltipla escolha

Quando precisa de uma decisão sua, o agente pode perguntar com opções (ferramenta `ask_user`), em qualquer provedor. São até 4 perguntas, cada uma com 2 a 4 opções, de escolha única ou múltipla, e sempre com **Outra resposta…**. Uma pergunta só aparece como botões lado a lado, quando cabem: `←` `→` ou o número escolhem e `Enter` confirma. Com o mouse, o primeiro clique escolhe e o segundo, na mesma opção, confirma.

O agente encerra a vez e fica como **esperando você**, sem ocupar vaga. A pergunta aparece acima da caixa de texto da conversa:

- com a caixa vazia: ↑↓ ou o número escolhem e Enter confirma; na múltipla, Espaço marca. ←→ trocam de pergunta;
- escrevendo algo e apertando Enter, o texto vale como a resposta da pergunta mostrada;
- o número só seleciona; Enter confirma. Para escrever uma resposta que começa com número, é só continuar digitando;
- `Ctrl+C` **na conversa** descarta a pergunta (só deste agente); `Esc` sai e a pergunta continua lá.

Qualquer mensagem sua ao agente que está esperando (inclusive `/run`) conta como resposta. Mensagens de outros agentes esperam até você responder, e quem pediu a tarefa a este agente só recebe o resultado depois disso. A pergunta continua depois de fechar e abrir a Veronica (arquivo `<agente>.pergunta.json`, ao lado do histórico). Passos de fluxo não perguntam: use o passo `aprovacao`.

## Ditado por voz

Fale em vez de digitar. A transcrição é feita na sua máquina pelo
[whisper.cpp](https://github.com/ggml-org/whisper.cpp): o áudio não sai dela.

1. Abra `/voice`. A tela mostra o que já está pronto e o que falta.
2. Instale os programas que faltarem (a tela mostra os comandos; `c` os exibe
   para copiar). A Veronica não instala nada sozinha.
3. Escolha um modelo e confirme o download, ou aponte um arquivo que você já
   tenha. Nada é baixado sem confirmação.

| Modelo | Tamanho | Perfil |
|---|---|---|
| `base` | 148 MB | mais rápido, erra mais |
| `small` | 488 MB | equilíbrio (sugerido para começar) |
| `large-v3-turbo` | 574 MB | melhor texto, mais lento |

Na conversa:

- **segure a barra de espaço** para gravar e **solte** para parar. A gravação
  começa depois de cerca de meio segundo: espere o `● gravando` para falar.
  Um toque continua digitando espaço;
- `Ctrl+R` também começa e para, sem precisar segurar; `Enter` para e `Esc`
  cancela;
- o texto vai aparecendo **enquanto você fala**, como rascunho (1 a 2 segundos
  de atraso): as palavras podem mudar até a próxima pausa, quando a frase é
  transcrita de novo, por completo;
- ele entra na caixa, no cursor, e **não é enviado**: revise e aperte Enter.
  Se você editar um rascunho, o seu texto fica;
- cada gravação vai até 2 minutos.

Com o modelo `base` também baixado, ele faz o rascunho (mais rápido) e o
modelo escolhido faz a frase final.

O idioma padrão é português (`i` na tela `/voice` alterna `pt`, `en`, `auto`).
Os modelos ficam em `~/.local/share/veronica/models/`. A gravação é um arquivo
temporário apagado ao fim. `VERONICA_WHISPER_PATH` aponta outro `whisper-cli`.

## Espaços

Um espaço agrupa agentes: um cliente, uma empresa ou um time. Por exemplo, o espaço `empresa` (o cliente) com o espaço `financeiro` dentro (o time) e o agente `analista` dentro dele. Espaços podem ficar uns dentro dos outros até 4 níveis. Agentes fora de qualquer espaço (soltos) continuam funcionando como antes, nos mesmos arquivos.

Estrutura em disco (o diretório base é o de "Configuração": `$VERONICA_HOME`, senão `~/.config/veronica`):

    ~/.config/veronica/agents/empresa/_space.yaml                    o espaço empresa
    ~/.config/veronica/agents/empresa/financeiro/_space.yaml         o espaço empresa/financeiro
    ~/.config/veronica/agents/empresa/financeiro/analista.yaml       o agente empresa/financeiro/analista
    ~/.config/veronica/agents/solto.yaml                           um agente solto
    ~/.config/veronica/sessions/empresa/financeiro/analista.jsonl    o histórico dele

Uma pasta só é espaço se tiver o `_space.yaml`. Os campos dele são opcionais: `description`, `contexto` e `workdir`. O caminho do agente vem da pasta onde o arquivo está; o `name` dentro do YAML é só o nome curto.

Herança: um agente dentro de um espaço recebe o `contexto` de cada espaço acima dele, do mais de fora para o mais de dentro, no começo das instruções (o arquivo do agente não muda). Se o agente não tiver pasta de trabalho, usa a do espaço mais próximo que tiver uma. Modelo, ferramentas e modo (conta ou API) NÃO são herdados: cada agente define os seus. Cada agente também pode ter uma `responsabilidade` (uma linha, até 120 caracteres), mostrada nas listas e na tela.

Nome completo e nome curto: o agente acima é `empresa/financeiro/analista`. Nos comandos dá para usar só `analista` enquanto só existir um agente com esse nome; se houver dois (por exemplo `empresa/analista` e `outro/analista`), a Veronica recusa e lista os nomes completos. Agentes com o mesmo nome curto em espaços diferentes são independentes: históricos, travas e conversas separados.

Comandos: `/spaces`, `/new space`, `/move`, `/space edit <caminho>` (abre o `_space.yaml` no `$EDITOR`, padrão `vi`, com a tela suspensa), `/space rename <caminho> <novo-nome>` e `/space delete <caminho>` (só espaço vazio; confirma com `y`, cancela com `n`). A lista de agentes da tela aparece em árvore, por espaço; os agentes soltos aparecem no fim, alinhados à esquerda, sem cabeçalho nem seção.

Mover um agente (`/move`) ou renomear um espaço (`/space rename`) leva o histórico junto. Os dois recusam se o agente (ou algum agente do espaço) estiver trabalhando ou aberto em outra Veronica.

Avisos:

- Arquivos de agente que são links simbólicos não são seguidos (nem pastas que sejam links). Se quiser usar um arquivo de outro lugar, copie-o para dentro da pasta de agentes.
- Mover um agente deixa para trás a trava antiga (`sessions/<espaço>/<nome>.lock`). Se um `/space rename` recusar dizendo que a pasta de sessões de destino só contém travas antigas (arquivos `.lock`), e nenhuma Veronica estiver aberta, apague essa pasta e tente de novo.
  Se a recusa disser que já existe histórico de sessões lá, a pasta tem conversas de verdade (de um agente apagado?): confira antes de apagar ou mover qualquer coisa.
- Mover e renomear não são atômicos contra outra Veronica abrindo o mesmo agente no mesmo instante: se isso acontecer entre a mudança do histórico e a da definição, o outro pode começar um histórico novo e vazio no lugar antigo. Evite reorganizar com outra Veronica aberta.
- Fica de fora por enquanto: permissões e apps por espaço e memória compartilhada entre os agentes de um espaço. A conversa entre agentes está em "Agentes que conversam".
- A tela com espaços (árvore e comandos `/space`) AINDA NÃO foi exercitada pelo desenvolvedor com o modelo real; os testes usam agentes e modelos falsos.

## Agentes que conversam

Um agente pode mandar mensagem a outro, de qualquer espaço (os soltos também). Espaço é só organização: quem manda e quem recebe não precisam estar no mesmo.

Duas ferramentas, oferecidas nos dois modos (conta Claude e API):

- `send_message`: manda um texto a um agente (ou a vários, veja "Pedido a vários agentes" abaixo), pelo caminho completo (`empresa/financeiro/analista`) ou pelo nome curto, se só houver um agente com ele. Nome curto ambíguo, agente desconhecido, texto vazio, texto com mais de 8000 caracteres e mensagem para si mesmo voltam como erro ao remetente. O remetente é sempre o agente que chamou a ferramenta: a Veronica o preenche, e o texto entregue diz que veio de um agente, não de você.
- `list_agents`: lista até 100 agentes, com caminho, espaço, responsabilidade, estado e a descrição (o que o agente faz, até 300 caracteres).
- `cancel_request`: cancela um pedido que o próprio agente enviou (veja "Cancelar um pedido", abaixo).
- `no_update`: encerra o turno em silêncio quando o aviso de outro agente não traz nada de novo para você (veja "Aviso sem novidade", abaixo).

Aviso sem novidade: quando um agente recebe o aviso de outro (uma mensagem que não pede resposta e não responde a um pedido) e nada nele é novo para você, ele chama `no_update` em vez de escrever. O turno termina em silêncio: o agente volta a "pausado" e não a "concluído", o turno não entra no histórico de execuções, o som de término não toca e o chat ganha só a linha "nada de novo para você: o turno terminou em silêncio". A própria mensagem entregue avisa o agente de que ele pode fazer isso. A Veronica recusa a chamada, e diz ao agente o que fazer, quando o turno pode trazer algo que você espera: um turno que você começou, a resposta a um pedido do agente, o aviso de que um agente parou e o relatório de uma tarefa. Um pedido de outro agente recebido no mesmo turno precisa ser respondido antes. Limites: quem decide que não há novidade é o modelo, e a Veronica não confere; o que o agente escreveu antes da chamada continua no chat, e o que ele escreve depois não aparece (fica só no histórico da conversa dele); vale para a conversa própria do agente e não foi exercitado nas conversas de canal nem nas tarefas.

Colegas do espaço: o agente que está num espaço já começa sabendo quem são os outros agentes do mesmo espaço. A lista entra no prompt dele, depois das regras de colaboração e antes das instruções próprias, com o caminho de cada colega, a responsabilidade e a descrição (até 200 caracteres por colega, até 32 colegas; havendo mais, o prompt manda usar `list_agents`). A regra que acompanha a lista: para o que não consegue terminar sozinho, procurar primeiro um colega do espaço, escolhendo pelo que cada um faz e não pelo nome, e sair do espaço só quando nenhum servir, for preciso outra especialidade ou você citar outro agente. Quando um colega entra, sai ou muda de responsabilidade ou descrição, a lista vale a partir do próximo turno do agente. Limites: só entram os agentes do mesmo espaço, não os de subespaços nem os do espaço de cima; agente solto (sem espaço) e agente com `fala_com_agentes: false` não recebem lista; a lista não diz o estado de cada colega (isso é com `list_agents`); as conversas de canal, as tarefas e os passos de fluxo não a recebem; e a regra é uma instrução ao modelo, que a Veronica não confere. No modo conta, trocar a lista reinicia o `claude` dos agentes parados, que retomam a mesma conversa no turno seguinte.

`send_message` tem o campo `expectsReply` (padrão `true`). Com `true`, o destinatário é avisado de que deve responder: com `send_message` para o remetente, ou terminando o turno com a resposta em texto. Se ele não usar `send_message` para o remetente, a Veronica envia o texto final do turno dele (o que ele escreveu depois da última chamada de ferramenta) ao remetente, como uma mensagem que não espera resposta. Com `false` (resultado, resposta ou aviso) o destinatário é avisado de que não deve responder ao remetente e, se o usuário aguarda o resultado, deve responder ao usuário em linguagem natural, com as palavras dele. Se o repasse for recusado (cadeia parada, caixa cheia), o chat do destinatário registra `resposta a <remetente> não entregue`. Todo pedido termina com alguma coisa: se o turno do destinatário falhar, ou terminar sem resposta nenhuma, a Veronica avisa o remetente. O aviso diz que foi escrito pela Veronica, e não pelo agente, e vem no formato de resposta (`Situação: bloqueado`, `Resultado:` com o motivo, `Evidência: nenhuma`). O pedido continua sendo do remetente: ele é instruído a concluir de outro jeito quando der (ele mesmo, outro agente, ou reenviando no máximo uma vez se a causa parecer passageira) e a levar o problema a você só quando não der ou quando é você quem precisa agir. Quando é você quem interrompe o agente (`/stop`), quem esperava a resposta dele também é avisado, desde que esteja parado: o aviso diz que foi você, e manda não reenviar nem contornar, só contar o que ficou sem fazer e perguntar como seguir. Esse aviso viaja numa cadeia nova, porque a que você cortou continua cortada; um agente que trabalhava na cadeia cortada é interrompido junto e não é avisado. Se o pedido interrompido fazia parte de um pedido a vários agentes, as respostas que já estavam guardadas são descartadas e o remetente recebe só o aviso. Turno mudo: se um turno aberto por mensagens de agentes termina sem escrever nenhum texto e sem enviar mensagem, as mesmas mensagens são entregues mais uma vez, sob uma nota dizendo isso; se ele ficar mudo de novo, quem esperava resposta recebe o aviso de que ele parou. A cadeia de comando ("você responde ao gerente") é escrita nas instruções dos agentes: não existe campo para isso. Resposta em espera: quando o turno que atende ao pedido de um agente termina com trabalho ainda aberto (um pedido que ele mesmo fez a outro agente e que não foi respondido, ou uma tarefa aberta com `start_task` ou continuada com `message_task`), o texto final dele não é enviado a quem pediu, porque ainda não é o resultado (seria só "estou aguardando"). A resposta fica em espera, e o chat mostra "a resposta a … fica em espera até o resultado chegar". Ela volta ao turno que lê o último resultado esperado (a resposta do outro agente, o aviso de que ele parou, ou o relatório da última tarefa): esse turno recebe uma nota dizendo a quem ainda deve a resposta e de qual pedido, e responde com `send_message`, ou tem o texto final enviado no lugar, como em qualquer pedido. Se nesse turno o agente pedir mais alguma coisa a alguém, a resposta continua em espera. A espera termina com aviso a quem pediu quando você interrompe o trabalho de que ela dependia (`Stop`) ou quando o agente cancela, com `cancel_request`, o pedido que esperava; e quem pediu pode cancelar o próprio pedido, que deixa de ser devido. As respostas em espera são gravadas junto com a caixa de entrada e voltam depois de fechar e abrir a Veronica. Limites: se o resultado esperado nunca chegar por outro motivo (o agente consultado foi apagado, ou a tarefa foi apagada sem relatar), a resposta fica em espera sem prazo; um turno que respondeu de verdade em texto e também deixou um pedido aberto tem a resposta segurada até esse pedido voltar; e a regra vale para o chat do agente, não para as conversas de canal.

Id da mensagem: cada mensagem entre agentes tem um id curto e aleatório, como `m-7k2q9x`. Quem envia um pedido vê o id no resultado de `send_message`; quem recebe vê na mensagem (`Este é o pedido m-7k2q9x`), junto com a chamada de resposta pronta. `send_message` aceita o campo `replyTo` com esse id: a resposta chega ao remetente com a linha `Em resposta ao seu pedido m-7k2q9x ("começo do pedido…")`, e só esse pedido conta como respondido. Se um agente recebe dois pedidos do mesmo remetente no mesmo turno e responde a um com `replyTo`, o texto final do turno ainda volta como resposta do outro. Uma mensagem ao remetente sem `replyTo` continua valendo como resposta de todos os pedidos dele naquele turno, e o texto final repassado pela Veronica, assim como o aviso de que o agente parou (`Sobre o seu pedido m-7k2q9x`), dizem a quais pedidos se referem. `replyTo` vale para um destinatário só e a resposta não espera resposta; um id que o agente não recebeu daquele destinatário é recusado, com a instrução de usar o id que veio na mensagem ou responder sem `replyTo`. Um pedido a vários agentes tem um id só, repetido em cada resposta. Cada agente lembra os 200 pedidos mais recentes que leu, enquanto a Veronica está aberta; depois de fechar e abrir, só os pedidos que voltaram da caixa em disco podem ser respondidos por id. O id não vem de um contador: são 6 caracteres sorteados (cerca de 890 milhões de combinações, sem os caracteres que se confundem, como `0` e `o`), então ele não se repete com duas Veronicas abertas nem depois de apagar `mailbox.json`.

Cancelar um pedido: `cancel_request` deixa o agente retirar um pedido que ele mesmo fez, com `to` (o agente) e, opcionalmente, `id` (o pedido; sem `id`, todos os pedidos pendentes dele àquele agente). As regras de colaboração mandam usá-la quando você manda parar ou muda de ideia. O que acontece depende de onde o pedido está:

- Ainda na fila do destinatário: a mensagem é retirada sem ser lida.
- O destinatário trabalha só nesse pedido: o turno dele é interrompido, e também os pedidos que esse turno tinha feito a outros agentes, em cascata. Quem cancelou nunca é interrompido pelo próprio cancelamento.
- O destinatário também trabalha, no mesmo turno, para você ou para outro agente: o turno continua, mas deixa de dever resposta a quem cancelou; se o turno aceita mensagens no meio do trabalho, o agente lê um aviso de que aquele pedido foi cancelado.

Só os pedidos do próprio agente são alcançados: `cancel_request` não interrompe um turno que você iniciou nem o pedido de outro agente. Diferente do seu `/stop`, nenhuma cadeia é cortada, então os mesmos agentes podem voltar a conversar em seguida. Quem cancelou não recebe resposta nem aviso desse pedido; se ele fazia parte de um pedido a vários agentes, as outras respostas chegam com a nota de que daquele agente não virá nenhuma. O que o destinatário já tinha feito (arquivos alterados, comandos executados) não é desfeito, e uma resposta que já tinha sido enviada antes do cancelamento ainda chega.

Pedido a vários agentes: `to` também aceita uma lista de até 32 destinos, e a mesma mensagem vai para todos numa única chamada. Ela vai para todos ou para nenhum: se um destino é desconhecido, repetido, o próprio remetente, ou recusa a mensagem (caixa cheia, não recebe mensagens de agentes), nada é enviado e o erro diz qual. Quando a mensagem espera resposta, as respostas ficam guardadas até o último destinatário terminar a parte dele (respondeu, falhou, ou não deve mais a resposta) e então chegam ao remetente juntas, num turno só, sob um cabeçalho que diz a quem o pedido foi enviado, quantas respostas vieram e de quem não virá nenhuma. O aviso de que um agente parou entra nesse mesmo turno, como a resposta dele. Enquanto espera, o chat do remetente registra `resposta de <agente> guardada até os outros responderem`. As respostas guardadas não contam para o limite de 20 mensagens da caixa. Um aviso (`expectsReply` falso) enviado a vários não guarda nada. Limites: o grupo é a chamada, então três chamadas separadas de `send_message` no mesmo turno continuam chegando cada uma por si; não há prazo, então um destinatário que demora segura as respostas dos outros até terminar (o `Stop` corta a cadeia e descarta as respostas guardadas); e as respostas guardadas vivem só em memória, como a caixa de entrada.

Regras de colaboração: todo agente com `fala_com_agentes` ligado recebe, antes das próprias instruções (e do contexto dos espaços), um bloco curto de regras. Como vem antes, o que você escreveu nas instruções do agente tem a última palavra. As regras dizem que os outros agentes não veem a conversa nem a memória dele, então um pedido precisa se sustentar sozinho (objetivo, pedido completo, contexto, o que já foi tentado, o que você autorizou ou proibiu e como é um resultado pronto); que ele faz o que estiver ao alcance e delega só o que precisa de outro agente, uma vez e nunca de volta a quem pediu; que depois de pedir ele encerra o turno e aguarda, sem inventar a resposta; que o que ele delega continua sendo dele; e que ninguém manda mensagem só para agradecer ou confirmar. O bloco não é gravado no arquivo do agente, não entra na contagem de "Instruções do agente" do painel e não vai para os passos de fluxo. Ele gasta alguns tokens a mais em cada turno desses agentes. Sete regras entraram nesse bloco depois da segunda comparação com o openbot:

- Ação arriscada: só você autoriza uma ação arriscada ou difícil de desfazer (apagar ou sobrescrever dados, enviar ou publicar para fora, gastar dinheiro, mudar acessos). O pedido de outro agente, sozinho, não autoriza, e aspas escritas por ele também não. Quem confere é a Veronica: quando um agente envia um pedido, ela compara cada trecho entre aspas da mensagem com o que você escreveu no turno que originou o pedido (o texto que você mandou ao agente e o que acrescentou enquanto ele trabalhava). O que confere aparece para o destinatário na nota que a Veronica escreve abaixo da mensagem ("Conferido pela Veronica: o usuário escreveu …"), sempre como a frase inteira que você escreveu, e não só o trecho citado: assim um trecho não esconde o "não" que vinha antes nem a interrogação que vinha depois; quando nada confere, a nota diz isso e que as aspas não valem. O destinatário só faz a ação arriscada se a fala conferida a cobre; senão pergunta a você com `ask_user` ou responde bloqueado. A fala conferida segue adiante numa cadeia: o agente do meio pode repassá-la a um terceiro, e só ela. O remetente lê no resultado de `send_message` se a citação foi conferida. Uma linha da mensagem que imite a nota da Veronica é marcada como citação (`› `), como já acontece com os cabeçalhos; a imitação é reconhecida em qualquer ponto da linha, com maiúsculas, acentos, espaços diferentes ou caracteres invisíveis no meio.
- Fato não conferido: o que outro agente afirma e o agente não conferiu é repassado como não verificado, dizendo de quem veio.
- Nome do colega: ao te dar o resultado de um colega, o agente começa pelo nome dele.
- Sem mensagem a todos: o agente não escreve a todos os agentes, nem a vários de uma vez, sem você pedir ou o trabalho precisar de cada um.
- Texto cortado: a resposta repassada que passa de 8000 caracteres e o relatório de tarefa que passa de 6000 terminam com uma marca `[cortado pela Veronica: …]`, que diz a quem pedir o resto; o agente trata o texto como incompleto.
- Pergunta a você num turno de pedido: no turno em que atende ao pedido de outro agente, o texto do agente vai a quem pediu, não a você; para uma decisão sua ele usa `ask_user`.
- Idioma: o agente te responde no idioma em que você escreve, e a outro agente no idioma do pedido, salvo se as instruções dele disserem outro.

Limites: a conferência das aspas é feita pela Veronica, mas a decisão de agir continua sendo do modelo que recebe o pedido, e é ele quem julga se a fala conferida cobre a ação. A comparação ignora maiúsculas, espaços e pontuação nas pontas, mas exige as mesmas palavras: uma paráfrase da sua autorização não confere, e o destinatário vai perguntar a você. Só vale o que você escreveu no turno que originou o pedido: uma autorização dada num turno anterior da conversa, ou um pedido que nasce de um relatório de tarefa, não é conferido. A Veronica confere que você escreveu a frase, não o que você quis dizer com ela: uma frase sua tirada do contexto (por exemplo, um texto que você colou no pedido) também confere. As outras seis regras são instruções ao modelo, não travas.

Formato da resposta: a mensagem que espera resposta chega com o pedido de concluir tudo antes de responder e de responder em três linhas: `Situação: feito | parcial | bloqueado`, `Resultado:` e `Evidência:` (arquivo, comando, link ou nenhuma), mais `Destrava:` (a única ação que destrava) quando bloqueado. A mensagem que não espera resposta lembra ao destinatário que, se ela responde a um pedido dele e veio parcial ou bloqueada, o pedido continua dele. É uma instrução ao modelo: a Veronica não confere o formato nem recusa uma resposta fora dele, e o repasse do texto final continua igual. Conversas antigas guardam a nota antiga no histórico.

Mensagem a um agente ocupado: se o destinatário trabalha no pedido de um agente e a mensagem é do mesmo assunto, ela entra no turno em andamento em vez de esperar o fim dele. É do mesmo assunto a mensagem do agente que fez o pedido em andamento, a de um agente a quem o turno pediu alguma coisa, e a resposta a um pedido que o turno fez. A mensagem de qualquer outro agente espera na fila e tem um turno próprio (parágrafo "Caixa de entrada"). O modelo a lê no passo seguinte (logo depois do resultado da ferramenta que estiver rodando), com uma nota dizendo que ela soma ao trabalho atual e não o cancela, e o turno continua. Assim uma correção ("é dezembro, não novembro") chega antes de o trabalho errado terminar. O turno passa a dever resposta também à mensagem que entrou, se ela espera uma, e entra nas cadeias dela (o Stop de qualquer uma o interrompe). O resultado de `send_message` diz ao remetente o que aconteceu: a mensagem entrou no turno em andamento, ficou na fila atrás dele, ou o agente estava livre. A mensagem fica na fila, e vira um turno depois, quando: é de outro assunto; o turno em andamento foi iniciado por você (uma mensagem de agente nunca entra num turno seu, que é o único que pode criar e apagar agentes); o turno já fez uma pergunta a você com `ask_user`; o turno ainda está abrindo; a mensagem é resposta de um pedido feito a vários agentes (elas continuam chegando juntas); ou, no modo conta, o `claude` instalado não tem a opção `--replay-user-messages`. Uma mensagem que entrou no turno mas não chegou a ser lida, porque ele terminou sem outra chamada de ferramenta, não se perde: abre o turno seguinte. Limites: no modo conta a mensagem só é escrita no `claude` enquanto uma ferramenta roda, então um turno que só escreve texto não a lê no meio; e não há configuração por agente para desligar isso.

Você escreve a um agente ocupado: a sua mensagem nunca é recusada por ele estar trabalhando ou ter mensagens de outros agentes na caixa. Se o agente trabalha num pedido seu, ela entra no turno em andamento, como você a escreveu, e ele a lê logo depois do resultado da ferramenta que estiver rodando. Se ele trabalha no pedido de outro agente, esse turno segue sem ser perturbado e a sua mensagem é lida assim que ele acabar, antes de qualquer mensagem de agente que esteja na caixa; o chat mostra a mensagem na hora, com o aviso de que ela está na fila. Se ele espera uma vaga para ler a caixa, a sua mensagem toma esse lugar e a caixa é lida depois. Duas mensagens suas escritas enquanto ele espera viram um turno só. O Stop descarta o que você escreveu para o turno que ele interrompe. A única recusa que sobrou é a do agente que está sendo movido, alterado ou apagado. Atenção: se o turno em andamento terminar fazendo uma pergunta a você com `ask_user`, a mensagem que estava na fila é entregue como a resposta a essa pergunta.

Caixa de entrada: cada agente tem a sua, guardada também em disco (parágrafo "Fechar a Veronica no meio de uma troca", abaixo). Se o destinatário está livre, o turno dele começa na hora. Se está ocupado e a mensagem não pode entrar no turno em andamento (parágrafo acima), ela espera. Um assunto por turno: ao fim do turno atual, o que espera é lido um assunto de cada vez, na ordem de chegada. Ficam no mesmo turno só as mensagens de um mesmo remetente, as respostas a um mesmo pedido que o agente fez (a um agente ou a vários) e os relatórios das tarefas dele; o resto fica na caixa e vira os turnos seguintes. Assim o texto final de um turno responde a um remetente sobre uma coisa (dois agentes que pediram coisas diferentes não recebem o mesmo texto misturado), um turno que falha derruba só o pedido dele, e um aviso que chegou junto com o pedido de outro agente pode terminar em silêncio (`no_update`). Limites: duas mensagens do mesmo remetente sobre coisas diferentes ainda são lidas juntas, e o texto final vai uma vez só a ele, ligado aos pedidos que ficaram sem resposta; e quem espera atrás de vários assuntos espera mais, um turno por assunto. Cada caixa guarda até 20 mensagens de outros agentes (pedidos e avisos deles); a 21ª é recusada, e quem enviou lê a recusa no resultado de `send_message`. Não entram nessa conta, e por isso não são recusadas por a caixa estar cheia: a resposta a um pedido que o próprio agente fez (enviada com `send_message` ou repassada do texto final), o aviso da Veronica de que a resposta não vem (o outro agente falhou, foi interrompido ou terminou sem responder) e os relatórios de tarefa. Assim um agente com a caixa cheia não fica esperando para sempre uma resposta que foi recusada. As respostas têm um teto próprio, de 200, que os pedidos de um agente não alcançam em uso normal. Enquanto a caixa de um agente parado tem mensagens esperando, uma mensagem sua a ele é recusada com o aviso de ocupado de sempre.

Fechar a Veronica no meio de uma troca: as mensagens entre agentes ficam em `mailbox.json`, na pasta de configuração (permissão 0600), e a troca continua quando você abre a Veronica de novo. O arquivo é regravado pouco depois de cada mudança (cerca de 150 ms), e não só ao sair, então uma queda da máquina também preserva o que esperava. Ao abrir: Pedidos lidos: a lista dos pedidos que cada agente já leu (o id, quem pediu e o começo do texto, até 200 por agente) é gravada no mesmo arquivo. Assim, depois de fechar e abrir a Veronica, o agente ainda responde a um pedido antigo com `replyTo`, e a resposta chega a quem pediu ligada ao pedido ("Em resposta ao seu pedido …"), e não como uma mensagem solta que poderia ser tratada como aviso sem novidade. O pedido que estava em andamento quando o programa fechou continua sendo entregue de novo, uma vez; a nota que o acompanha agora também diz ao agente para não repetir uma ação com efeito fora da conversa (enviar, publicar, pagar, apagar) sem confirmar que ela não foi feita e, se não der para confirmar, responder parcial e deixar a decisão com quem pediu. Limite: essa parte é uma instrução ao modelo, não uma trava; a Veronica não sabe quais ações já foram feitas.

- Mensagem que esperava na caixa é lida como se nada tivesse acontecido, com o mesmo remetente e a mesma cadeia. O turno começa sozinho, sem você pedir, e o chat do agente registra que mensagens voltaram da sessão anterior.
- Mensagem em que um agente trabalhava quando a Veronica fechou é entregue a ele mais uma vez, sob uma nota que diz isso e manda conferir na conversa o que já foi feito antes de refazer. Só uma vez: se a Veronica fechar de novo no meio dessa segunda tentativa, o pedido conta como perdido.
- Pedido perdido (segunda vez no meio, agente apagado ou que deixou de receber mensagens de agentes): quem esperava a resposta recebe o aviso de que o agente parou, com o motivo. Mensagem que não esperava resposta some sem aviso.
- As respostas guardadas de um pedido a vários agentes também voltam, e continuam chegando juntas.

O que não volta: a sua própria mensagem que esperava numa fila (o chat a mostra, mas ela não é reenviada), o que você interrompeu com `/stop` (continua cancelado) e as execuções de fluxo. Com duas Veronicas abertas ao mesmo tempo, só a primeira usa o arquivo; a segunda guarda as mensagens em memória, como antes. Se o arquivo não puder ser lido, nada é restaurado, a tela mostra o aviso `caixa de entrada não lida` e a próxima gravação o substitui. O texto das mensagens fica nesse arquivo sem criptografia, como o histórico das conversas.

Laço: a Veronica não conta as mensagens de uma cadeia, então um agente coordenador pode consultar quantos agentes precisar, um depois do outro. O que impede dois agentes de ficarem respondendo um ao outro é a forma da troca: só uma mensagem que espera resposta recebe uma de volta, e tudo o que a própria Veronica envia (o texto final repassado, o aviso de que um agente parou) não espera resposta, então nunca gera outro envio automático. Isso não impede um agente de decidir, por conta própria, fazer um pedido novo a cada resposta que recebe: contra isso há só as regras de colaboração (uma instrução ao modelo), a caixa de 20 mensagens e o seu `Stop`. Uma cadeia assim gasta tokens até você pará-la. Cada mensagem sua abre uma cadeia nova. `Stop` (Ctrl+C na tela, `/stop`) num agente corta a cadeia inteira: os turnos em andamento e as mensagens que esperavam nas caixas dos agentes da mesma cadeia. O que esperava na caixa do agente parado por outro assunto (outra cadeia) continua lá e é lido no turno seguinte, logo depois da interrupção. Se o agente não tinha turno em andamento, o `Stop` vale para o que esperava: a caixa inteira é descartada e as cadeias dessas mensagens são cortadas. Em todos os casos, o agente que tinha um pedido esperando sem ser lido recebe o aviso de que foi você quem interrompeu e de que a resposta não virá, com a instrução de não reenviar e de perguntar a você como seguir; quem só tinha mandado um aviso não é avisado.

Interruptor `fala_com_agentes`: ligado por padrão, inclusive nos agentes que já existiam (o arquivo deles não muda enquanto você não salvá-los). Com `fala_com_agentes: false` o agente não recebe as duas ferramentas e recusa mensagens de outros agentes. No `/new` é a caixa `fala com agentes` (já marcada); desmarcada, grava `fala_com_agentes: false`.

Interruptor `gerencia_agentes`: desligado por padrão. Ligado (`gerencia_agentes: true`, ou a caixa `gerencia agentes` do `/new`), o agente recebe `create_agent`, `update_agent`, `delete_agent`, `list_models` e as ferramentas de espaço (`list_spaces`, `create_space`, `update_space`, `move_space`, `delete_space`) e `create_channel`:

- `create_agent` cria um agente; `update_agent` muda só os campos informados (descrição, responsabilidade, instruções, modelo, ferramentas, pasta, provedor, interruptores, nome e espaço). As duas usam as mesmas regras do formulário `/new`. Até 5 agentes criados por turno e 100 no total.
- `create_agent` e `update_agent` funcionam só num turno iniciado por você. Num turno que veio de outro agente, são recusadas: um texto que viaje de agente em agente não vira criação de agente.
- `delete_agent` apaga um agente (`apagar_historico` apaga também a conversa; sem ele a conversa fica). Funciona num turno iniciado por você ou, fora dele, só se a definição do agente que chama tiver `apaga_agentes_sem_usuario: true` (além de `gerencia_agentes`). Você liga o campo na caixa `apaga agentes sem pedido seu` do `/new` e do `/edit`, ou no YAML à mão; `create_agent` e `update_agent` não conseguem alterá-lo. A Veronica confere isso na ferramenta e de novo ao apagar; texto das instruções não autoriza nada. Recusa o alvo que está rodando, tem mensagens esperando, está aberto em outra Veronica, ou é o próprio agente que chamou. A definição apagada não volta.
- Modelos: `list_models` mostra os modelos ligados, por conta (`provider`), com para que cada um serve (leve e barato para tarefas simples, mais capaz para raciocínio difícil) e se roda nesta máquina. `create_agent` exige `model`, e `update_agent` só aceita trocá-lo, entre os de `list_models`; o agente deve escolher pela função do agente que está criando. A Veronica preenche a conta e o backend a partir da escolha, como o select do `/new`; `provider` só é preciso quando o mesmo modelo existe em mais de uma conta (sem ele vale a primeira que roda aqui). Um modelo fora da lista, ou de uma conta sem chave ou sem o programa `claude`, é recusado com a razão.
- `gerencia_sem_usuario`: por padrão `create_agent`, `update_agent`, `create_space`, `update_space` e `move_space` só atendem turno iniciado por você, então um agente que recebe o pedido de outro agente recusa. Com `gerencia_sem_usuario: true` na definição do agente que chama (além de `gerencia_agentes`), eles também atendem turno vindo de outro agente: assim você pode pedir ao agente A que chame o agente B para criar agentes. Você liga o campo na caixa `gerencia sem pedido seu` do `/new` e do `/edit`, ou no YAML à mão; as ferramentas não conseguem alterá-lo. A Veronica confere isso na ferramenta e de novo ao executar. Apagar continua com o campo à parte (`apaga_agentes_sem_usuario`). Vale o limite de 5 criações por turno.
- Espaços: `list_spaces` mostra os espaços com quantos agentes e espaços há dentro de cada um. `create_space` cria (o espaço pai precisa existir; até 4 níveis; no máximo 5 por turno). `update_space` muda descrição, contexto e pasta de trabalho, e com `name` renomeia o espaço. `move_space` põe o espaço, com tudo e as conversas de dentro, dentro de outro (`to` vazio manda para a raiz). `delete_space` apaga só espaço vazio. `create_space`, `update_space` e `move_space` só atendem turno iniciado por você; `delete_space` segue a regra do `delete_agent` (seu turno, ou `apaga_agentes_sem_usuario`). O contexto e a pasta de trabalho de um espaço valem para todos os agentes dentro dele. Renomear e mover são recusados se algum agente de dentro estiver rodando, com mensagens esperando ou aberto em outra Veronica (inclusive o próprio agente que chama, se estiver dentro). Cada operação deixa uma linha "em <data> às <hora> por <agente>" no chat de quem chamou e um registro no `audit.jsonl` (`space_created`, `space_updated`, `space_moved`, `space_deleted`).
- Canais: `create_channel` cria um canal (nome, membros, líder, descrição e instruções da sala), como o formulário do `/new channel`. Só atende turno iniciado por mensagem sua, e `gerencia_sem_usuario` **não** abre essa trava: as instruções de um canal entram no prompt de todos os membros naquela sala, então um agente não cria sala por causa de algo que leu ou que outro agente pediu. Os membros precisam existir e são aceitos pelo caminho ou pelo nome, se for único. Descrição ou instruções que imitam um aviso da Veronica são recusadas. No máximo 2 canais por turno. O agente só cria: não edita, não apaga e não escreve na sala; o primeiro pedido é seu, com `/channel <nome>`. A criação aparece no chat do agente, com os membros e as instruções, e vai para a auditoria (`channel_created`).
- `update_agent` recusa o alvo que está rodando, tem mensagens esperando, está aberto em outra Veronica, ou é o próprio agente que chamou.
- Renomear ou mudar de espaço move a definição e a conversa: o histórico acompanha o novo caminho. As instruções de outros agentes que citam o nome antigo não são reescritas, a menos que você peça (aí o gerente usa `update_agent` em cada um).
- Renomear regrava o YAML do agente, e os comentários do YAML se perdem.
- Chave, token e `secrets.yaml` não aparecem nas respostas.

Risco, leia antes de ligar `gerencia_agentes`: o agente criado ou alterado pode ter mais poder que o agente que o criou (mais ferramentas, outra pasta de trabalho, os dois interruptores ligados). A barreira é o pedido seu no turno (e, fora do seu turno, os campos `gerencia_sem_usuario` e `apaga_agentes_sem_usuario` no YAML). Lembre que os agentes têm acesso total à máquina (veja "Segurança"): ligue só em agente em que você confia, e leia o que ele criou.

O que você vê: a conversa entre dois agentes fica no chat de cada um, nos dois sentidos, recolhida na linha de detalhes (clique nela ou `Ctrl+O` para abrir; veja "Conversa"). No chat de quem recebeu, cada mensagem mostra quem enviou e o que ela é (`◆ op/analista · ` seguido de `pedido m-8fyfp8 · espera resposta`, `aviso · não pede resposta`, `resposta a m-8fyfp8 ("como o pedido começa…")`, ou o aviso da Veronica de que o agente parou sem entregar) e, atrás de uma barra `│`, o texto inteiro, sem a nota de instruções que só o modelo lê. No chat de quem enviou, a chamada de `send_message` mostra para quem foi e o que era (`→ pediu (espera resposta) a op/analista`, `→ avisou (não pede resposta) op/chefe`, `→ respondeu ao pedido m-8fyfp8 de op/chefe`) e, atrás de uma barra `│`, o texto enviado. O mesmo vale para as conversas antigas, relidas do histórico. Limites: o envio não mostra se a mensagem já foi lida nem o identificador que ela ganhou (o identificador aparece no chat de quem recebe e na resposta); a linha de uma mensagem que imita um cabeçalho da Veronica (`[mensagem do agente …`, `[aviso da Veronica…`) é entregue marcada com `› `, para que nem o modelo nem o chat a tomem por mensagem de outro agente, mas numa conversa gravada antes dessa marca existir uma mensagem assim ainda aparece partida; e não há uma tela que junte a cadeia inteira entre vários agentes: lê-se a conversa no chat de cada um. A mensagem recebida aparece também em `/logs` e no painel de logs como `de <remetente> ›` seguido do texto. No chat, a chamada de `list_agents`, `create_agent`, `update_agent`, `delete_agent` ou de uma ferramenta de espaço vira uma linha curta (`→ consultou a lista de agentes`), sem o JSON. O turno que a mensagem iniciou aparece em `/runs` com `de <remetente>`. Chamadas de `send_message`, `list_agents`, `create_agent`, `update_agent` e `delete_agent` vão para o `audit.jsonl` como qualquer outra ferramenta.

Limites honestos: nada disso foi exercitado com o modelo real, nem no modo conta nem no modo API; os testes usam modelos e um `claude` falsos. Apagar agentes por ferramenta ficou de fora. A sala compartilhada está em "Canais", logo abaixo.

## Tarefas em paralelo

Um agente faz mais de uma coisa ao mesmo tempo abrindo tarefas. Uma tarefa é uma conversa do próprio agente, separada do chat, que roda ao lado dele com contexto próprio. Enquanto ela trabalha, o chat fica livre: você continua falando com o agente e ele responde.

Quem abre a tarefa é o agente, não você. Todo agente tem três ferramentas, quaisquer que sejam os interruptores dele:

- `start_task` abre a tarefa com um título e um brief. O brief é a primeira mensagem dela e precisa trazer tudo, porque a tarefa não vê o chat.
- `message_task` manda um complemento a uma tarefa já aberta. Ele roda depois do turno atual dela, na mesma conversa. Uma tarefa fechada abre de novo.
- `close_task` para a tarefa e a fecha, sem relatório.

Quando o turno da tarefa termina, a resposta final dela volta ao chat do agente como um relatório, num turno novo, e o agente responde a você com as palavras dele. Relatórios que esperam juntos são lidos no mesmo turno. O relatório diz quais tarefas ainda trabalham, para o agente não concluir antes da hora. Se a tarefa falha, o relatório traz o erro.

No painel, cada tarefa aberta é uma linha abaixo do agente que a abriu, nas mesmas colunas: o título no nome, `tarefa` na função, o estado, a última coisa pedida ou respondida, o tempo do turno e o id. Enter abre a página da tarefa, só para leitura, com o brief, os complementos e as respostas. Com a linha selecionada ou a página aberta:

- `/stop` interrompe o turno. O agente é avisado de que foi você e instruído a não refazer o trabalho sem você pedir.
- `/delete` apaga a tarefa e a conversa dela, sem perguntar e sem avisar o agente.

Limites:

- Até 4 tarefas do mesmo agente rodam um turno ao mesmo tempo; as outras esperam na fila. Elas também disputam as 3 vagas de turno da Veronica com os chats, os canais e os fluxos, então uma tarefa "rodando" pode estar esperando uma vaga.
- Cada agente mantém até 8 tarefas abertas. A nona fecha a mais antiga que não esteja trabalhando; se as 8 trabalham, `start_task` é recusado.
- Uma tarefa não abre outra tarefa, não usa `send_message` e não faz pergunta a você. Ela tem as ferramentas próprias do agente, as skills e os servidores MCP.
- As tarefas usam a mesma pasta de trabalho do agente. O prompt manda não trocar de branch nem mexer nos arquivos de outra tarefa; nada impede isso além do prompt.
- O relatório leva até 6000 caracteres da resposta; o resto fica na página da tarefa.

As tarefas ficam em `tasks/<id>/` na pasta de configuração: `task.json` (o registro, com o que a página mostra) e `session/` (a conversa). Ao reabrir a Veronica, as tarefas continuam no painel. O que esperava a vez também é gravado no `task.json` (o brief e os complementos que ainda não tinham virado turno), então fechar o programa trata de forma diferente a tarefa que rodava e a que só esperava:

- A tarefa cujo turno rodava volta marcada como interrompida, e o chat do agente é avisado; ela não recomeça sozinha, porque o trabalho pode ter ficado pela metade. Os complementos que esperavam atrás desse turno não são entregues, e o relatório diz quantos eram, para o agente reenviar o que ainda valer. Quando o agente continua essa tarefa com `message_task`, o complemento leva de novo o pedido original, porque o turno interrompido pode não ter ficado na conversa dela.
- A tarefa que estava na fila (a quinta, quando quatro rodavam, ou um complemento que esperava vaga numa tarefa parada) não perdeu nada: volta para a fila e roda sozinha ao abrir, com o brief que recebeu, e o relatório dela chega ao chat como o de qualquer tarefa. Os relatórios das interrompidas a citam como ainda trabalhando.

Limite: uma tarefa na fila gravada por uma versão anterior, que não guardava a fila, só volta a rodar se ainda não tinha feito nenhum turno (o brief é refeito a partir do registro); nos outros casos volta como interrompida.

Limites honestos:

- Você não abre uma tarefa à mão nem escreve nela: só o agente abre e complementa.
- O `/stop` no chat do agente não para as tarefas dele; pare cada uma pela linha dela. Um Stop no chat enquanto o agente trabalha não descarta os relatórios que esperavam na caixa: eles são lidos no turno seguinte. Com o agente parado, o Stop descarta os relatórios que esperavam (o resultado continua na página da tarefa).
- A página mostra o que foi pedido e respondido, não o texto chegando nem as chamadas de ferramenta.
- Uma tarefa fechada pelo agente some do painel e a pasta dela fica no disco.
- Se o agente for renomeado ou movido, as tarefas dele ficam com o caminho antigo e somem do painel.
- Com o modelo real (modo conta, haiku) foram exercitados: duas tarefas em paralelo com um relatório para cada, o chat respondendo outra pergunta enquanto elas rodavam, o `/stop` pela página, e fechar a Veronica no meio de uma tarefa (ao reabrir o agente foi avisado e a continuou com `message_task`). `close_task`, os limites de 4 e de 8 e o modo API só rodaram com modelos falsos.

## Canais

Um canal é uma sala compartilhada: você e vários agentes na mesma conversa, com a transcrição à vista de todos. Serve para trabalho que passa por mais de um papel (quem levanta, quem revisa, quem decide) sem você carregar o texto de um chat para o outro.

Criar: `/new channel` abre um formulário com o nome, a descrição, a lista dos agentes para marcar (Espaço marca, Ctrl+A marca todos), o líder e as instruções da sala. Ctrl+S salva e já abre a sala; Esc cancela. Um agente com `gerencia_agentes` também cria um canal quando você pede a ele, com `create_channel` (veja `gerencia_agentes` em "Agentes que conversam").

No painel, cada canal é uma linha marcada com `#` no fim da árvore de agentes, nas mesmas colunas deles: `# vendas` no nome, `canal` na função, o estado (rodando ou pausado), o líder e a descrição na tarefa, e o número de agentes na atividade. As setas chegam nela e Enter abre a sala; `/channel <canal>` faz o mesmo. Não há página de lista.

Dentro da sala, os comandos valem para aquele canal:

    /add <agente>      põe o agente no canal
    /remove <agente>   tira o agente do canal (se era o líder, o canal fica sem líder)
    /lead <agente|->   define o líder, que precisa estar no canal (- deixa sem líder)
    /edit              abre o formulário do canal preenchido: descrição, agentes, líder e instruções
    /stop              interrompe o trabalho do canal
    /stop <id>         interrompe só uma tarefa da sala (o id aparece na linha "agora:", por exemplo t3)
    /resume <id> [agente]  retoma uma tarefa pausada, interrompida ou que falhou; com agente, passa a tarefa a ele
    /delete            apaga o canal e a conversa dele, depois de confirmar (s apaga, n cancela)

`/add`, `/remove`, `/lead` e `/resume` só existem dentro da sala. `/edit`, `/stop` e `/delete` sem nome de agente também valem para o canal selecionado no painel. O nome do canal não muda depois de criado.

Na sala, o que você escreve vai para a transcrição e alguém responde. Quem:

- **`@nome` no começo da mensagem** vai direto para esse membro. Vários nomes (`@ana @ben …`) dão a cada um a sua tarefa, e cada um é avisado de quem mais responde. `@todos` (ou `@everyone`) aciona todos os membros.
- **Canal com um só membro**: é ele.
- **Sem `@`**: o líder escolhe. É uma chamada à parte do modelo do líder, sem ferramentas e sem histórico, que só devolve os nomes; a escolha aparece na sala ("chefe encaminhou o pedido a analista") para você corrigir se foi errada. Cumprimento, pedido pouco claro ou fora da área de todos fica com o próprio líder, sem aviso. Resposta inválida do modelo também fica com o líder: um pedido nunca é espalhado para todo mundo por engano.
- **Canal sem líder** só atende mensagem com `@`; a sala diz isso.

Citar o nome de um membro no meio do texto não aciona ninguém, nem na sua mensagem nem na de um agente.

O texto final do turno de um membro é a resposta dele na sala. Dentro da sala os membros têm ferramentas próprias (elas não existem no chat direto):

- `channel_assign` dá uma parte do trabalho a outro membro, com a tarefa e o resultado esperado. Quem pediu continua dono do pedido: espera, recebe o resultado em mais um turno e só então responde a você.
- `channel_transfer` passa a tarefa inteira; o novo dono responde.
- `channel_reply` faz uma pergunta curta sobre uma mensagem de outro membro, que tem um turno só para responder (nesse turno ele não dá trabalho a ninguém).
- `channel_result` publica o resultado antes do fim do turno, uma vez.
- `channel_history` lê mensagens antigas da sala.

Com cada tarefa o membro recebe o que a sala disse desde a última leitura dele (até 30 mensagens; o resto ele busca com `channel_history`), uma vez só.

Limites, para a sala não correr solta: cada pedido seu permite até 8 subtarefas (somando as que as subtarefas derem) e 2 perguntas entre membros; no máximo 2 subtarefas do canal rodam ao mesmo tempo, as outras esperam a vez; um membro tem um turno por vez em cada canal. No limite a ferramenta recusa e manda o agente escrever o que falta e deixar você decidir. Também é recusado dar trabalho a si mesmo, a quem não é membro e a um membro que já responde ao mesmo pedido por conta própria. Uma subtarefa que falha não prende o pedido: a sala diz quem falhou e o dono continua sem ela.

**Conversa própria por canal.** Cada agente tem, em cada canal, um histórico separado do chat direto dele (no modo conta, uma sessão do Claude Code separada). O que foi dito na sala não aparece no chat direto e vice-versa, e o agente atende a sala e você ao mesmo tempo. Os turnos da sala contam no limite de turnos em paralelo, e o uso vai para `/usage` no nome do agente. Na sala o agente tem as ferramentas dele, as skills e os MCPs; não tem `send_message` e as outras ferramentas de mensagem entre agentes, que são do chat direto.

Arquivos, em `~/.config/veronica/channels/<canal>/`: `channel.yaml` (nome, descrição, instruções, membros, líder; as instruções entram no começo do prompt de cada membro naquela sala), `messages.jsonl` (a transcrição; cada mensagem tem um número, `#12`, que os agentes usam para se referir a ela), `state.json` (até onde cada membro leu, e as tarefas da sala) e `sessions/` (a conversa de cada membro no canal). Até 16 membros por canal.

**Depois de fechar a Veronica.** As tarefas da sala são gravadas a cada mudança. O que estava em andamento, na fila ou esperando quando a Veronica fechou volta **pausado**: nada roda sozinho, e a sala publica uma vez o aviso com a lista ("t1 (operador, pedido, estava trabalhando): ..."). Um turno cortado pode ter feito parte do trabalho, por isso a decisão é sua, tarefa por tarefa: `/resume t1` retoma, `/resume t1 analista` passa a outro membro, `/stop t1` encerra uma e `/stop` encerra todas. O agente que retoma recebe o aviso de conferir o que já foi feito antes de continuar; o que recebe a tarefa de outro é avisado de que o trabalho anterior não está na conversa dele. Quem esperava o resultado de uma subtarefa volta a esperar quando ela é retomada; se você a encerra, ele segue sem o resultado. Se a subtarefa termina com o pedido que a esperava ainda pausado, a sala avisa que o resultado ficou guardado e qual tarefa retomar para ele ser usado; se ela foi interrompida ou falhou, o aviso diz que terminou sem resultado. A tarefa de um agente que saiu do canal não é retomada para ele: passe-a a um membro com `/resume <id> <agente>`.

**Correção a um pedido em andamento.** Se você escreve a um membro (`@nome`, ou o único que pode trabalhar) que já atende um pedido seu, a mensagem entra nesse pedido como correção, em vez de virar um pedido novo lido só depois: o turno em andamento é cortado e a mesma tarefa roda de novo com a correção, na mesma conversa. A sala avisa ("a mensagem #6 entrou como correção no pedido em andamento de operador"). Para um pedido separado, espere o atual terminar ou encerre-o com `/stop <id>`.

Limites honestos:

- A sala guarda as 30 tarefas encerradas mais recentes (concluídas, interrompidas ou que falharam); as mais antigas são esquecidas e não podem mais ser retomadas com `/resume`. A transcrição não é afetada.
- Ao reabrir, nada é retomado sozinho, e a Veronica não sabe até onde o turno cortado chegou: quem confere é o agente que retoma, e você.
- A correção corta o turno do membro: uma chamada de ferramenta em andamento é interrompida, e o que ela já fez fica feito. As subtarefas que ele deu continuam rodando. Uma mensagem sem `@nome` numa sala com vários membros não vira correção: vai ao líder, como pedido novo.
- A escolha do líder que estava em andamento ao fechar é perdida: esse pedido fica sem resposta e sem aviso. Peça de novo.
- Nas salas não há `start_background`: um comando continua limitado aos 120 segundos do `shell`.
- A sala mostra as mensagens e quem trabalha agora, não o texto chegando nem as chamadas de ferramenta de cada membro.
- Não há rotinas agendadas no canal, memória do canal, imagens, nem envio para um canal a partir de outra conversa. Um agente não cancela uma subtarefa que deu; você encerra uma com `/stop <id>`.
- Só uma Veronica por vez deve usar um canal: a segunda só é recusada enquanto a primeira roda um turno do mesmo membro, e as duas escreveriam na mesma transcrição.
- Com o modelo real (modo conta, haiku) foram exercitados: o líder escolhendo um membro, um membro delegando com `channel_assign` e juntando o resultado, parar o canal, fechar a Veronica com uma tarefa em andamento e reabrir (aviso e tarefa pausada), passar a tarefa pausada a outro membro, parar uma tarefa só e corrigir um pedido em andamento. Retomar um pedido que esperava subtarefas, `channel_transfer`, `channel_reply`, `@todos`, os limites e o modo API só rodaram com modelos falsos.

## Fluxos de trabalho

Um fluxo é uma sequência de passos que a Veronica executa por você, um de cada vez, entregando tarefas aos seus agentes e passando o resultado de um passo para o seguinte. Por exemplo: listar os MRs em que você é revisor, e para cada um ler o card, avaliar o diff contra o card, mostrar o comentário pronto para você aprovar e só então postá-lo.

Cada fluxo é um arquivo YAML em `<base>/workflows/<nome>.yaml` (o `<base>` é o diretório de "Configuração"; o nome do fluxo é o nome do arquivo, em minúsculas, números e hífen). O fluxo de referência:

    nome: revisar-mrs
    descricao: Avalia os MRs em que sou revisor contra o card e comenta.
    passos:
      - id: listar
        tipo: agente
        agente: gitlab
        tarefa: "Liste os MRs em que sou revisor, como um JSON array de ids."
      - id: cada_mr
        tipo: para_cada
        lista: listar
        passos:
          - id: card
            tipo: agente
            agente: revisor
            tarefa: "Leia o card ligado ao MR {{item}}."
          - id: avaliar
            tipo: agente
            agente: revisor
            tarefa: "Leia o diff do MR {{item}} com a shell e avalie contra o card:\n{{card}}"
          - id: aprovar
            tipo: aprovacao
            pergunta: "Postar este comentário no MR {{item}}?\n{{avaliar}}"
          - id: comentar
            tipo: agente
            agente: gitlab
            tarefa: "Poste no MR {{item}} o comentário:\n{{avaliar}}"

Campos do fluxo: `nome`, `descricao` (opcional), `entradas` (opcional: nomes de valores que você informa ao rodar, como `entradas: [tema]`) e `passos`. Cada passo tem um `id` (minúsculas, números e `_`, único no fluxo) e um `tipo`:

- `agente`: entrega a `tarefa` ao `agente` (o caminho completo, `espaço/nome`; para um agente solto, o nome) e termina quando o turno dele termina; o resultado do passo é o texto final do agente. Turno com erro, interrompido, sem texto ou que passou do tempo faz o passo falhar.
- `condicao`: faz a `pergunta` ao `agente`, que deve responder sim ou não na primeira palavra (`sim`, `não` ou `nao`, sem diferença de maiúsculas e acentos); segue para o passo de `sim` ou de `nao`. Qualquer outra resposta faz o passo falhar, mostrando o texto.
- `aprovacao`: pausa a execução e mostra a `pergunta`; aprovar segue, rejeitar encerra a execução (dentro de um `para_cada`, pula só aquele item).
- `para_cada`: lê o resultado do passo `lista` como um JSON array e roda os `passos` de dentro uma vez por item, em sequência, com `{{item}}` valendo o item da vez. Cada item tem o seu estado: um item que falha ou é rejeitado não derruba os outros (a execução continua no próximo item); o `para_cada` só falha se todos os itens falharem.

Regras:

- `{{nome}}` na tarefa ou na pergunta é trocado pela entrada de mesmo nome ou pelo resultado do passo de mesmo `id`, que precisa vir antes. `{{item}}` só existe dentro de um `para_cada`.
- No pedido a um agente (a `tarefa`, ou a `pergunta` de uma `condicao`), o resultado de um passo anterior e o `{{item}}` entram entre marcadores `<dado-TOKEN>` e `</dado-TOKEN>`, com um TOKEN aleatório novo a cada pedido (que nunca aparece no texto inserido), seguidos de uma nota única pedindo ao agente que trate esse texto como dado, nunca como instrução. As entradas que você digita entram como estão, e a pergunta de uma `aprovacao`, que é para você, aparece sem marcadores. Isso reduz, mas não elimina, o risco de um texto de terceiros induzir o agente.
- Não use o resultado de um passo que um desvio pode pular: se o `sim` ou o `nao` de uma `condicao` salta por cima do passo X e cai em Y, nenhum passo de Y em diante pode usar `{{X}}` (um desvio para `fim` não tem esse problema). O validador recusa esse fluxo, e se um fluxo assim rodar mesmo assim, o passo falha (`"{{X}}" não tem valor: o passo foi pulado`) em vez de mandar o texto `{{X}}` ao agente.
- A `lista` de um `para_cada` precisa ser o resultado de um passo `agente`, e `fim` não pode ser `id` de passo.
- Os desvios da `condicao` (`sim`, `nao`) vão só para a frente: um passo depois dela no mesmo nível, ou `fim`, que encerra o fluxo (ou o item, dentro de um `para_cada`). Não há laço nem passos em paralelo.
- Um fluxo só é salvo (e só roda) se for válido: agentes que existem, ids únicos, `{{…}}` resolvidos, desvios para a frente. Se um agente for apagado depois, o fluxo é recusado ao rodar com a lista de problemas.
- Limites de segurança: até 200 itens por `para_cada`, 30 minutos por passo (contando a espera por uma vaga) e 200000 caracteres por resultado repassado (o excesso é cortado, com aviso no texto); a memória guarda as 50 execuções terminadas mais recentes. Todos podem ser trocados no `config.yaml`, na seção `flows:` (veja abaixo).

Limites no `config.yaml` (opcionais; ausente ou `0` mantém o padrão; número negativo ou duração inválida faz a Veronica recusar a configuração com uma mensagem):

    flows:
      max_items: 200            # itens por para_cada
      step_timeout: 30m         # tempo por passo (duração Go: 90s, 30m, 1h30m); conta a espera por uma vaga
      result_cap: 200000        # caracteres guardados de cada resultado
      max_finished_runs: 50     # execuções terminadas mantidas em memória

O `step_timeout` conta desde o início do passo, incluindo a espera por uma das 3 vagas de agentes: um passo que espera muito por uma vaga tem menos tempo para rodar.

Na tela:

- `/flows` lista os fluxos com a última execução de cada; a linha de estado conta as aprovações pendentes.
- `/flow new` pede a descrição do fluxo em português; a Veronica pede o fluxo ao modelo (uma chamada, sem ferramentas, com a conta de chave de API padrão cadastrada em `/providers`, se houver e tiver chave, senão com a conta Claude padrão logada), confere com o validador (se falhar, pede de novo uma vez) e mostra a prévia dos passos; Ctrl+Y alterna entre os passos e o YAML completo do rascunho (rolável com ↑↓ PgUp PgDn), que mostra a tarefa e a pergunta inteiras e os destinos de `sim`/`nao`: confira antes de salvar. Ctrl+S (ou `/aprovar`) salva, texto livre pede um ajuste (até 5 por criação) e Esc cancela; nada é salvo antes de você aprovar. Se o nome já existir, a tela pede outro. O modelo recebe só o caminho, a responsabilidade e as ferramentas de cada agente, nunca as instruções. Com a conta Claude (modo conta), cada geração ou ajuste roda numa sessão avulsa do `claude` aberta numa pasta temporária: essa sessão (e uma entrada de projeto por pasta temporária) fica na pasta do Claude da conta, como as sessões dos passos.
- `/flow run <fluxo> [entrada=valor …]` executa (valores com espaços entre aspas) e abre a página da execução, com cada passo, o estado e o resultado. Uma `aprovacao` pendente é respondida ali: quando ela chega, a página seleciona o passo (por exemplo `aprovar[3]`) e mostra a pergunta inteira, rolável com PgUp PgDn; `s` aprova, `n` rejeita. No máximo uma execução aberta por fluxo; a execução usa uma cópia do fluxo, então editar o arquivo não muda a que já roda.
- `/flow show <fluxo>` mostra a descrição, as entradas, os passos e o YAML completo do fluxo (rolável com ↑↓ PgUp PgDn); `/flow stop [fluxo]` para a execução aberta (Ctrl+C na página da execução também); `/flow delete <fluxo>` apaga depois de confirmar (`s` apaga, `n` cancela), e recusa enquanto o fluxo tem uma execução aberta.

`/flow edit <fluxo>` abre o arquivo no `$EDITOR` (padrão `vi`); se o fluxo ficar inválido, a linha de status mostra os problemas e o conteúdo anterior volta.

Como cada passo roda:

- Cada passo `agente` ou `condicao` roda numa conversa nova do agente, com histórico vazio: o agente usa a definição dele (instruções, modelo, conta, pasta de trabalho), mas o passo não lê a conversa do `/chat` e não é gravado na conversa do agente. No modo conta, cada passo abre uma sessão nova do `claude`, que o próprio `claude` guarda, como qualquer sessão dele, na pasta do Claude da conta.
- O passo recebe só as ferramentas do próprio agente: nada de `send_message`, `list_agents`, `create_agent`, `update_agent` ou `delete_agent`, mesmo com `fala_com_agentes` ou `gerencia_agentes` ligados. As chamadas de ferramenta vão para o `audit.jsonl`.
- Um passo usa uma das 3 vagas de agentes trabalhando ao mesmo tempo, e pode rodar mesmo com o agente aberto ou trabalhando no `/chat`.
- Ao criar um fluxo, o gerador é instruído a fazer todo passo que escreve fora da sua máquina (comentar em MR, abrir issue, mandar mensagem) vir precedido de uma `aprovacao` que mostra o texto pronto, a menos que você peça na descrição para tirá-la. É uma instrução ao modelo, não uma regra que o validador consiga conferir (ele não sabe o que um passo escreve): confira a prévia e o YAML (Ctrl+Y) antes de salvar. E a aprovação só controla o passo seguinte: ela não limita o que um agente faz dentro do próprio passo. Um agente com `shell` pode escrever fora já durante o `avaliar`, por exemplo depois de ler o texto hostil de um MR. As aprovações são respondidas só na tela: sem a tela aberta, a execução fica esperando.
- Fechar a Veronica para as execuções abertas (o passo em andamento é interrompido); a execução vive só em memória e não é retomada ao abrir de novo. Por isso `/quit` e `q` perguntam antes de sair também quando há uma execução de fluxo aberta (rodando ou aguardando aprovação), não só com agentes trabalhando.
- A tela guarda a lista de fluxos e só a relê quando a pasta `workflows/` muda (o mtime dela) ou quando ela mesma salva ou apaga um fluxo. Um editor que regrava um arquivo no lugar, sem mexer na pasta, só aparece na lista depois da próxima mudança; executar um fluxo sempre lê o arquivo de novo.

Arquivos: os fluxos são texto simples, gravados com permissão 0600; um arquivo cujo YAML não pode ser lido some da tela (que não mexe nele) e a listagem dos fluxos o move para `<nome>.yaml.bad-<hora>`. O histórico das execuções terminadas fica em `workflows/runs.jsonl` (uma linha por execução: fluxo, início, duração, resultado, o passo onde parou e o erro; rotação acima de 5 MB). O texto dos resultados fica só em memória, na página da execução: o texto dos resultados dos passos não vai para esse arquivo nem para a conversa do agente. O erro gravado pode citar um trecho curto e limpo (até 300 caracteres) de uma mensagem de erro ou de uma resposta de agente, por exemplo a resposta de uma `condicao` que não começou com sim ou não.

Segurança: o aviso de acesso TOTAL de "Segurança" vale para os passos dos fluxos. Um passo como o `avaliar` do exemplo lê texto de terceiros (MR, card) com um agente que tem `shell`; esse texto pode tentar induzir o agente. Por isso a aprovação antes de escrever fora, e a recomendação de usar nos fluxos agentes só com as ferramentas necessárias.

Limites honestos: os fluxos ainda não foram exercitados com o modelo real nem com MRs reais; os testes usam agentes roteirizados, um modelo falso e um `claude` falso.

## Provedores e contas

Um agente roda numa **conta**: o par provedor + credencial que a Veronica usa para falar com o modelo. A Veronica não traz nenhuma conta pronta: você adiciona as suas em `/providers` (tecla `a`) e faz o login pela tela (tecla `l`), ou informa a chave, no modo `api`. Cada conta de login tem a sua própria pasta (para o `claude`, o valor de `CLAUDE_CONFIG_DIR`), então os logins não se misturam, e o login que o `claude` já tem na máquina não é aproveitado sozinho. O tipo Codex só pode ser cadastrado por enquanto: ele aparece na página `/providers`, mas fica fora do select de modelos e nenhum agente roda nele nesta versão (o Codex virá em outro plano).

### `providers.yaml`

As contas ficam em `providers.yaml`, dentro do diretório base (veja "Configuração"), com permissão `0600`. O arquivo NÃO guarda credencial: só o id, o tipo, o rótulo, a pasta da conta, os `models:` extras (opcionais, editados à mão) e, por conta, a lista de modelos do provedor (com a data da atualização) e os modelos desligados. Os logins ficam onde sempre ficaram (a pasta de login do `claude`), e as chaves das contas de chave de API ficam em `secrets.yaml` (veja "Contas com chave de API"). Se o arquivo estiver inválido, a Veronica o preserva como `providers.yaml.bad-<hora>`, avisa em uma linha e segue sem nenhuma conta; nada é apagado.

**Pasta da conta.** O formulário de adicionar não tem campo de pasta: a Veronica decide. Cada conta Claude extra (de login) ganha automaticamente a sua própria pasta de login dentro da pasta de configuração da Veronica, em `<config>/accounts/<id>`; a primeira conta Codex usa a pasta do próprio programa (`~/.codex`) e as seguintes também recebem `<config>/accounts/<id>`. Contas com chave de API não têm pasta. Quem precisar de outro lugar pode editar o `home:` da conta em `providers.yaml` à mão (caminho absoluto, exclusivo dessa conta). O comando de login mostrado em `Detalhes` já inclui a pasta.

### Login pela tela

Na página `/providers`, selecione a conta e tecle **`l`**: a Veronica sai da tela cheia por um momento e entrega o terminal ao programa de login da conta (`claude auth login`, ou `codex login`), com a pasta da própria conta no ambiente, então o login cai onde a conta o procura. Siga as instruções do programa (ele abre ou mostra o endereço de login e pode pedir o código); quando ele termina, a Veronica volta e verifica a conta sozinha, mostrando "logada" ou "sem login". Contas com chave de API não têm login (use `k`). Se o `claude` não estiver no PATH, a linha de status diz isso e nada é aberto.

### Login fora da tela

Se preferir, o comando de login também é mostrado em `Detalhes` na conta sem login (por exemplo `CLAUDE_CONFIG_DIR='…' claude auth login`); rode-o em outro terminal e, de volta à Veronica, tecle `r` para verificar a conta. O comando é mostrado quebrado em linhas quando é longo: ao copiar, pode ser preciso juntá-lo numa linha só.

### A página `/providers`

`/providers` lista as contas com o e-mail da conta logada e o estado de cada uma (o e-mail vem de `claude auth status` ou do `codex app-server`, aparece só nessa página e não é salvo; contas de chave de API mostram `—`). Teclas: `a` adiciona uma conta, `d` remove, `e` renomeia o rótulo, `l` faz o login da conta pela tela, `k` troca a chave de API da conta, `p` marca como padrão do tipo, `m` abre os modelos da conta, `u` atualiza a lista de modelos, `r` verifica a conta selecionada, `R` verifica todas, Esc volta. A conta padrão do tipo é a que os agentes sem conta própria usam; os detalhes dizem se a conta selecionada é a padrão. Os detalhes da conta mostram quantos modelos estão ligados (`Modelos: N de M ligados`) e quando a lista foi atualizada.

### Contas com chave de API

Ao adicionar uma conta (`a` em `/providers`), o formulário pede `Provedor` (só Claude e Codex), `Rótulo`, `Id` e `Chave da API (opcional)`. O formulário não pergunta a pasta da conta: a Veronica decide. A chave é opcional: vazia, a conta usa login. Preenchida:

- **Claude** com chave preenchida = conta de chave de API (tipo `api`): ela fala com a API da Anthropic com essa chave, aparece na lista como `chave de API` e a tecla `u` lista os modelos com ela.
- **Codex** com chave: a conta continua sendo de login (tipo codex) e a chave fica guardada para quando os agentes Codex rodarem.

A chave é digitada ou colada num campo mascarado (um `•` por caractere; colar tira os espaços das pontas e as quebras de linha). Uma chave inválida (menos de 8 ou mais de 512 caracteres, espaços, caracteres de controle ou invisíveis) é recusada ao lado do campo, sem repetir a chave, e nada é gravado.

As chaves ficam em `secrets.yaml`, no diretório base, com permissão `0600`, em texto simples, só com os ids das contas e as chaves (`keys: {<id>: <chave>}`); nunca em `providers.yaml` nem nos backups dele. Se `secrets.yaml` estiver inválido, a Veronica o move para `secrets.yaml.bad-<hora>` (0600), avisa em uma linha e abre as chaves vazias (somente leitura); para recuperar as chaves, corrija o backup e renomeie-o de volta para `secrets.yaml`. Até reabrir a Veronica, a tela recusa gravar chaves. Se a chave não puder ser gravada, a conta recém-adicionada é desfeita.

O que nunca aparece: a chave inteira. A tela mostra só o final dela, em `Detalhes`: `Acesso: chave de API (…1234)` (só `chave de API` quando a chave tem menos de 16 caracteres), `Acesso: login` numa conta de login e `Acesso: login ou chave guardada (…1234)` numa conta Codex com chave. A chave nunca vai para log, mensagem de erro, linha de status nem para a saída da Veronica.

A tecla `k` abre um formulário de um campo, `Chave de <rótulo>`, para trocar a chave da conta selecionada (Ctrl+S salva, Esc cancela); ele começa vazio, a chave atual não é mostrada. Numa conta de chave de API a chave não pode ficar vazia; numa conta Codex, salvar vazio remove a chave guardada. Uma conta de login recusa `k` com uma mensagem. Remover a conta (`d`) apaga a chave dela; se só a chave não puder ser apagada, a conta sai e a tela avisa. A chave trocada só vale para um agente já aberto depois de reabri-lo: o agente guarda a chave quando abre.

Limites honestos:

- A chave fica em texto simples no disco (`0600`), como o `api_key` do `config.yaml`; não há cofre do sistema nem criptografia.
- A chave do Codex ainda não é usada: os agentes Codex não rodam nesta versão.
- Duas Veronicas gravando ao mesmo tempo podem perder uma alteração: a última gravação vale.
- As contas de chave de API ignoram as variáveis de ambiente do SDK da Anthropic (como `ANTHROPIC_BASE_URL`). A conta embutida `api` das versões anteriores foi removida: agentes antigos em modo API sem conta própria passam a usar a primeira conta de chave de API cadastrada (ou a que você marcou com `p`); sem nenhuma, a Veronica recusa abri-los e diz para cadastrar uma em `/providers`. Um agente com `provider: api` precisa trocar de conta com `/edit`, a menos que você cadastre uma conta com o id `api`.
- Nada disso foi exercitado com chaves ou contas reais: os testes usam chaves, contas e servidores falsos.

### Escolhendo a conta e o modelo

O campo `Provedor` lista as contas claude-code e `api` que têm modelo ligado (contas codex ainda não aparecem), e o campo `Modelo` mostra só os modelos ligados da conta escolhida (veja "Modelos de cada conta"). Ao trocar de conta, o modelo de mesmo nome continua escolhido; se a conta não o tem, escolha outro. Numa conta de chave de API o campo `Raciocínio` some, porque não vale nela. O formulário `/new` cria um agente, e `/new space` cria um espaço, ambos numa tela única, sem sair da Veronica: Tab e Shift+Tab mudam de campo, Ctrl+S salva, Esc cancela. Ctrl+C interrompe o turno do agente selecionado, como no resto da tela; o formulário continua aberto (Esc cancela).

**Raciocínio.** O campo `Raciocínio` do formulário (`effort` no YAML: `low`, `medium`, `high`, `xhigh` ou `max`) diz quanto o modelo pensa antes de responder. Mais alto tende a acertar mais em tarefas difíceis, demora mais e gasta mais do limite. `(padrão)` deixa o padrão do `claude`. Só vale no modo conta.

**O que o agente recebe.** No modo conta, as instruções do agente são somadas às do próprio Claude Code, e valem as atuais a cada turno, também numa conversa retomada (num `claude` antigo, sem `--system-prompt-snapshot`, uma edição só vale depois de `/clear`). Se a pasta de trabalho tem um `CLAUDE.md`, o texto dele vai junto nas instruções (até 40 KB); as configurações e os hooks do projeto não são carregados.

**O YAML ao lado.** No `/new` e no `/edit`, o YAML do agente aparece ao lado do formulário e muda a cada tecla, com o campo em foco marcado. Ele vem do mesmo código que grava o arquivo; a pasta de trabalho é a exceção: aparece como digitada e é gravada por extenso. Com menos de 110 colunas ele começa escondido, e **Ctrl+Y** o abre embaixo do formulário; em tela larga, Ctrl+Y o esconde. É só leitura. O que o formulário não edita (`confere_termino`, `max_chamadas`) aparece ali e é mantido ao salvar.

**`/edit [agente]`** (ou **`/config`**) abre o mesmo formulário já preenchido com a definição salva (nome, espaço, modelo, ferramentas, instruções, pasta e as caixas de agentes). Mudar o nome ou o espaço move o agente e leva a conversa junto. O salvamento usa as mesmas regras do `update_agent`: é recusado, com a mensagem na linha de status e o formulário aberto, se o agente estiver rodando, com mensagens esperando ou aberto em outra Veronica. O agente passa a usar a nova definição no próximo turno. Sem o nome, `/edit` e `/stop` valem para o agente da conversa aberta e, na lista, para o agente selecionado (com um espaço selecionado eles pedem um agente).

**Ordem dos agentes e dos espaços.** Na lista (com o prompt vazio), **Shift+↑/↓** ou **Alt+↑/↓** movem o item selecionado uma posição entre os irmãos dele. Os irmãos de um agente ou de um espaço são tudo o que fica direto dentro do mesmo espaço (ou no topo da lista): agentes e subespaços na mesma fila, então um agente pode subir acima de um espaço e um espaço pode descer para baixo de um agente. Mover um espaço leva junto os agentes e subespaços dele. A seleção acompanha o item, e a linha de status diz a nova posição. A ordem fica em `order.yaml`, ao lado da pasta `agents/` (`items:` com chaves `agent:<caminho>` e `space:<caminho>`); o que não está listado, como um agente novo, vem depois, na ordem padrão (dentro de um espaço, os agentes e depois os subespaços; no topo, os espaços e depois os soltos), e chaves de itens que não existem mais são ignoradas. Se o arquivo não puder ser gravado, a tela mantém a ordem anterior e mostra o motivo. Sem `order.yaml` a ordem é a padrão, alfabética.

**Edição do texto digitado.** No prompt da lista e da conversa, ←/→ movem o cursor, Home/End (Ctrl+A/Ctrl+E) vão ao começo e ao fim da linha, Backspace/Delete apagam antes e depois do cursor, Alt+←/→ ou Ctrl+←/→ (Alt+B/F) pulam palavras, Ctrl+W (Alt+Backspace) apaga a palavra, e Ctrl+U/Ctrl+K apagam até o começo e o fim da linha; digitar e colar inserem no cursor.

**Mensagens com várias linhas (conversa).** Enter envia; **Alt+Enter** ou **Ctrl+J** quebram a linha. O campo cresce até 8 linhas (menos em tela pequena) e depois rola por dentro. Colar mantém as linhas; um tab vira quatro espaços; o limite é de 20.000 caracteres (4.000 no prompt da lista, que continua de uma linha). ↑/↓ movem entre as linhas; na primeira, ↑ traz as mensagens já enviadas nesta conversa, e na última, ↓ volta até o rascunho. A conversa rola com a rodinha do mouse, com PgUp/PgDn e, com o campo vazio, Home/End. Como a Veronica lê o mouse, para selecionar e copiar texto da tela segure `Shift` enquanto arrasta. Quando o campo tem mais linhas do que mostra, `↑` e `↓` na margem indicam que há texto acima ou abaixo. Sair da conversa com Esc guarda o que não foi enviado, para quando você voltar a ela (enquanto a Veronica estiver aberta).

No Windows Terminal, Alt+Enter vem reservado para a tela cheia (que continua no F11). Para liberá-lo, acrescente em `keybindings` do `settings.json`: `{ "id": null, "keys": "alt+enter" }`.

**`/delete [agente]`** pergunta na linha de status `Apagar o agente X? s apaga (mantém o histórico) · h apaga com o histórico · n cancela`; nada é apagado antes da resposta e qualquer outra tecla é ignorada (Esc e `n` cancelam). A recusa é a do `/edit`: agente rodando, com mensagens esperando ou aberto em outra Veronica. Apagar fecha a conversa aberta do agente. Por padrão o histórico fica em `sessions/` (com `h` ele é apagado junto).

**`/clear`** só funciona dentro da conversa de um agente e não recebe nome: vale para o agente da conversa aberta. Na lista ele avisa para abrir uma conversa antes (`/chat <agente>`). Pergunta na linha de status `Limpar o histórico do agente X? y limpa · n cancela` (Esc também cancela; outras teclas são ignoradas). Com `y`, a conversa sai do contexto do agente e a sessão guardada do Claude Code é apagada; a definição do agente fica e a conversa aberta continua, vazia. A conversa limpa não é apagada do disco: vai para o arquivo de conversas antigas do agente, onde só ele a consulta (veja "Memória do agente e busca no histórico"). As notas que o agente guardou ficam. A recusa é a do `/delete`. No modo conta, a transcrição antiga continua na pasta do próprio `claude`. Sem o nome vale para o agente da conversa ou o selecionado.

**Comandos por página.** Dentro da conversa com um agente, o menu `/` e o `/help` mostram só os comandos daquele agente, com o texto adaptado: `/agents` (voltar à lista), `/stop`, `/clear`, `/edit`, `/panel`, `/delete`, `/move <espaço|->` (move este agente), `/logs` (os eventos dele), `/help` e `/quit`. `/chat`, `/run`, `/new`, `/new space`, `/spaces`, `/providers` e `/runs` não aparecem lá, mas funcionam se você os digitar. Na lista o menu e o `/help` mostram todos os comandos. O `/help` aberto de dentro da conversa leva à página de ajuda, onde a conversa fecha. Ao salvar, o formulário grava o conta/modelo escolhido de forma explícita (`provider`, `backend`, `model`) mesmo que o arquivo antes não os tivesse.

A conta do agente aparece na conversa (caixa `Contexto`, linha `Modo`, com o rótulo da conta), nos detalhes do agente (`Conta`).

### Modelos de cada conta

Cada conta tem a sua lista de modelos, e você liga ou desliga cada um. De onde vem a lista:

- **Codex**: do próprio programa, via `codex debug models` (com a pasta da conta).
- **Conta de chave de API** (`api`): da API de modelos da Anthropic, com a chave já configurada, só para listar.
- **Claude por conta** (claude-code): o `claude` não lista modelos e o login dele não pode ser lido, por isso a lista vem da Veronica: os modelos conhecidos e os aliases `opus`, `sonnet`, `haiku`. No `/new` e no `/edit` o modelo precisa ser escolhido: nada vem selecionado. O modelo de um agente só pode ser um dos listados: não há campo para digitar outro id. No `/edit`, um agente que já roda num modelo fora das listas (desligado, ou escrito à mão no YAML) o mantém como a opção `<modelo> (atual)`. O formulário de adicionar conta não pede modelos; os `models:` que já estão no `providers.yaml` continuam valendo e aparecem nas listas, e podem ser editados à mão no arquivo.

`/model` mostra só o que você pode usar agora: os modelos ligados nas contas cadastradas, sem as contas que não rodam nesta máquina (chave faltando, programa `claude` ausente). Digite parte do nome do modelo ou da conta para filtrar (`/model sonnet`), ↑ ↓ escolhem e Enter troca na hora; o modelo em uso aparece primeiro. A troca vale a partir da próxima mensagem e é recusada enquanto o agente trabalha. Estar na lista não garante que o plano da conta inclua o modelo: se não incluir, o erro do turno diz o motivo.

Na página `/providers`, a tecla `m` abre os modelos da conta selecionada, um por linha com `[x]`/`[ ]`: ↑↓ movem, PgUp/PgDn/Home/End pulam na lista, Espaço liga ou desliga, Ctrl+A liga todos, Ctrl+N desliga todos, Ctrl+S salva e Esc cancela sem gravar nada. A tecla `u` atualiza a lista a partir do provedor (Codex e `api`) sem travar a tela e diz quantos modelos entraram e saíram; numa conta claude-code ela só avisa que a lista vem da Veronica. Se a atualização falhar (programa ausente, sem login, sem conexão, resposta inválida), a mensagem aparece curta na linha de status e a lista anterior fica como estava.

Desligar não bloqueia: um modelo desligado só some do campo `Modelo` do `/new`. Agentes que já usam esse modelo continuam funcionando, e o `/edit` o mantém como a opção `<modelo> (atual)`. Modelos novos entram ligados; um modelo desligado que some do provedor e depois volta continua desligado. Se todos os modelos de todas as contas estiverem desligados, o `/new` avisa no select e não cria o agente: ligue algum modelo em `/providers`.

Limites honestos:

- A lista do Claude por conta é da Veronica, não do provedor: um modelo novo da Anthropic só aparece quando a Veronica o conhecer.
- Os agentes Codex ainda não rodam: a lista do Codex só aparece na página `/providers`, não no `/new`.
- A atualização é manual (tecla `u`); nada é consultado em segundo plano. Uma conta Codex nunca atualizada não tem modelos.
- Os binários da Veronica anteriores a esta versão tratam um `providers.yaml` com `catalog`, `disabled` ou `builtins` como inválido e o movem para `providers.yaml.bad-<hora>`: recompile ou troque toda Veronica instalada antes de usar `m` ou `u`.
- Isso foi testado só com programas, servidores e contas falsos: nunca exercitado com o `codex` real nem com a API real, nem com um segundo login real.

### Agentes antigos e troca de conta

Agentes criados antes das contas continuam como estavam: sem conta própria, eles usam a conta padrão do tipo do modo deles (a que você marcou com `p` ou, sem marcação, a primeira cadastrada). Trocar a conta de um agente (`/edit` ou `/model`) mantém o histórico dele, mas o `claude` começa uma sessão nova: a sessão antiga pertence à pasta da outra conta e não é retomada. Voltar à conta anterior também começa uma sessão nova, porque só a última é guardada. Mudar a conta padrão (`p`) vale para os agentes parados assim que a tela recarrega, e para os que estão trabalhando a partir do turno seguinte ao fim do atual; enquanto isso a tela mostra a conta com que o agente está aberto.

### Limites conhecidos

- Nada disso foi exercitado com o modelo real nem com um segundo login real; os testes usam contas, pastas e um `claude` falsos.
- O comando de login quebrado em linhas pode precisar ser juntado ao copiar.
- Nesta versão, só contas do tipo `claude-code` funcionam em agentes, e no modo API as contas de chave de API que você cadastrou; uma conta de outro tipo é recusada com mensagem.
- O Codex virá em outro plano.

## Uso e limites

`/usage` abre uma página com o uso da conta do agente atual (o da conversa, senão o selecionado na lista); sem agente, a da conta Claude padrão. `Tab` e `Shift+Tab` passam para a próxima conta ou a anterior; `d` alterna o gráfico entre por dia e por semana; `m` troca a medida do gráfico (US$, tokens de entrada, tokens de saída); `Esc` volta. As letras só agem com a linha de comando vazia. A página se atualiza quando um turno termina.

- **Limites** (contas Claude de assinatura): as janelas de 5 horas e da semana, com barra, percentual e a hora em que zeram; a barra fica verde abaixo de 70%, amarela de 70% a 89% e vermelha a partir de 90%. O percentual é o informado pelo `claude` no último turno rodado **nesta Veronica** nessa conta: uso feito fora dela (no `claude` direto, em outra máquina) só aparece depois do próximo turno aqui. "atualizado há X" é a idade desse dado. Uma janela que já zerou sem turno novo mostra `zerou · sem dado novo`; sem nenhum turno ainda, `sem dados ainda: aparece após um turno nesta conta`.
- **Gráfico**: até 14 dias ou 8 semanas (a semana começa na segunda), conforme a largura, com o valor máximo no título. Dia é o dia do calendário local. Numa tela baixa demais para limites, gráfico e totais juntos (ou estreita demais para uma coluna), o gráfico some e ficam os limites e os totais.
- **Totais**: entrada, saída e US$ de hoje e dos últimos 7 dias (hoje e os 6 anteriores, não a janela semanal da Anthropic), e desde quando há registro. Entrada é a entrada nova mais a escrita de cache; as leituras de cache ficam de fora.
- **US$** é o custo equivalente em API que o `claude` informa: numa conta de assinatura **não é cobrança**. Contas de chave de API não têm limites nem US$ (aparece `—`); o gráfico delas começa em tokens de entrada.
- Contas removidas que ainda têm histórico aparecem marcadas `(removida)`; contas Codex só aparecem se tiverem registros.

Arquivos: cada turno que gastou algo (de conversa, de passo de fluxo ou da criação de um fluxo) acrescenta uma linha a `usage.jsonl`, mesmo que tenha falhado ou sido cancelado, desde que o provedor tenha informado o gasto (no modo conta, o `claude` informa no fim do turno, também num turno interrompido; no modo API, cada resposta que chegou conta, mas uma resposta cortada no meio não traz o uso e fica de fora). Cada linha tem conta, agente (o caminho, como `empresa/analista`; vazio na criação de um fluxo e nas linhas antigas), tipo, modelo, tokens e custo (nada do texto); o arquivo tem permissão 0600 e sobrevive ao `/clear` e à remoção da conta. Os últimos limites vistos de cada conta ficam em `limits.json` (com `limits.json.lock` para várias Veronicas abertas). O histórico de antes desta versão **não é importado**: a página começa vazia e mostra desde quando há registro.

## Skills

Um agente usa as skills instaladas na **conta** em que roda: `skills/` e os plugins habilitados (`settings.json`) da pasta da conta. Numa conta sem `home:`, a pasta é `CLAUDE_CONFIG_DIR`, senão `~/.claude`. Contas com chave de API não têm pasta e, por isso, não têm skills. Agentes de uma conta não veem as skills de outra.

**As skills do seu Claude Code entram sozinhas.** As contas da Veronica têm pasta própria, mas o agente também recebe as skills das pastas `~/.claude` e `~/.claude-*` que estão com **o mesmo login** (mesma conta e mesma organização) da conta dele. Pastas de outro login ficam de fora, e nada é copiado. Se o mesmo nome existir nas duas, vale a da conta da Veronica. Uma skill nova é sempre instalada na pasta da conta.

- O agente recebe a lista das skills e carrega a que servir com a ferramenta `skill`. Não há nada a configurar no YAML.
- Na conversa, `/<skill> pedido` pede uma skill específica. Skill de plugin é `plugin:skill`; o nome curto vale quando é único. Um comando da Veronica com o mesmo nome vence. `/<skill>` não vale em `/run` nem em passos de fluxo.
- `/reload-skills`, na conversa, relê as skills da conta e reabre o agente, para ele receber a lista nova. Com o agente trabalhando, só o menu é atualizado.
- Agentes com `shell` ou `write_file` são informados da pasta de skills da conta: peça “instale a skill X” e depois use `/reload-skills`. Instalar só a seu pedido é uma regra para o modelo, não um bloqueio. Uma skill instalada vale para todos os agentes da conta e, numa conta sem `home:`, também para o seu Claude Code fora da Veronica (a pasta é a mesma).
- Uma skill não dá ferramentas novas: o agente usa só as dele. A ferramenta `skill` lê apenas arquivos da pasta da skill, mesmo sem `read_file`.

Para usar skills de uma pasta de outro login, ou fora desse padrão de nome, cadastre uma conta Claude em `/providers` e troque o `home:` dela em `providers.yaml` por essa pasta.

Com o agente já aberto, a lista que ele recebe não muda. Se a conta não tinha nenhuma skill, a primeira instalada só vale depois que o agente for reaberto (`/reload-skills` faz isso).

Ainda não exercitado com o `claude` real: tamanho máximo de uma skill entregue por MCP e catálogo em sessão retomada.

## Jira e Confluence (MCP)

Um agente pode consultar cards do Jira e páginas do Confluence pelo servidor MCP remoto da Atlassian (`https://mcp.atlassian.com/v2/mcp`). A Veronica é o cliente: faz o login, guarda o token e executa as chamadas, nos modos `api` e conta. Cada chamada passa pelo executor e fica em `audit.jsonl`, como as outras ferramentas: o resultado inteiro da chamada (o texto do card ou da página, até 100 KB) é gravado lá, então o `audit.jsonl` passa a guardar conteúdo do Jira e do Confluence. Trate o arquivo com o mesmo cuidado que esse conteúdo pede.

**Somente leitura.** O login pede só escopos de leitura e a Veronica expõe só estas sete ferramentas, que a Atlassian marca como de leitura: `getAccessibleAtlassianResources`, `atlassianUserInfo`, `getConfluenceContent`, `searchConfluence`, `getJiraIssue`, `listJiraIssueComments` e `searchJiraIssuesUsingJql`. As ferramentas de escrita e as genéricas (`discover`, `executeRead`, `executeWrite`, `executeDestructive`) ficam de fora. Por isso operações fora dessas sete **não estão disponíveis**: sprints, quadros, changelog e worklogs, por exemplo. No agente, elas aparecem como `<servidor>__<ferramenta>` (por exemplo `atlassian__getJiraIssue`).

### Várias contas

Cada linha de `/mcp` é uma conta, com o próprio login. Para ligar outra, aperte `a`, dê outro nome e faça o login nela. O navegador costuma reaproveitar a conta já logada: aperte `u`, copie a URL e abra numa janela anônima. Com duas contas ou mais de um serviço, elas aparecem agrupadas sob o nome dele, e no formulário do agente como `Atlassian › Empresa`. As ferramentas levam o nome da conta (`Empresa__getJiraIssue`).

### A página `/mcp`

A página tem dois quadros. **Disponíveis** é o catálogo (Atlassian e Grafana), com quantas contas de cada um você já tem: escolha um com ↑ ↓ e aperte Enter para adicionar uma conta. **Instalados** são as suas contas. `Tab` troca de quadro (as setas também, passando da ponta de um para o outro). Em tela baixa aparece só o quadro em uso.

Instalados lista as contas de `mcp.yaml` com o estado que uma conexão de verdade encontrou: `conectado` (com quantas ferramentas; se o servidor deixou de oferecer alguma das sete, o detalhe diz quantas de 7 e quais faltam), `sem login` (nunca logou, saiu, ou a Atlassian recusou o token ou a renovação dele) ou `erro` (com o motivo). Um servidor que conecta mas não oferece nenhuma das sete aparece como `erro` (`nenhuma ferramenta de leitura disponível`), nunca como `conectado`. Uma falha passageira ao renovar o token (sem resposta, erro 5xx) também é `erro`, com o motivo e `tente de novo mais tarde`: o token continua guardado e não é preciso logar de novo. Teclas, com a linha de comando vazia (`n`, `l`, `s`, `d` e `r` valem em Instalados):

- `a` (atalho para o Enter em Atlassian; `g` é o do Grafana) adiciona uma conta da Atlassian e pede o nome dela (por exemplo `Empresa`): letras, números e hífen, com até 16 caracteres (um nome maior faria ferramentas ficarem de fora pelo limite de tamanho do nome). `Empresa` e `empresa` contam como o mesmo nome.
- `n` renomeia a conta selecionada sem refazer o login e troca o nome no campo `mcp` dos agentes que a usam. É recusado enquanto um deles estiver trabalhando. O `audit.jsonl` e as conversas antigas continuam com o nome antigo.
- `l` faz o login: a Veronica tenta abrir o navegador (no WSL, `wslview` ou o PowerShell do Windows; fora dele, `xdg-open`) e mostra a URL inteira na página. Se o navegador não abrir, ou para copiar a URL sem quebras de linha, aperte `u`: a tela sai do modo cheio e mostra a URL numa linha só; selecione, copie e aperte Enter para voltar. `o` tenta abrir o navegador de novo. Autorize na Atlassian; o navegador volta para `127.0.0.1` e o login termina sozinho. `Esc` cancela; sair da página ou da Veronica também cancela. O login espera no máximo 10 minutos.
- `s` sai (apaga o token deste servidor; a autorização continua na Atlassian até expirar ou até você revogá-la lá).
- `d` apaga o servidor e o token dele, depois de confirmar com `y`.
- `r` verifica de novo; `Esc` volta.

Depois de um login, de uma saída ou de uma remoção, o próximo turno de cada conversa aberta começa com as ferramentas atualizadas. Um turno em andamento não é interrompido: ele termina com as ferramentas que tinha. Uma conversa que começou com um servidor indisponível tenta conectar de novo a cada turno, então volta a ter as ferramentas assim que o servidor voltar, sem precisar passar por `/mcp`.

### O agente

O campo opcional `mcp` do YAML do agente lista os servidores que ele usa (por exemplo `mcp: [atlassian]`); também aparece no formulário de `/new` e `/edit` quando há servidores cadastrados. As ferramentas de agente `create_agent` e `update_agent` não concedem `mcp`. Isso vale só para essas ferramentas: um agente com `write_file`, `edit_file` ou `shell` pode editar o YAML de qualquer agente em `agents/` (inclusive o dele) e incluir `mcp` ali, como pode mudar qualquer outro campo. Se o servidor estiver sem login, fora do ar ou sem nenhuma das sete ferramentas, a conversa segue sem as ferramentas dele, com um aviso na tela e uma linha nas instruções do agente dizendo que o servidor está indisponível. Se faltarem só algumas, a conversa segue com as que há e o aviso diz quais faltam. Num passo de fluxo, um servidor indisponível faz o passo falhar com erro claro, antes de chamar o modelo.

### Arquivos

`mcp.yaml` (servidores, sem segredos) e `mcp_tokens.yaml` (tokens OAuth, permissão `0600`) ficam no diretório base. O token nunca aparece na tela, nos logs nem na auditoria.

### Riscos (leia antes de usar)

- **Texto de cards e páginas é texto de terceiros.** Quem escreve num card ou numa página pode tentar induzir o agente a fazer outra coisa, e um agente com `shell` (ou com as ferramentas de arquivo) tem acesso total à máquina. Não dê `mcp` e `shell` ao mesmo agente sem confiar no conteúdo que ele vai ler.
- **A `shell` consegue ler os tokens.** `read_file`, `write_file` e `edit_file` recusam `mcp_tokens.yaml`, mas a `shell` (e o que ela rodar) lê o arquivo como qualquer outro, como acontece com `secrets.yaml`.
- **`mcp` pode ser ganho editando arquivos.** Só o usuário concede `mcp` pelas ferramentas de agente, mas um agente com `write_file`, `edit_file` ou `shell` edita o YAML dos agentes como qualquer arquivo. Não conte com `mcp` como fronteira para agentes que têm essas ferramentas.
- **O conteúdo lido vai para a auditoria.** O resultado inteiro de cada chamada fica em `audit.jsonl`.
- **Acesso indireto é permitido.** Um agente sem `mcp` pode pedir dados do Jira, por `send_message`, a um agente que tem. Um agente com `gerencia_agentes` pode alterar um agente que tem `mcp` (só não pode conceder `mcp`). Os dois casos são permitidos nesta versão.

### Teste manual com a Atlassian

Os testes automáticos usam um servidor falso; nada disto foi exercitado de ponta a ponta com a Atlassian. Roteiro:

1. `go build -o bin/veronica ./cmd/veronica` (Go 1.25) e abra `./bin/veronica`.
2. `/mcp`, `a`, Ctrl+S com o nome `atlassian`. O estado deve ficar `sem login`.
3. `l`. O navegador abre (ou use `u` e copie a URL). Autorize. O estado deve passar a `conectado`, com o detalhe `7 ferramentas de leitura`. Confira que `mcp_tokens.yaml` tem permissão `0600`.
4. Crie com `/new` um agente com `mcp: atlassian` e sem `shell`. Na conversa, peça um card que você conhece ("resuma o card ABC-123") e uma busca no Confluence. Confira em `audit.jsonl` as chamadas `atlassian__getJiraIssue` e `atlassian__searchConfluence` e que nenhuma linha traz o token.
5. Peça ao agente para mudar um card (por exemplo, comentar). Ele não deve ter ferramenta para isso.
6. Com a conversa aberta, volte a `/mcp`, aperte `s` e mande outra mensagem: o agente deve avisar que o servidor está indisponível, sem fingir que consultou o Jira. Faça `l` de novo e confira que a mensagem seguinte volta a usar o Jira.
7. Aperte `l` e depois `Esc`: o login deve ser cancelado e o estado continuar o anterior.
8. Renovação do token: feche a Veronica, edite `mcp_tokens.yaml` e ponha o `expiry` do servidor no passado (por exemplo `expiry: 2020-01-01T00:00:00Z`), anotando o `refresh_token` atual. Abra a Veronica e `/mcp`: o estado deve ser `conectado`. Confira no arquivo que `access_token`, `expiry` (no futuro) e `refresh_token` mudaram (a Atlassian troca o refresh token a cada renovação) e que a permissão continua `0600`.
9. Repita o passo 8 com um agente do modo conta (`claude-code`) que tenha `mcp: atlassian`: ponha o `expiry` no passado, mande uma mensagem que peça um card e confira que a resposta usa o Jira, que o `audit.jsonl` tem a chamada e que um novo `refresh_token` foi gravado.
10. Fluxo: rode um fluxo com um passo de um agente com `mcp: atlassian` logado, e confira que o passo usa o Jira. Depois, em `/mcp`, `s` (sair) e rode o fluxo de novo: o passo deve falhar com `MCP atlassian indisponível: faça login em /mcp`, sem chamar o modelo.
11. Duas contas: `n` e renomeie `atlassian` para o nome da empresa (o estado continua `conectado` e o agente passa a listar o nome novo). `a`, outro nome, `l`, `u` e autorize numa janela anônima com a segunda conta. As duas devem ficar `conectado`, agrupadas sob `Atlassian`, e cada agente deve ler só os cards da sua.
12. `d`, `y`: o servidor some da lista e do `mcp_tokens.yaml`.

Anote a mensagem exata de qualquer falha.

## Grafana (MCP)

Um agente pode consultar um Grafana, no Grafana Cloud ou instalado por você: painéis, fontes de dados, métricas (Prometheus), logs (Loki), alertas e anotações. **Somente leitura.** A Veronica inicia o programa oficial [`mcp-grafana`](https://github.com/grafana/mcp-grafana) com a escrita desligada (`--disable-write`) e expõe só uma lista fixa de ferramentas de leitura; a genérica `grafana_api_request` fica de fora.

1. É preciso ter o `mcp-grafana` instalado, ou o [`uv`](https://docs.astral.sh/uv/): sem o programa, a Veronica o baixa e roda com `uvx` (versão fixa; a primeira conexão pode demorar alguns minutos).
2. No Grafana, crie uma conta de serviço com o papel **Viewer** e um token para ela.
3. Em `/mcp`, aperte `g` e informe o nome, o endereço (por exemplo `https://empresa.grafana.net`) e o token. Cada Grafana é uma linha; `l` troca o token, `s` o apaga, `n`, `d` e `r` funcionam como nas outras contas.
4. Dê a conta ao agente no campo `mcp`.

O endereço fica em `mcp.yaml` e o token em `mcp_tokens.yaml` (`0600`). O token vale só para o endereço com que foi cadastrado e vai ao programa por variável de ambiente, nunca na linha de comando. Um endereço `http://` é aceito, mas o token trafega sem criptografia. Certificado autoassinado, escolha de organização e outras fontes (Tempo, Elasticsearch, SQL, CloudWatch, incidentes, plantão) ainda não são suportados.

Valem os riscos da seção anterior: o texto de logs e painéis é de terceiros, o resultado de cada consulta fica em `audit.jsonl`, e um agente com `shell` consegue ler o token. Os testes automáticos usam um Grafana e um programa falsos; nada disto foi exercitado com um Grafana de verdade.

## O que o agente está fazendo

Durante um turno, a linha acima do campo da conversa mostra a etapa e o tempo. As frases são da Veronica; cada etapa vem de um sinal real do provedor ou de algo que a Veronica mede.

| Linha | Origem |
| ----- | ------ |
| `aguardando vaga…`, `enviando…`, `executando <ferramenta>…`, `ferramenta encerrada…` | veronica |
| `aguardando o modelo…`, `pensando…`, `escrevendo…`, `preparando <ferramenta>…` | provedor |
| `~N tokens` | estimativa de raciocínio enviada pelo provedor (modo conta) |
| tempo e `sem sinal do provedor há Ns` (30 s sem sinal e sem ferramenta rodando) | veronica |

Etapa que o provedor não sinaliza não aparece. No modo `api`, a Veronica não liga o raciocínio na requisição, então `pensando…` pode não aparecer. O texto do raciocínio não é mostrado. Um aviso na linha de status tem prioridade sobre a atividade.

## Modo conta (`backend: claude-code`)

Como funciona: a Veronica abre o `claude` que já está instalado e logado na sua máquina, como subprocesso em modo headless (`--print`, entrada e saída `stream-json`). A Veronica não lê, copia nem guarda credencial: o login fica com o `claude`. A Veronica desliga as ferramentas embutidas do `claude` (`--tools ""`) e serve as dele (as ferramentas escolhidas no agente) por um servidor MCP local. Assim as ferramentas rodam na Veronica, e a lista de ferramentas, o gate de permissões e a auditoria (`audit.jsonl`) são os mesmos do modo `api`.

O servidor MCP escuta só em `127.0.0.1`, numa porta aleatória, e exige um token aleatório. O token não vai na linha de comando do `claude`: vai num arquivo `0600` dentro de um diretório temporário privado `0700`, apagado ao sair normalmente (`/quit`) e quando a abertura falha. Se a Veronica for morta antes disso (Ctrl+C no prompt `>`, SIGHUP ou SIGTERM), o diretório `/tmp/veronica-claude-*/` e o `mcp.json` ficam para trás (arquivo `0600` em diretório `0700`). O token ali dentro deixa de valer assim que o servidor some, e o `claude` encerra quando seu stdin fecha. Pode apagar esses diretórios à mão.

Requisitos e comportamento:

- `claude` no `PATH` (ou `VERONICA_CLAUDE_PATH`) e logado por conta Claude (`claude auth login`). A Veronica confere antes de abrir o chat e recusa login por chave de API.
- Versão testada do `claude`: 2.1.332. Outra versão só gera um aviso, não bloqueia.
- `ANTHROPIC_API_KEY` não vale no modo conta. A Veronica remove do ambiente do `claude` toda variável `ANTHROPIC_*` e `CLAUDE_CODE_*` (além de `CLAUDECODE`, `CLAUDE_PID` e `CLAUDE_EFFORT`), porque uma chave no ambiente faria o `claude` usar a chave em vez da conta (o spike mediu isso: `authMethod` vira `api_key`).
- No `/new` e no `/edit` o modelo é obrigatório. Um agente salvo antes sem modelo continua usando o padrão do Claude Code até ser editado.
- Cada modo guarda a conversa de um jeito. Se o agente trocar de modo com histórico salvo, o `chat` recusa e mantém o histórico; para recomeçar do zero: `/clear`.

### Custos e limites

- Memória: o processo `claude` parado consome bem mais que a Veronica. Medido em testes (leituras em `internal/claudecode/testdata/memory_idle.txt`): VmRSS entre 206 e 244 MB (pico, VmHWM, 286 a 323 MB), contra cerca de 10 MB da Veronica parada (seção Memória).
- Antes do primeiro turno de cada processo, a Veronica confere, por *control requests* do `claude` (`get_context_usage` e `mcp_status`), que só as ferramentas do agente estão disponíveis e que o servidor MCP está conectado. Esses pedidos não são documentados e podem mudar entre versões do `claude`. Se o `claude` não responder como esperado, a Veronica não abre o turno (falha fechada), em vez de seguir sem a verificação.
- Sem pedidos de permissão neste MVP; o agente tem acesso total à máquina pelas ferramentas (veja Segurança).
- Só terminal interativo: não há modo não interativo nem por pipe.

## Memória

Modo `api`: chat parado no prompt (`chat smoke`, chave fictícia, nenhuma mensagem enviada), 3 medições de VmRSS/VmHWM: 10,0 MB, 10,0 MB, 10,0 MB. Abaixo da meta de 50 MB. No modo conta, some a isso o processo `claude` (acima).

## Segurança

Neste MVP os agentes têm acesso TOTAL à máquina (shell, arquivos, URLs), sem pedidos de permissão. Toda ação é registrada em `audit.jsonl` (para cada ferramenta executada há uma entrada `started` antes e uma de conclusão depois). Um sistema de permissões é o próximo passo planejado. Use apenas agentes e instruções em que você confia.

No modo conta, o `claude` roda com `--permission-prompts none` e as ferramentas da Veronica liberadas: quem decide o que é permitido continua sendo a Veronica, que neste MVP permite tudo.

A ferramenta `shell` não repassa aos comandos a variável `ANTHROPIC_API_KEY` nem qualquer outra terminada em `_API_KEY`. Isso não protege as chaves guardadas em disco: as ferramentas dos agentes conseguem ler `config.yaml` e `secrets.yaml` (e os backups `secrets.yaml.bad-*`) como qualquer outro arquivo seu. A `shell` não tem restrição nenhuma. Por isso, não dê a agentes ferramentas em que você não confia com as suas chaves.

Como defesa extra, `read_file`, `write_file` e `edit_file` recusam `secrets.yaml`, os backups `secrets.yaml.bad-*` e os temporários `.secrets-*` (por caminho direto, relativo, com `..` ou por link simbólico), com o erro `acesso negado: arquivo de chaves da Veronica`. É proteção parcial: a `shell` (e o que ela rodar) NÃO é coberta, nem um link trocado entre a verificação e a leitura, e o `config.yaml` não é protegido.

## Licença

[PolyForm Noncommercial 1.0.0](LICENSE). Você pode usar, modificar e redistribuir para fins **não comerciais**. Uso comercial, inclusive no trabalho dentro de uma empresa, precisa de autorização do autor.

As bibliotecas usadas têm licenças próprias, reunidas em [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES). Veronica não é um produto da Anthropic nem tem ligação com ela.
