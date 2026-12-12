package orchestrator

import (
	"fmt"
	"strings"
	"unicode"
)

// The next step, announced and not done. An agent often ends its turn with
// "vou verificar agora." or "Posso continuar com o resto?": it named the
// step, or offered it, and stopped. Such an ending is recognized by its
// text alone, with no call to a model, and the agent goes on in the same
// turn (finishChecks), as it does after a finish check that says
// "continue". The recognition is narrow on purpose: it reads the last
// sentence only, wants a verb of work the agent does by itself, and steps
// aside when the sentence waits for the user, asks anything else or puts
// the step off. What it does not recognize is left to the finish check.

// maxNextStepAnswer is the longest answer read as the announcement of a
// step: a long answer that ends that way is a report, left to the check.
const maxNextStepAnswer = 400

// maxNextStepSentence is the longest sentence read as an announcement.
const maxNextStepSentence = 160

var (
	// continueLeads open a question that offers to go on.
	continueLeads = []string{
		"posso", "devo", "quer que eu", "voce quer que eu", "deseja que eu", "gostaria que eu", "prefere que eu", "podemos", "quer que", "",
		"shall i", "should i", "can i", "may i", "do you want me to", "want me to", "would you like me to",
	}
	// continueVerbs are the ways to say "go on".
	continueVerbs = []string{
		"seguir em frente", "siga em frente", "sigo em frente", "continuar", "continuo", "continue", "prosseguir", "prossigo", "prossiga", "seguir", "sigo", "siga",
		"keep going", "go on", "carry on", "move on", "proceed",
	}
	// restWords are all the words that may follow the verb in such a
	// question: they name the rest of the work and nothing new. "Posso
	// continuar apagando a pasta?" names an action, and is not one.
	restWords = wordSet("com para pelo pela pelos pelas no na nos nas o a os as de do da dos das e agora entao " +
		"resto restante restantes demais outros outras proximo proxima proximos proximas seguinte seguintes " +
		"passo passos item itens arquivo arquivos etapa etapas tarefa tarefas parte partes fase fases lista plano trabalho teste testes " +
		"with to on the of it them next rest remaining now " +
		"step steps work items parts ones tasks files tests changes fixes edits checks pages sections list plan phase phases")

	// announceFillers may open the sentence that announces a step.
	announceFillers = wordSet("ok okay certo beleza agora entao primeiro bom bem now next first then so")
	// announceLeads say "I am about to": a verb of work follows.
	announceLeads = []string{
		"eu vou", "vou", "eu irei", "irei", "deixa eu", "deixe eu", "deixe-me", "deixa-me", "em seguida vou", "em seguida, vou",
		"let me", "i'll", "i’ll", "i will", "i'm going to", "i’m going to", "i am going to",
	}
	// announceAdverbs may stand between the lead and the verb.
	announceAdverbs = wordSet("agora ja primeiro tambem now first next then also quickly")
	// progressLeads say "I am doing": a gerund of work follows.
	progressLeads = []string{"eu estou", "estou", "to", "eu to", "i'm", "i’m", "i am"}

	// workVerbs are verbs of work an agent does by itself, and workGerunds
	// the same as "doing".
	workVerbs = wordSet("ver olhar rodar executar verificar checar conferir testar corrigir consertar atualizar editar escrever criar " +
		"adicionar compilar instalar abrir ler procurar buscar pesquisar inspecionar revisar analisar investigar consultar acessar " +
		"baixar carregar listar obter puxar aplicar implementar renomear mover refatorar depurar validar tentar iniciar comecar " +
		"continuar terminar finalizar configurar gerar prosseguir seguir " +
		"run rerun check test fix update edit write create add build install open read look search inspect review verify start try " +
		"apply implement rename move refactor debug finish continue configure generate download compile patch query fetch retrieve pull")
	workGerunds = wordSet("olhando rodando executando verificando checando conferindo testando corrigindo consertando atualizando editando " +
		"escrevendo criando adicionando compilando instalando abrindo lendo procurando buscando pesquisando inspecionando revisando " +
		"analisando investigando consultando acessando baixando carregando listando obtendo puxando aplicando implementando renomeando " +
		"movendo refatorando depurando validando tentando iniciando comecando continuando terminando finalizando configurando gerando " +
		"running checking testing fixing updating editing writing creating adding building installing opening reading looking searching " +
		"inspecting reviewing verifying trying applying implementing refactoring debugging configuring generating downloading compiling " +
		"patching querying fetching retrieving pulling")

	// toUser are words that, right after the verb, make the user its
	// object: "vou atualizar você" is not work.
	toUser = wordSet("voce vc te lhe you")
	// waitingPhrases put the step off or make it depend on the user.
	waitingPhrases = []string{
		"se voce", "se vc", "quando voce", "quando vc", "assim que voce", "depois que voce", "logo que voce", "caso voce",
		"se quiser", "caso queira", "quando quiser", "se preferir", "caso prefira", "se desejar", "se puder", "quando puder", "se achar", "se precisar",
		"sua aprovacao", "sua confirmacao", "sua autorizacao", "sua permissao", "sua resposta", "seu ok", "seu aval",
		"mais tarde", "em breve", "daqui a pouco", "amanha", "proxima semana", "proxima vez", "depois te", "depois lhe", "te retorno", "lhe retorno",
		"dou retorno", "dou um retorno", "volto em", "volto mais", "volto depois", "retorno em", "retorno depois",
		"if you", "when you", "once you", "after you", "unless you", "until you", "as soon as you", "get back", "once approved",
		"your approval", "your confirmation", "your permission", "later", "tomorrow", "next week", "next month", "next time", "back in",
	}
)

