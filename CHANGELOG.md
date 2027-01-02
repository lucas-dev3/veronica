# Versões

O texto de cada versão é o que o app mostra a quem vai atualizar. Escreva a
seção `## X.Y.Z` antes de criar a tag: sem ela a versão não é publicada.

## 0.7.1

### Correções

- A saudação muda a cada ligação, em vez de sempre "Alô?".
- A 0.7.0 não chegou a ser publicada: o que está nas notas dela vem nesta versão.

## 0.7.0

### Novidades

- Ligação em grupo: ligue pelo topo do grupo. O líder escolhe quem responde, ou você chama pelo nome, e os agentes falam um de cada vez.
- Cada agente com a sua voz: marque feminina ou masculina na configuração dele e o app escolhe uma voz; dá para trocar e ouvir. A voz da Veronica fica em Configurações > Voz.
- Tela de ligação nova, com um avatar por participante e destaque em quem está falando.
- Comece a mensagem com `/thread` e ela abre a própria thread: a pergunta fica na conversa e a resposta vem ao lado, sem interromper o que o agente está fazendo.

### Mudou

- O botão Ligar saiu da caixa de mensagem e foi para o topo da conversa.
- A thread pode mudar de largura e abrir em página total.

### Correções

- A tela e a barra da ligação têm fundo, e não deixam a conversa aparecer por trás.
- A ElevenLabs aparece com a logo dela.

## 0.6.1

### Mudou

- A ligação aparece dentro da área do chat, e não mais por cima do app inteiro: a barra lateral, as abas e a barra de baixo continuam à vista e funcionando.
- Em Configurações, quadros, workflows e nas outras telas fora do chat, a ligação aparece como a barra pequena, com Mudo e Desligar. Quando a ligação termina, a barra mostra um botão Fechar.

## 0.6.0

### Novidades

- ElevenLabs entra por login no navegador, sem precisar de chave: botão Conectar em Configurações > Voz. A chave continua valendo quando não há login.
- A Veronica configura a ligação por você pela conversa: diz como está, troca quem ouve e quem fala, instala a voz local e conecta o ElevenLabs. Mudanças pedem a sua confirmação.
- Arraste o terminal até a barra de cima para abri-lo em uma aba.

### Mudou

- Em contas do Claude, a conferência de término de cada resposta usa o Haiku, e não mais o modelo do agente.
- Menos gasto em conversas longas: quando notas, skills ou bibliotecas mudam no meio da conversa, o agente é avisado na mensagem seguinte, sem gravar o histórico inteiro de novo no cache. Uma skill ou biblioteca removida pode continuar listada por até uma hora.

### Correções

- Quando a chave do ElevenLabs é recusada, o app diz o motivo.
- Uma resposta longa não é mais tomada como incompleta, o que fazia o agente trabalhar de novo à toa.
- Uma nota essencial apagada sai das instruções do agente já no turno seguinte.

## 0.5.0

### Novidades

- Ligação por voz com um agente, no app do Windows e com internet: você fala, ele responde em voz alta e você pode cortar falando por cima. Em Configurações > Voz, escolha quem fala (ElevenLabs, com a sua chave, ou o Kokoro, neste computador) e quem ouve (este computador, OpenAI ou ElevenLabs).
- Terminal no painel (Ctrl+J), na pasta do agente, com vários terminais, copiar e colar, e a opção de levar um para uma aba.
- As permissões da Veronica são escolhidas na tela.
- Os passos do agente aparecem abertos enquanto ele trabalha.
- Aviso de versão nova do Claude Code, com atualização sem parar os agentes, e botão Atualizar na tela de provedores.
- Uma skill citada no meio da frase também é carregada.

### Mudou: confira os seus agentes

- A escolha de ferramentas por agente saiu. Todo agente agora tem todas, inclusive os que antes eram limitados. Para tirar ferramentas, escreva nas instruções a linha `Restrições:` com o que ele não pode (ler, escrever, terminal, internet).
- Agente com acesso total não pede confirmação, mesmo em conversa que veio de outro agente com cautela.

### Correções

- A saída das ferramentas é limitada a 16 KB.

## 0.4.0

### Novidades

- Um aviso aparece quando há versão nova, com o que ela traz antes de instalar.
- O app pergunta antes de encerrar, para não interromper os agentes sem querer.
- Ícone novo no app, na janela e no instalador.

### Correções

- No Linux do Windows (WSL), a janela maximiza no lugar certo, sem a barra de título do Windows.
- No WSL, navegar pelo app usa bem menos processador.
- Reações com emoji não aparecem mais como quadrados vazios.
