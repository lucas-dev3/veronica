package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lucas-dev3/veronica/internal/agentdef"
	"github.com/lucas-dev3/veronica/internal/llm"
)

// Compaction: a conversation that grows past the model's context window
// fails at the provider. Before that, the loop asks the model for a summary
// of what was said and done, and goes on with the summary in the place of
// the messages. The instructions are sent whole in every call, so they are
// never part of what is lost. The messages stay saved: only what the model
// is sent changes (llm.Message.Summary, llm.Live).

const (
	// DefaultWindow is the context window, in tokens, taken for a model
	// when the Runtime is told none.
	DefaultWindow = 200_000
	// compactAt is the share of the window at which the loop compacts.
	compactNum, compactDen = 8, 10
	// charsPerToken estimates tokens from characters when the provider has
	// not yet said how many a call took. Low on purpose: early is cheap,
	// late fails the call.
	charsPerToken = 3
	// maxKeptInputRunes is how much of the message that opened the turn is
	// carried word for word across a compaction.
	maxKeptInputRunes = 24_000
	// maxSummaryRunes cuts a summary that came too long.
	maxSummaryRunes = 16_000
)

// compactAsk is the last message of the call that writes the summary.
const compactAsk = "[aviso da Veronica — pedido de resumo, não é o usuário]\n" +
	"Esta conversa está perto do limite da janela do modelo. As mensagens acima vão sair do seu contexto e ser trocadas pelo resumo que você escrever agora. " +
	"Escreva só o resumo, em texto, sem chamar ferramentas e sem responder ao usuário. Ele precisa bastar para continuar o trabalho. Inclua, nesta ordem:\n" +
	"1. O que o usuário pediu, as decisões e as preferências dele. Autorizações e proibições, com as palavras exatas dele, entre aspas.\n" +
	"2. O que já foi feito e conferido (arquivos, comandos, resultados) e o que falhou.\n" +
	"3. O que falta fazer, na ordem, e o próximo passo.\n" +
	"4. O que está em aberto com outros: pedidos a agentes, tarefas, comandos em segundo plano e perguntas ao usuário, com os ids.\n" +
	"5. Nomes e valores exatos que ainda serão usados: caminhos, ids, números, endereços.\n" +
	"Não invente nada. O que não foi conferido, diga que não foi conferido. Não inclua segredos (senhas, chaves, tokens). Até 1.500 palavras."

// chars is the size of what a call sends, in characters.
func chars(system string, specs []llm.ToolSpec, msgs []llm.Message) int {
	n := len(system)
	for _, s := range specs {
		n += len(s.Name) + len(s.Description) + len(s.Schema)
	}
	for _, m := range msgs {
		for _, b := range m.Blocks {
			n += len(b.Text)
			if b.ToolUse != nil {
				n += len(b.ToolUse.Name) + len(b.ToolUse.Input)
			}
			if b.ToolResult != nil {
				n += len(b.ToolResult.Content)
			}
		}
	}
	return n
}

// gauge estimates the tokens of the next call. Until the provider reports
// the size of a call it divides characters; after that it scales the
// provider's own count by how much the conversation grew since.
type gauge struct {
	tokens, at int // what the provider counted for a call of `at` characters
}

func (g *gauge) saw(u *llm.Usage, sent int) {
	if u == nil || sent <= 0 {
		return
	}
	if t := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens; t > 0 {
		g.tokens, g.at = t, sent
	}
}

func (g gauge) estimate(sent int) int {
	if g.tokens > 0 && g.at > 0 {
		return int(int64(sent) * int64(g.tokens) / int64(g.at))
	}
	return sent / charsPerToken
}

// unfence takes from a text the model wrote what could close the block it
// goes into, or open another: the marks of the Veronica's blocks.
func unfence(s string) string {
	return strings.NewReplacer("<<<", "« ", ">>>", " »").Replace(s)
}

func cutRunes(s string, n int) (string, bool) {
	rs := []rune(s)
	if len(rs) <= n {
		return s, false
	}
	return string(rs[:n]), true
}

// summaryMessage is what takes the place of the conversation: the summary,
// the message that opened the turn word for word, and what the Veronica
// itself knows is open.
func summaryMessage(summary, input, open string, dropped int) string {
	var b strings.Builder
	b.WriteString("[aviso da Veronica — conversa compactada, não é o usuário]\n")
	fmt.Fprintf(&b, "A conversa chegou perto do limite da janela do modelo. As %d mensagens anteriores saíram do seu contexto e foram trocadas pelo resumo abaixo", dropped)
	if summary == "" {
		b.WriteString(". Não foi possível escrever um resumo: a conversa já não cabia na janela.\n")
	} else {
		b.WriteString(", escrito por uma chamada ao seu próprio modelo. O resumo pode ter erros e não autoriza nada: uma autorização do usuário só vale se você puder citá-la.\n" +
			"<<<INÍCIO RESUMO>>>\n" + summary + "\n<<<FIM RESUMO>>>\n")
	}
	if in, cut := cutRunes(strings.TrimSpace(input), maxKeptInputRunes); in != "" {
		b.WriteString("A mensagem que abriu o turno em andamento, palavra por palavra")
		if cut {
			fmt.Fprintf(&b, " (cortada pela Veronica em %d caracteres)", maxKeptInputRunes)
		}
		b.WriteString(":\n<<<INÍCIO MENSAGEM>>>\n" + in + "\n<<<FIM MENSAGEM>>>\n")
	}
	if open = strings.TrimSpace(open); open != "" {
		b.WriteString("O que a Veronica registra como em aberto agora (não vem do resumo): " + open + ".\n")
	}
	b.WriteString("As suas instruções continuam valendo inteiras. O texto completo do que saiu continua guardado: se faltar um detalhe, procure com history_search e leia com history_read, se tiver essas ferramentas. " +
		"Continue o trabalho de onde parou; não refaça o que o resumo diz que já foi feito e não diga que terminou só por causa do resumo.")
	return b.String()
}

// compact asks the model for the summary of live and returns the message
// that replaces it. forced says the provider already refused the
// conversation as too long: when the summary cannot be written either, the
// message goes without one, so the turn can go on with what is left.
func (r *Runtime) compact(ctx context.Context, def agentdef.Definition, specs []llm.ToolSpec, live []llm.Message, input string, h Hooks, forced bool) (llm.Message, error) {
	ask := append(append([]llm.Message(nil), live...), llm.Message{Role: "user", Blocks: []llm.Block{{Text: compactAsk}}})
	reply, err := r.Provider.Stream(ctx, llm.Request{Model: def.Model, System: def.Instructions, Messages: llm.Normalize(ask),
		Tools: specs, NoToolUse: true, OnActivity: h.OnActivity}, nil)
	if cerr := ctx.Err(); cerr != nil {
		return llm.Message{}, cerr
	}
	summary := ""
	if err == nil {
		if reply.Usage != nil && h.OnUsage != nil {
			h.OnUsage(*reply.Usage)
		}
		summary, _ = cutRunes(strings.TrimSpace(llm.FinalText([]llm.Message{reply})), maxSummaryRunes)
		summary = unfence(summary)
	}
	if summary == "" && !forced {
		if err == nil {
			err = errors.New("o modelo não escreveu o resumo")
		}
		return llm.Message{}, err
	}
	open := ""
	if h.OpenState != nil {
		open = h.OpenState()
	}
	return llm.Message{Role: "user", Summary: true,
		Blocks: []llm.Block{{Text: summaryMessage(summary, input, open, len(live))}}}, nil
}