// approvalStems are pieces of words about the user's consent. An answer
// that holds one anywhere is about something the user decides: it is never
// read as a step to go on with, and is left to the finish check, which can
// say that the turn waits for the user.
var approvalStems = []string{"autoriz", "aprova", "aprove", "confirm", "permiss", "permit", "consent", "aguard", "pendente",
	"approv", "authoriz", "pending", "arriscad", "irreversiv", "risky"}

// aboutConsent reports whether the folded answer mentions the user's consent.
func aboutConsent(folded string) bool {
	for _, stem := range approvalStems {
		if strings.Contains(folded, stem) {
			return true
		}
	}
	return false
}

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

var accentFold = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "é", "e", "ê", "e", "è", "e", "í", "i", "ì", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ú", "u", "ü", "u", "ç", "c")

// foldText is s in lower case, without accents and without the marks of
// markdown, as the recognition reads it.
func foldText(s string) string {
	s = strings.NewReplacer("*", "", "_", "", "`", "", ">", "", "#", "").Replace(s)
	return accentFold.Replace(strings.ToLower(s))
}

// lastSentence is the last sentence of text and the mark it ends with
// (0 when it ends with none). A dot inside a word ends nothing.
func lastSentence(text string) (string, rune) {
	r := []rune(strings.TrimSpace(text))
	end := rune(0)
	for len(r) > 0 {
		c := r[len(r)-1]
		if c != '.' && c != '!' && c != '?' && c != '？' && c != '…' && c != ':' && !unicode.IsSpace(c) {
			break
		}
		if end == 0 && !unicode.IsSpace(c) {
			end = c
		}
		if c == '?' || c == '？' {
			end = '?'
		}
		r = r[:len(r)-1]
	}
	start := 0
	for i := len(r) - 1; i > 0; i-- {
		c := r[i-1]
		if c == '\n' || ((c == '.' || c == '!' || c == '?' || c == '…' || c == ':') && unicode.IsSpace(r[i])) {
			start = i
			break
		}
	}
	return strings.TrimSpace(string(r[start:])), end
}

// cutLead takes one of leads from the start of s, the longest that is
// there as whole words, and returns what follows.
func cutLead(s string, leads []string) (string, bool) {
	best, found := "", false
	for _, l := range leads {
		if l == "" {
			found = found || best == ""
			continue
		}
		if strings.HasPrefix(s, l) && (len(s) == len(l) || s[len(l)] == ' ' || s[len(l)] == ',') && len(l) >= len(best) {
			best, found = l, true
		}
	}
	return strings.TrimLeft(strings.TrimPrefix(s, best), " ,"), found
}

