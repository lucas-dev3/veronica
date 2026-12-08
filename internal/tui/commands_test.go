package tui

import "testing"

func TestParseCommand(t *testing.T) {
	cases := []struct {
		line    string
		want    Command
		wantErr string
	}{
		{line: "", want: Command{}},
		{line: "   ", want: Command{}},
		{line: "/agents", want: Command{Name: "agents"}},
		{line: "  /agents  ", want: Command{Name: "agents"}},
		{line: "/AGENTS", want: Command{Name: "agents"}},
		{line: "/runs", want: Command{Name: "runs"}},
		{line: "/runs x", wantErr: "uso: /runs"},
		{line: "/apps", wantErr: "comando desconhecido: /apps"},
		{line: "/usage", want: Command{Name: "usage"}},
		{line: "/usage conta", wantErr: "uso: /usage"},
		{line: "/help", want: Command{Name: "help"}},
		{line: "/quit", want: Command{Name: "quit"}},
		{line: "/new", want: Command{Name: "new"}},
		{line: "/chat destino", want: Command{Name: "chat", Agent: "destino"}},
		{line: "/chat", wantErr: "uso: /chat <agente>"},
		{line: "/chat a b", wantErr: "uso: /chat <agente>"},
		{line: "/run destino fazer X  com  espaços ", want: Command{Name: "run", Agent: "destino", Rest: "fazer X  com  espaços"}},
		{line: "/run destino", wantErr: "uso: /run <agente> <tarefa>"},
		{line: "/run", wantErr: "uso: /run <agente> <tarefa>"},
		{line: "/stop destino", want: Command{Name: "stop", Agent: "destino"}},
		{line: "/logs", want: Command{Name: "logs"}},
		{line: "/logs destino", want: Command{Name: "logs", Agent: "destino"}},
		{line: "/logs a b", wantErr: "uso: /logs [agente]"},
		{line: "/help me", wantErr: "uso: /help"},
		{line: "/x", wantErr: "comando desconhecido: /x"},
		{line: "/", wantErr: "comando desconhecido: /"},
		{line: "/chat Bad_Name", wantErr: "nome de agente inválido: Bad_Name"},
		{line: "/run ../etc tarefa", wantErr: "nome de agente inválido: ../etc"},
		{line: "/stop \x1b[31m", wantErr: `nome de agente inválido: \x1b[31m`},
		{line: "/\x1b]0;x\x07", wantErr: `comando desconhecido: /\x1b]0;x\x07`},
		{line: "olá", wantErr: "comandos começam com / (veja /help)"},
	}
	for _, c := range cases {
		got, err := ParseCommand(c.line)
		if c.wantErr != "" {
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("ParseCommand(%q) err = %v, want %q", c.line, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseCommand(%q) unexpected err %v", c.line, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseCommand(%q) = %+v, want %+v", c.line, got, c.want)
		}
	}
}
