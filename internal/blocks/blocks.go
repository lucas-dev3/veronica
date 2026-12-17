// Package blocks reads the visual blocks an agent may put in a reply: data
// in YAML inside a fence named "veronica:<kind>", which the screen draws.
// The agent gives the data, never the look.
package blocks

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Prefix starts the info string of the fence of a block.
const Prefix = "veronica:"

// The kinds of block.
const (
	KindSteps   = "etapas"
	KindSummary = "resumo"
	KindCard    = "ficha"
	KindTable   = "tabela"
	KindChart   = "grafico"
	KindNotice  = "aviso"
	KindCompare = "comparacao"
	KindEvents  = "linha-do-tempo"
	KindTree    = "arvore"
)

// Limits of one block; past them it stays as text.
const (
	maxBytes = 32 << 10
	maxItems = 60
	maxCols  = 12
)

// State is how something stands; it picks a color and a symbol.
type State string

const (
	None    State = ""
	OK      State = "ok"
	Doing   State = "fazendo"
	Pending State = "pendente"
	Warn    State = "atencao"
	Fail    State = "falha"
)

// states are the words accepted for each state.
var states = map[string]State{
	"": None, "neutro": None,
	"ok": OK, "feito": OK, "concluido": OK, "sucesso": OK,
	"fazendo": Doing, "andamento": Doing, "em andamento": Doing, "rodando": Doing,
	"pendente": Pending, "aguardando": Pending,
	"atencao": Warn, "aviso": Warn, "alerta": Warn, "parcial": Warn,
	"falha": Fail, "erro": Fail, "falhou": Fail,
}

var unaccent = strings.NewReplacer("á", "a", "â", "a", "ã", "a", "é", "e", "ê", "e", "í", "i", "ó", "o", "õ", "o", "ú", "u", "ç", "c")

func plain(s string) string { return unaccent.Replace(strings.ToLower(strings.TrimSpace(s))) }

// UnmarshalYAML refuses an unknown word: drawn as another state it would say
// something the agent did not.
func (s *State) UnmarshalYAML(n *yaml.Node) error {
	st, ok := states[plain(n.Value)]
	if n.Kind != yaml.ScalarNode || !ok {
		return fmt.Errorf("estado desconhecido: %q", n.Value)
	}
	*s = st
	return nil
}

// Text is any scalar as it was written: 4.10 stays "4.10".
type Text string

func (t *Text) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return errors.New("esperado um texto")
	}
	if n.Tag != "!!null" {
		*t = Text(strings.TrimSpace(n.Value))
	}
	return nil
}

// Texts is a text or a list of them.
type Texts []Text

func (t *Texts) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.SequenceNode {
		return n.Decode((*[]Text)(t))
	}
	var one Text
	if err := n.Decode(&one); err != nil {
		return err
	}
	*t = Texts{one}
	return nil
}

// Cell is a text that may carry a state: "x" or {texto: x, estado: ok}.
type Cell struct {
	Text  Text
	State State
}

