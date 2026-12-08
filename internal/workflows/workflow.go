// Package workflows holds the workflow model, its validation, storage,
// history and generation.
package workflows

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// Step kinds and the reserved id that ends a workflow.
const (
	TipoAgente    = "agente"
	TipoCondicao  = "condicao"
	TipoAprovacao = "aprovacao"
	TipoParaCada  = "para_cada"
	FimID         = "fim"
)

// Workflow is a named sequence of steps.
type Workflow struct {
	Nome      string   `yaml:"nome"`
	Descricao string   `yaml:"descricao,omitempty"`
	Entradas  []string `yaml:"entradas,omitempty"`
	Passos    []Step   `yaml:"passos"`
}

// Step is one step of a workflow; which fields apply depends on Tipo.
type Step struct {
	ID       string `yaml:"id"`
	Tipo     string `yaml:"tipo"`
	Agente   string `yaml:"agente,omitempty"`
	Tarefa   string `yaml:"tarefa,omitempty"`
	Pergunta string `yaml:"pergunta,omitempty"`
	Sim      string `yaml:"sim,omitempty"`
	Nao      string `yaml:"nao,omitempty"`
	Lista    string `yaml:"lista,omitempty"`
	Passos   []Step `yaml:"passos,omitempty"`
}

// Parse decodes a workflow from YAML. Unknown fields are an error.
func Parse(data []byte) (Workflow, error) {
	var w Workflow
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&w); err != nil {
		if errors.Is(err, io.EOF) {
			return Workflow{}, errors.New("fluxo vazio")
		}
		return Workflow{}, fmt.Errorf("fluxo inválido: %w", err)
	}
	return w, nil
}

// Marshal encodes the workflow as YAML.
func (w Workflow) Marshal() ([]byte, error) {
	out, err := yaml.Marshal(w)
	if err != nil {
		return nil, fmt.Errorf("não foi possível gravar o fluxo: %w", err)
	}
	return out, nil
}