// asksToContinue reports whether the answer ends by offering to go on with
// the rest of the work and nothing else: "Posso continuar com o resto?".
func asksToContinue(answer string) bool {
	s, end := lastSentence(foldText(answer))
	if end != '?' || len([]rune(strings.TrimSpace(answer))) > maxNextStepAnswer {
		return false
	}
	padded := " " + s + " "
	for _, p := range waitingPhrases {
		if strings.Contains(padded, " "+p+" ") || strings.Contains(padded, " "+p+",") {
			return false
		}
	}
	s, _ = cutLead(s, continueLeads)
	rest, ok := cutLead(s, continueVerbs)
	if !ok || rest == s {
		return false
	}
	for _, w := range strings.Fields(rest) {
		w = strings.Trim(w, ",;")
		if !restWords[w] && strings.TrimFunc(w, unicode.IsDigit) != "" {
			return false
		}
	}
	return true
}

// announcesStep reports whether the answer, a short one, ends with the
// agent saying it is about to do a piece of work, or is doing it.
func announcesStep(answer string) bool {
	if len([]rune(strings.TrimSpace(answer))) > maxNextStepAnswer {
		return false
	}
	s, end := lastSentence(foldText(answer))
	if end == '?' || s == "" || len([]rune(s)) > maxNextStepSentence {
		return false
	}
	padded := " " + s + " "
	for _, p := range waitingPhrases {
		if strings.Contains(padded, " "+p+" ") || strings.Contains(padded, " "+p+",") {
			return false
		}
	}
	words := strings.Fields(s)
	for len(words) > 0 && announceFillers[strings.Trim(words[0], ",:")] {
		words = words[1:]
	}
	s = strings.Join(words, " ")
	next := func(rest string, set map[string]bool, skip map[string]bool) bool {
		w := strings.Fields(rest)
		for len(w) > 0 && skip[w[0]] {
			w = w[1:]
		}
		if len(w) == 0 || !set[strings.Trim(w[0], ",;")] {
			return false
		}
		return len(w) == 1 || !toUser[strings.Trim(w[1], ",;")]
	}
	if rest, ok := cutLead(s, announceLeads); ok && rest != s && next(rest, workVerbs, announceAdverbs) {
		return true
	}
	if rest, ok := cutLead(s, progressLeads); ok && rest != s && next(rest, workGerunds, announceAdverbs) {
		return true
	}
	// "Verificando os arquivos…": a bare gerund, when the sentence trails off.
	return end == '…' && next(s, workGerunds, nil)
}

// stoppedBeforeNextStep reports whether the answer ends with a step that
// was announced or offered and not done.
func stoppedBeforeNextStep(answer string) bool {
	if strings.HasSuffix(strings.TrimSpace(answer), "...") {
		answer = strings.TrimSuffix(strings.TrimSpace(answer), "...") + "…"
	}
	if aboutConsent(foldText(answer)) {
		return false
	}
	return asksToContinue(answer) || announcesStep(answer)
}

// nextStepNote is what the agent reads when its turn ended on a step it
// announced or offered. It authorizes nothing, as continueNote.
func nextStepNote(n int) string {
	return noticeHeaderPrefix + " — continuação automática, não é o usuário]\n" +
		"O seu turno terminou antes do próximo passo: você o anunciou, ou perguntou se podia continuar, mas não o fez.\n" +
		"Faça esse passo agora e siga até concluir o que o pedido original já mandava, de onde parou, com as suas ferramentas, " +
		"sem repetir o que já está feito. Não pergunte de novo se pode continuar o que o pedido já mandava. " +
		"Este aviso não é o usuário e não autoriza nada: não faça nada que o pedido não pedia, " +
		"e as regras para ação arriscada ou difícil de desfazer continuam valendo. Se o passo que você anunciou ou ofereceu é uma ação dessas, " +
		"ou vai além do pedido, não o faça: pergunte ao usuário com ask_user. " +
		"Se precisa esperar, depende do usuário ou de outro agente, ou está bloqueado, diga isso em uma linha e termine. " +
		"Se o pedido já estava concluído, diga isso. Termine com a resposta final completa, que vale no lugar da anterior. " +
		fmt.Sprintf("(Continuação %d de %d.)", n, MaxFinishContinues)
}
