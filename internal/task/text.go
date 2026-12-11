package task

import (
	"strconv"
	"strings"
)

// noticeHeader starts what veronica writes to a model in its own name; the
// orchestrator recognizes it in a saved conversation.
const noticeHeader = "[aviso da Veronica"

// system goes ahead of the agent's instructions in every turn of a task.
const system = "## Tarefa em paralelo\n" +
	"Você está numa tarefa que o seu próprio chat abriu com start_task. Ela tem contexto próprio: você não vê o chat, e o chat só vê a sua resposta final.\n" +
	"- Outras conversas suas rodam ao mesmo tempo na mesma pasta de trabalho: mexa só nos arquivos desta tarefa, " +
	"não troque de branch e não reescreva o histórico do git.\n" +
	"- Aqui você não abre tarefas, não fala com outros agentes e não pergunta ao usuário. Se faltar algo, diga na resposta final o que falta e de quem depende.\n" +
	"- Termine com um resultado compacto: o que foi feito, o que você achou e onde está a evidência (arquivo, comando, link)."

// briefInput is the first message of a task.
func briefInput(title, brief string) string {
	return noticeHeader + " — não é o usuário]\n" +
		"Esta mensagem vem do seu próprio chat, que abriu esta tarefa com start_task: \"" + title + "\". " +
		"Faça o trabalho inteiro e termine com um resultado compacto. A Veronica envia a sua resposta final ao seu chat; não a envie de outro jeito.\n\n" + brief
}

// followUpInput is a later message of the chat to a task.
func followUpInput(text string) string {
	return noticeHeader + " — não é o usuário]\n" +
		"O seu chat mandou um complemento a esta tarefa com message_task. Aplique-o e termine com um resultado compacto, que volta ao chat.\n\n" + text
}

// resumeInput is the follow-up to a task whose last turn was interrupted
// when veronica closed: that turn may be missing from the task's
// conversation, so the brief goes again.
func resumeInput(title, brief, text string) string {
	return noticeHeader + " — não é o usuário]\n" +
		"O seu chat mandou um complemento a esta tarefa (\"" + title + "\") com message_task. " +
		"O turno anterior desta tarefa foi interrompido porque a Veronica fechou, e pode não estar na sua conversa. " +
		"Confira o que já ficou feito antes de refazer, aplique o complemento e termine com um resultado compacto, que volta ao chat.\n\n" +
		"Pedido original da tarefa:\n" + brief + "\n\nComplemento:\n" + text
}

// reportText is what the chat reads when a turn of t ended: a header that
// says which task and how it ended, the answer (or the error, or the
// title), and what to do now. still are the other tasks of the agent that
// work.
func reportText(t Task, answer string, still []string) string {
	head := noticeHeader + " — relatório de tarefa, não é o usuário]\n" +
		"A tarefa \"" + t.Title + "\" (taskId " + t.ID + "), que você abriu com start_task, "
	body := answer
	if r := []rune(answer); len(r) > maxReportRunes {
		body = string(r[:maxReportRunes]) + "\n\n[cortado pela Veronica: a resposta da tarefa passava de " + strconv.Itoa(maxReportRunes) +
			" caracteres e o resto não está aqui. Se precisar dele, peça à tarefa, com message_task, só a parte que falta.]"
	}
	switch t.Outcome {
	case OutcomeFailed:
		head += "falhou antes de terminar. O texto abaixo é o erro. Termine você mesmo o que faltou ou abra outra tarefa; leve ao usuário só o que depender dele."
		body = t.Error
	case OutcomeStopped:
		head += "foi parada pelo usuário. Não a abra de novo nem refaça o trabalho dela, a menos que o usuário peça."
		body = ""
	case OutcomeInterrupted:
		head += "foi interrompida porque a Veronica fechou. O trabalho dela pode ter ficado pela metade: confira e, se ainda for preciso, continue com message_task."
		body = answer // what else was lost with the turn, when anything was
	default:
		head += "terminou o turno. O texto abaixo é a resposta final dela."
		if body == "" {
			body = "(a tarefa terminou sem escrever nada)"
		}
	}
	parts := []string{head}
	if body != "" {
		parts = append(parts, body)
	}
	if len(still) > 0 {
		parts = append(parts, "(Ainda trabalhando: "+strings.Join(still, ", ")+". "+
			"Enquanto outras tarefas trabalham, diga ao usuário em uma linha o que ficou pronto e entregue todos os resultados juntos depois do último relatório. "+
			"Não espere nem consulte as tarefas: cada relatório chega sozinho.)")
	} else {
		parts = append(parts, "(Nenhuma outra tarefa sua trabalha agora. Junte os resultados e responda ao usuário com as suas palavras, sem copiar o relatório. "+
			"Para continuar esta tarefa use message_task; feche com close_task a que não for mais necessária.)")
	}
	return strings.Join(parts, "\n\n")
}
