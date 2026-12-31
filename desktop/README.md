# App da Veronica

O app Veronica: a janela é Tauri com Svelte e o motor, em Rust, vai dentro do
app.

    engine/      o motor (Rust)
    src-tauri/   janela, bandeja e comandos (Rust)
    src/         telas (Svelte + TypeScript)

Os dados ficam em `%USERPROFILE%\.config\veronica`; `VERONICA_HOME` muda a pasta.

## Desenvolver

No Windows: Node 22, Rust e as ferramentas de C++ do Visual Studio.

    cd desktop
    npm ci
    npm run tauri dev

No WSL dá para gerar o executável do Windows, com `mingw-w64`:

    npm run tauri build -- --target x86_64-pc-windows-gnu --no-bundle

(leve junto o `WebView2Loader.dll`).

Testes: `cargo test --manifest-path engine/Cargo.toml` e `npm test`. Os
cenários em `engine/tests/golden/` são fixos: mudam à mão quando o protocolo
muda.

## Cartões e formulários

Na conversa direta o agente pode montar uma interface com a ferramenta
`show_ui`, com Claude, GPT, Muse ou Gemini, e sem pedir permissão: ela só
desenha na tela.

- **Cartão:** blocos de texto (Markdown, sem HTML nem imagem), pares de rótulo e
  valor, e tabela. Fica no histórico, e a vez continua.
- **Formulário:** até 12 campos (texto, texto longo, número, data, sim/não,
  escolha única ou múltipla). O agente encerra a vez e a resposta chega como a
  próxima mensagem. "Não responder" ou outra mensagem sua o descarta.

Só entra o que está no catálogo do app: a chamada com um tipo desconhecido ou
acima dos limites (10 blocos, tabela de 50 linhas por 8 colunas, 32 KB) é
recusada inteira. Não há campo de senha, porque a resposta fica no histórico.

Em `npm run dev` o agente "agenda" mostra um cartão e um formulário de exemplo.

## Reações

Reagir a uma mensagem do agente diz algo a ele, na conversa, na thread ou no
grupo (ali, só a quem escreveu a mensagem):

| Emoji | O que faz |
| --- | --- |
| 👍 | Se a mensagem é a última e termina em pergunta, envia "Sim, pode seguir". Fora disso, é um "concordo" |
| 👎 | Pergunta o que faltou e envia o motivo |
| ❤️ 😂 🎉 | "Quero sempre assim", "gostei do tom" e "deu certo": deixam uma nota na memória do agente |
| 🙏 | Assunto encerrado |

O que é enviado espera 5 segundos, com "Desfazer". As outras reações não iniciam
turno: o agente fica sabendo delas, uma vez, com a sua próxima mensagem. Tirar a
reação apaga a nota que ela deixou.

Nas suas mensagens o app mostra 👀 enquanto o agente trabalha nela, ✅ quando
ele respondeu e 🤔 quando ele perguntou de volta. Isso não gasta uso.

## Limite da conta

Embaixo da caixa de mensagem, uma barra mostra quanto já foi do limite da conta
que responde o agente; passar o mouse abre os detalhes. Em contas do Claude e do
GPT o app pergunta o uso das janelas de 5 horas e da semana ao próprio `claude`
e `codex`, sem mandar mensagem ao modelo, no máximo uma vez por minuto. Onde não
há número real você declara ali um teto de tokens por semana, e a barra é uma
estimativa contra ele.

## Links

Um link da conversa abre numa aba do app, com voltar, avançar, recarregar, o
endereço (dá para digitar outro) e "Abrir no navegador"; em Configurações dá para mandar direto ao navegador
padrão. A página não tem permissão nem comando do app. Endereços deste
computador (`localhost`) sempre vão para o navegador. No Linux a aba vira uma
janela à parte, porque as abas tirariam o redimensionamento pelas bordas. Login
de apps e provedores continua no navegador.

## Skills

Uma skill é uma pasta com um `SKILL.md` (o formato Agent Skills, com `name` e
`description` no começo). Instale em Configurações > Skills, por uma pasta ou
um link do GitHub (`https://github.com/<dono>/<repo>`, com ou sem
`/tree/<ref>/<caminho>`); o app mostra os arquivos antes. Ela fica em
`skills/<name>/`, na pasta de dados, e vale para todos os agentes.

O agente a lê sozinho quando o pedido casa com a descrição. Para chamar, comece
a mensagem com `/<name>`, depois das menções se houver. Um script da skill só
roda em agente com a ferramenta `shell`. Limites: 200 arquivos e 10 MB por
skill, repositório público, sem `/` no nome do branch do link. Com o app no
WSL, um caminho digitado é o do Linux; "Escolher pasta" já converte.