func (c *Cell) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		return n.Decode(&c.Text)
	}
	if n.Kind != yaml.MappingNode {
		return errors.New("esperado um texto ou {texto, estado}")
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		var err error
		switch k := n.Content[i].Value; k {
		case "texto":
			err = n.Content[i+1].Decode(&c.Text)
		case "estado":
			err = n.Content[i+1].Decode(&c.State)
		default:
			err = fmt.Errorf("campo desconhecido: %q", k)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Steps is a task in steps, or a plain checklist.
type Steps struct {
	Title Text   `yaml:"titulo"`
	Steps []Step `yaml:"etapas"`
}

// Step is one step; Progress, 0 to 100, is nil when not told.
type Step struct {
	Name     Text     `yaml:"nome"`
	State    State    `yaml:"estado"`
	Detail   Text     `yaml:"detalhe"`
	Progress *float64 `yaml:"progresso"`
}

// Summary is the outcome of a task.
type Summary struct {
	Title  Text    `yaml:"titulo"`
	Result State   `yaml:"resultado"`
	Time   Text    `yaml:"tempo"`
	Items  []Field `yaml:"itens"`
}

// Field is a name with its values.
type Field struct {
	Name  Text  `yaml:"nome"`
	Value Texts `yaml:"valor"`
	State State `yaml:"estado"`
}

// Card is the data of one thing: an issue, a server, a pull request.
type Card struct {
	ID     Text    `yaml:"id"`
	Title  Text    `yaml:"titulo"`
	Tags   []Cell  `yaml:"etiquetas"`
	Fields []Field `yaml:"campos"`
	Link   Text    `yaml:"link"`
}

// Table compares things.
type Table struct {
	Title Text     `yaml:"titulo"`
	Cols  []Text   `yaml:"colunas"`
	Rows  [][]Cell `yaml:"linhas"`
}

// Chart is numbers by name; Columns draws them in time order.
type Chart struct {
	Title   Text    `yaml:"titulo"`
	Unit    Text    `yaml:"unidade"`
	Type    Text    `yaml:"tipo"`
	Total   bool    `yaml:"total"`
	Data    []Point `yaml:"dados"`
	Columns bool    `yaml:"-"`
}

// Point is one number of a chart.
type Point struct {
	Name  Text    `yaml:"nome"`
	Raw   Text    `yaml:"valor"`
	Value float64 `yaml:"-"`
}

// Notice calls attention to something.
type Notice struct {
	Level State  `yaml:"-"`
	Word  string `yaml:"-"` // what the level is called
	Name  Text   `yaml:"nivel"`
	Title Text   `yaml:"titulo"`
	Text  Texts  `yaml:"texto"`
}

// Compare puts options side by side before a decision.
type Compare struct {
	Title   Text     `yaml:"titulo"`
	Options []Option `yaml:"opcoes"`
}

// Option is one of them; Best marks the one the agent recommends.
type Option struct {
	Name Text  `yaml:"nome"`
	Pros Texts `yaml:"pros"`
	Cons Texts `yaml:"contras"`
	Best bool  `yaml:"recomendada"`
}

// Events is what happened, in order.
type Events struct {
	Title  Text    `yaml:"titulo"`
	Events []Event `yaml:"eventos"`
}

// Event is one moment.
type Event struct {
	When   Text  `yaml:"quando"`
	Text   Text  `yaml:"texto"`
	Detail Text  `yaml:"detalhe"`
	State  State `yaml:"estado"`
}

// Tree is files, or anything with a path, by folder.
type Tree struct {
	Title Text   `yaml:"titulo"`
	Items []Leaf `yaml:"itens"`
}

// Leaf is a path of a tree and what happened to it. Parts is the path by
// folder.
type Leaf struct {
	Path   Text     `yaml:"caminho"`
	Change Change   `yaml:"mudanca"`
	Note   Text     `yaml:"nota"`
	Parts  []string `yaml:"-"`
}

// UnmarshalYAML also takes a path alone.
func (l *Leaf) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		return n.Decode(&l.Path)
	}
	if n.Kind != yaml.MappingNode {
		return errors.New("esperado um caminho ou {caminho, mudanca, nota}")
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		var err error
		switch k := n.Content[i].Value; k {
		case "caminho":
			err = n.Content[i+1].Decode(&l.Path)
		case "mudanca":
			err = n.Content[i+1].Decode(&l.Change)
		case "nota":
			err = n.Content[i+1].Decode(&l.Note)
		default:
			err = fmt.Errorf("campo desconhecido: %q", k)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Change is what happened to a file; its value is the word shown.
type Change string

const (
	Added   Change = "novo"
	Changed Change = "alterado"
	Removed Change = "removido"
)

func (c *Change) UnmarshalYAML(n *yaml.Node) error {
	switch w := plain(n.Value); w {
	case "":
	case "novo", "nova", "criado":
		*c = Added
	case "alterado", "alterada", "modificado":
		*c = Changed
	case "removido", "removida", "apagado":
		*c = Removed
	default:
		return fmt.Errorf("mudança desconhecida: %q", n.Value)
	}
	return nil
}

// Parse reads the body of a block: one of *Steps, *Summary, *Card, *Table,
// *Chart, *Notice, *Compare, *Events or *Tree. Anything unknown in it is an error, so nothing the
// agent wrote is dropped in silence.
func Parse(kind, body string) (any, error) {
	if len(body) > maxBytes {
		return nil, errors.New("bloco grande demais")
	}
	var v interface{ check() error }
	switch strings.NewReplacer("_", "-", " ", "-").Replace(plain(kind)) {
	case KindCompare:
		v = &Compare{}
	case KindEvents:
		v = &Events{}
	case KindTree:
		v = &Tree{}
	case KindSteps:
		v = &Steps{}
	case KindSummary:
		v = &Summary{}
	case KindCard:
		v = &Card{}
	case KindTable:
		v = &Table{}
	case KindChart:
		v = &Chart{}
	case KindNotice:
		v = &Notice{}
	default:
		return nil, fmt.Errorf("bloco desconhecido: %q", kind)
	}
	err := decode(body, v)
	if err != nil {
		// Often only a ": " or a "#" in a text without quotes.
		if fixed := quoteValues(body); fixed != body {
			err = decode(fixed, v)
		}
	}
	if err == nil {
		err = v.check()
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

func decode(body string, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader([]byte(body)))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return errors.New("mais de um documento no bloco")
	}
	return nil
}

var valueRe = regexp.MustCompile(`^(\s*(?:- +)?[a-z]+: +)([^\s"'\[{|>&*].*)$`)

// quoteValues quotes the text after "key: " of each line.
func quoteValues(body string) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		if g := valueRe.FindStringSubmatch(l); g != nil {
			lines[i] = g[1] + "'" + strings.ReplaceAll(strings.TrimSpace(g[2]), "'", "''") + "'"
		}
	}
	return strings.Join(lines, "\n")
}

func size(n int) error {
	if n == 0 {
		return errors.New("bloco sem dados")
	}
	if n > maxItems {
		return errors.New("itens demais no bloco")
	}
	return nil
}

func (s *Steps) check() error {
	for i, st := range s.Steps {
		if st.Name == "" {
			return errors.New("etapa sem nome")
		}
		if st.State == None {
			s.Steps[i].State = Pending
		}
		if p := st.Progress; p != nil && (math.IsNaN(*p) || *p < 0 || *p > 100) {
			return errors.New("progresso fora de 0 a 100")
		}
	}
	return size(len(s.Steps))
}

func (s *Summary) check() error {
	if s.Title == "" && len(s.Items) == 0 {
		return errors.New("bloco sem dados")
	}
	return size(max(1, len(s.Items)))
}

func (c *Card) check() error {
	if c.Title == "" && c.ID == "" {
		return errors.New("ficha sem título")
	}
	return size(1 + len(c.Fields) + len(c.Tags))
}

func (t *Table) check() error {
	if len(t.Cols) == 0 || len(t.Cols) > maxCols {
		return errors.New("número de colunas inválido")
	}
	for _, r := range t.Rows {
		if len(r) > len(t.Cols) {
			return errors.New("linha com mais células que colunas")
		}
	}
	return size(len(t.Rows))
}

func (c *Chart) check() error {
	switch plain(string(c.Type)) {
	case "", "barras":
	case "colunas":
		c.Columns = true
	default:
		return errors.New("tipo de gráfico desconhecido")
	}
	for i, p := range c.Data {
		v, err := number(string(p.Raw))
		if err != nil {
			return err
		}
		c.Data[i].Value = v
	}
	return size(len(c.Data))
}

func (n *Notice) check() error {
	switch plain(string(n.Name)) {
	case "", "info":
		n.Level, n.Word = None, "INFORMAÇÃO"
	case "dica":
		n.Level, n.Word = OK, "DICA"
	case "atencao", "aviso", "alerta":
		n.Level, n.Word = Warn, "ATENÇÃO"
	case "erro", "perigo", "falha":
		n.Level, n.Word = Fail, "ERRO"
	default:
		return errors.New("nível de aviso desconhecido")
	}
	if len(n.Text) == 0 && n.Title == "" {
		return errors.New("aviso sem texto")
	}
	return size(max(1, len(n.Text)))
}

func (c *Compare) check() error {
	if len(c.Options) < 2 || len(c.Options) > 4 {
		return errors.New("comparação pede de 2 a 4 opções")
	}
	best := 0
	for _, o := range c.Options {
		if o.Name == "" {
			return errors.New("opção sem nome")
		}
		if o.Best {
			best++
		}
		if err := size(max(1, len(o.Pros)+len(o.Cons))); err != nil {
			return err
		}
	}
	if best > 1 {
		return errors.New("mais de uma opção recomendada")
	}
	return nil
}

func (e *Events) check() error {
	for _, v := range e.Events {
		if v.Text == "" {
			return errors.New("evento sem texto")
		}
	}
	return size(len(e.Events))
}

func (t *Tree) check() error {
	seen := map[string]bool{}
	for i, l := range t.Items {
		var parts []string
		for _, p := range strings.Split(string(l.Path), "/") {
			if p = strings.TrimSpace(p); p != "" && p != "." {
				parts = append(parts, p)
			}
		}
		key := strings.Join(parts, "/")
		if len(parts) == 0 || len(parts) > 12 {
			return errors.New("caminho inválido")
		}
		if seen[key] {
			return fmt.Errorf("caminho repetido: %q", key)
		}
		seen[key] = true
		t.Items[i].Parts = parts
	}
	return size(len(t.Items))
}

// number reads 1234.5 and 1.234,5.
func number(s string) (float64, error) {
	if strings.Contains(s, ",") {
		s = strings.ReplaceAll(strings.ReplaceAll(s, ".", ""), ",", ".")
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e15 {
		return 0, fmt.Errorf("número inválido: %q", s)
	}
	return v, nil
}

// Guidance tells an agent of the conversation how to send blocks.
const Guidance = "## Blocos visuais na conversa\n" +
	"- A tela do usuário desenha blocos a partir dos seus dados. Use um quando a informação tiver esse formato; resposta curta continua em texto. No máximo dois por resposta, sem repetir no texto o que está no bloco.\n" +
	"- Um bloco é uma cerca de três crases com o nome abaixo e YAML dentro. Escreva cada campo na própria linha e os textos entre aspas. Não invente campos: com erro, o bloco aparece como texto.\n" +
	"- veronica:etapas (deploy, tarefa longa, checklist): titulo; etapas: lista de nome, estado (ok, fazendo, pendente, falha), detalhe, progresso (0 a 100). Reenviar com o mesmo titulo no mesmo turno atualiza o bloco.\n" +
	"- veronica:resumo (fim de uma tarefa): titulo, resultado (ok, parcial, falha), tempo; itens: lista de nome, valor (texto ou lista), estado.\n" +
	"- veronica:ficha (dados de um item, como card, PR, servidor): id, titulo, link; etiquetas: lista de texto, estado; campos: lista de nome, valor.\n" +
	"- veronica:tabela (comparar itens): titulo; colunas: lista; linhas: lista de listas, em que a célula é um texto ou {texto: \"no ar\", estado: ok}.\n" +
	"- veronica:grafico (números): titulo, unidade, tipo (barras, ou colunas para valores no tempo), total (true mostra soma e percentuais, só quando somar faz sentido); dados: lista de nome, valor (número com ponto decimal).\n" +
	"- veronica:aviso (risco, erro): nivel (info, dica, atencao, erro), titulo, texto.\n" +
	"- veronica:comparacao (2 a 4 opções antes de uma decisão): titulo; opcoes: lista de nome, pros (lista), contras (lista), recomendada (true em no máximo uma).\n" +
	"- veronica:linha-do-tempo (incidente, histórico; na ordem em que aconteceu): titulo; eventos: lista de quando, texto, detalhe, estado.\n" +
	"- veronica:arvore (arquivos por pasta): titulo; itens: lista de caminho (completo, com /), mudanca (novo, alterado, removido), nota.\n" +
	"- Exemplo:\n```veronica:etapas\ntitulo: \"Deploy da API\"\netapas:\n  - nome: \"testes\"\n    estado: ok\n    detalhe: \"212 passaram\"\n  - nome: \"publicar\"\n    estado: fazendo\n    progresso: 70\n```\n" +
	"- Ponha num bloco só o que você conferiu. Para o usuário decidir, use ask_user, que vira botões; uma comparacao antes ajuda. O diff do que você muda com edit_file já aparece: não o repita. " +
	"Não use blocos em mensagem a outro agente, em resposta ao pedido de outro agente nem em arquivos."