Na conversa direta também dá para pedir ao agente que instale: ele chama
`install_skill` e um cartão mostra nome, descrição, origem e arquivos antes de
"Instalar" ou "Agora não". Só vale para mensagem sua, não em grupo, thread,
tarefa ou pedido de colega. Caminho de rede não é lido pelo chat.

## Apps

Em Apps você conecta um serviço (Atlassian, ClickUp, Linear, Notion, Vercel e
outros) pelo login no navegador. O GitHub entra com um token e o GitLab com o
endereço e o login; o "GitHub CLI" e o "GitLab CLI" usam o `gh` e o `glab` já
logados onde os agentes rodam. Depois escolha os agentes: na página
do app (clique no cartão dele) ou ao editar o agente. Só os marcados recebem as ferramentas, com o nome
`<app>__<ferramenta>`, e isso vale para Claude, GPT, Muse e Gemini.

- O **Meta Ads** só aceita um app seu: em developers.facebook.com, crie um com o
  caso de uso de anúncios por MCP, cadastre o retorno
  `http://localhost:53682/callback` e cole o ID do app na Veronica.
- O que o serviço marca como só leitura roda sem perguntar. O resto pede
  permissão, mesmo em agente com permissões "liberado". "Sempre permitir" vale
  para aquela ferramenta e aquele agente.
- Cada chamada, permitida ou negada, vai para o registro `audit.jsonl`.
- A conta é uma só: o agente enxerga o que o seu login enxerga.
- A Veronica, a agente fixa, não usa apps.
- Um app desconectado ou sem resposta fica de fora do turno, com um aviso.
- Resultados acima de 100 KB são cortados, imagens são omitidas, e ferramentas
  com nome longo demais ficam de fora.
- **Limite de segurança:** os logins ficam em `veronica.db`. As ferramentas de
  arquivo não o alcançam, mas um agente com a ferramenta de comandos consegue
  ler os tokens. Só dê comandos a quem você confiaria essas contas.

## Workflows

Em Workflows você liga passos por setas num quadro, e o que um passo responde
segue como entrada do próximo. Um workflow tem um gatilho e passos de três
tipos:

- **Agente:** recebe a tarefa e a entrada no chat dele; a resposta final é a
  saída do passo. Ele age com as permissões que já tem, e um pedido de
  permissão ou uma pergunta deixa a execução "esperando você".
- **Condição:** o modelo do agente escolhido responde sim ou não sobre a regra,
  sem ferramentas, e só as setas daquele lado seguem.
- **Aprovação:** espera você aprovar ou rejeitar, o tempo que for. Rejeitar
  para a execução.

Passos independentes rodam ao mesmo tempo quando usam agentes diferentes, e um
passo com várias entradas espera todas. Um passo que falha para a execução.
"Rodar" usa uma cópia do desenho daquele momento; "Parar", na execução ou no
chat do agente, corta o que está em andamento. Em "Execuções" ficam a entrada, a
saída e o motivo de falha de cada passo. Cada execução vai para o
`audit.jsonl`.

**Pelo chat.** Peça a um agente e ele monta o workflow (`save_workflow`). Você vê
todos os passos e permite antes de gravar, mesmo para quem roda liberado; só
vale num turno de mensagem sua. O agendamento nasce pausado, e o agente não
apaga nem roda workflows.

**Cards.** "Organizar" dispõe os passos em colunas, na ordem do fluxo. Cada passo
é preenchido no próprio card, que também o liga, duplica e exclui. "Executar etapa" roda só aquele passo, com o que os passos anteriores
responderam da última vez (ou sem entrada), para testar sem rodar o fluxo. A
falha de um teste não conta para a pausa do horário.

**Gatilho.** Manual, ou agendamento: todo dia, em dias da semana, todo mês, a
cada tantas horas ou minutos, no fuso do computador. Se ainda há uma execução
aberta na hora marcada, aquele horário é pulado. Pausar desliga o horário e
mantém o "Rodar".

**Limites:** 30 passos por workflow; 20 workflows com horário ligado; ao menos
15 minutos entre disparos; 10 execuções falhas seguidas pausam o workflow; ficam
as 100 execuções mais recentes de cada um; a entrada de um passo é cortada em
32000 caracteres.

**Ao fechar.** Com a janela fechada e o app na bandeja, os horários continuam.
Encerrando o app, um passo de agente ou de condição em andamento falha com "o
app fechou"; o que esperava a vez e as aprovações continuam esperando. Na volta,
os horários perdidos nos últimos 7 dias viram uma única execução por workflow;
os mais antigos são ignorados.

## Código

Para quem desenvolve software. Desligada por padrão: ligue em Configurações,
"Área de código". Na conversa com um agente cuja pasta de trabalho é um
repositório git, o botão de código (ou Ctrl+Alt+B) abre uma barra à direita.
Ctrl+B continua abrindo e fechando a lista de agentes. Arquivos e diffs abrem em
abas. A barra tem:

- **Explorador:** a árvore, com o que é novo (U) e o que mudou (M); o que o git
  ignora aparece esmaecido. A busca é pelo nome do arquivo.
- **Alterações:** o que ainda não foi commitado, com os arquivos novos.
- **Branch:** o que a branch tem a mais que a base (a padrão do remoto, `main`
  ou `master`; dá para trocar).
- **Abrir no VS Code:** usa o comando `code` onde o motor está.
Clicar num arquivo abre o editor, com as cores do VS Code; Ctrl+S salva. Se o
arquivo mudou no disco enquanto você escrevia, o app pergunta antes de
sobrescrever.

Em Configurações, "Tema do código" (VS Code, Dracula, One Dark, Tokyo Night,
GitHub, Monokai, Nord), que vale para o editor e para os diffs.

Na barra, o botão com o nome da branch troca ou cria branch; **Publicar**,
**Push** e **Pull** (só quando não precisa de merge) ficam ao lado. Em
Alterações, marque os arquivos, escreva a mensagem e faça o commit. Commit,
push e pull rodam os hooks do repositório, como no terminal.

No app do Windows, uma pasta do WSL (`\\wsl.localhost\…`) é lida com o git da
própria distribuição, que precisa tê-lo instalado.

Uma resposta que mudou arquivos ganha "ver N arquivos". Para isso o app fotografa
a pasta antes e depois de cada turno da conversa, sem mexer no índice, no HEAD
nem nas branches, e guarda as 200 fotos mais recentes em `refs/veronica/`.

- Um arquivo novo que não esteja no `.gitignore` entra nessas fotos, dentro do
  `.git`: vai junto numa cópia da pasta, num clone local ou num
  `git push --mirror`.
- Os hooks do repositório não rodam, mas os filtros do `.git/config` (como o do
  Git LFS) rodam, sem pedir permissão.
- O repositório cuja raiz é a sua pasta de usuário fica de fora.

## Voz

No app do Windows, o microfone das caixas de mensagem escreve o que você fala,
com o [whisper.cpp](https://github.com/ggml-org/whisper.cpp) rodando na
máquina do motor; o áudio não sai dela. Em Configurações > Voz você baixa e
escolhe o modelo: o [Parakeet TDT 0.6B v3](https://huggingface.co/nvidia/parakeet-tdt-0.6b-v3),
da NVIDIA (licença CC BY 4.0), que acompanha a fala, ou um dos Whisper. O texto
não é enviado sozinho.

### Ligação

No app do Windows, o botão de ligar ao lado do microfone abre uma ligação com o
agente: o que você diz é enviado quando você faz uma pausa, e a resposta é
falada. Em Configurações > Voz você escolhe quem ouve (este computador, OpenAI ou
ElevenLabs) e quem fala (ElevenLabs ou o Kokoro, nesta máquina). O botão só
aparece com internet, e nada é aprovado nem respondido por voz.

A ElevenLabs pode entrar por chave ou pelo app **ElevenLabs** da loja, com login
no navegador e sem chave: peça à Veronica para configurar a ligação. O login só
gera voz (não transcreve nem lista as vozes da conta), e a identificação pública
que ele usa está em `oauth/client.json`, no ramo `gh-pages`.

A voz local baixa o [Kokoro](https://huggingface.co/hexgrad/Kokoro-82M) (Apache
2.0, no pacote do sherpa-onnx), o ONNX Runtime (MIT) e o
[espeak-ng](https://github.com/espeak-ng/espeak-ng) (GPL-3.0), que roda como
programa separado e não acompanha o app. No WSL ou Linux o espeak-ng é o do
sistema.

## Instalador e atualização

O workflow "App" gera o `.exe` (Windows), o AppImage (Linux) e o `.dmg` (Mac).
Uma tag `app-vX.Y.Z` publica a versão; o app instalado avisa num card e a
oferece também em Configurações, Sobre (`src-tauri/src/update.rs`). Só as
versões publicadas procuram atualização. O Mac compila à parte e entra na
versão quando termina: até lá ela sai só com Windows e Linux. Antes da tag,
escreva a seção `## X.Y.Z` no [CHANGELOG.md](../CHANGELOG.md): é o texto que o
app mostra.

As atualizações são assinadas. Uma vez, no repositório, crie o segredo
`TAURI_SIGNING_PRIVATE_KEY` com o conteúdo de
`~/.config/veronica-release/updater.key`:

    gh secret set TAURI_SIGNING_PRIVATE_KEY < ~/.config/veronica-release/updater.key

**Guarde uma cópia dessa chave.** Sem ela, os apps já instalados não aceitam
mais atualizações. A chave pública está em `src-tauri/tauri.conf.json`.

Localmente: `npm run tauri build -- --target x86_64-pc-windows-gnu` no WSL, com
o pacote `nsis`.
