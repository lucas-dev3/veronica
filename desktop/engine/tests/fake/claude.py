#!/usr/bin/env python3
"""A claude that speaks stream-json and calls the engine's MCP server."""
import json, os, queue, sys, threading, time, urllib.request

args = sys.argv[1:]
if "--help" in args:
    print("--replay-user-messages --system-prompt-snapshot --settings")
    sys.exit(0)

def arg(name):
    return args[args.index(name) + 1] if name in args else None

# The finish check: one call, no tools.
if "--system-prompt" in args and arg("--system-prompt").startswith("Você confere"):
    read = sys.stdin.read()
    with open(os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), "conferencias.jsonl"), "a") as log:
        log.write(json.dumps({"args": args, "input": read}) + "\n")
    half = "três itens" in read and "três feitos" not in read
    print(json.dumps({"type": "result", "subtype": "success", "result": "CONTINUAR\nfaltam dois" if half else "FEITO",
                      "usage": {"input_tokens": 5, "output_tokens": 1}}))
    sys.exit(0)

# The draft made better, or the next message guessed: one call, no tools.
if "--system-prompt" in args and arg("--system-prompt").startswith(("Você é um engenheiro de prompt", "Você sugere", "Você propõe")):
    read = sys.stdin.read()
    with open(os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), "rascunhos.jsonl"), "a") as log:
        log.write(json.dumps({"args": args, "input": read}) + "\n")
    if arg("--system-prompt").startswith("Você sugere"):
        said = '"Rode os testes"\nsegunda linha'
    elif arg("--system-prompt").startswith("Você propõe"):
        said = "1. calendar | Ver a agenda | Mostre os compromissos de hoje\nsem formato\n- edit | Escrever um aviso | Escreva um aviso ao time\nfoguete | Priorizar | O que vem primeiro?\nfile | A mais | Sobra"
    else:
        said = "Refinado: " + read.split("<rascunho>\n")[-1].split("\n</rascunho>")[0]
    print(json.dumps({"type": "result", "subtype": "success", "result": said, "usage": {"input_tokens": 5, "output_tokens": 1}}))
    sys.exit(0)

# The condition of a step of a workflow: one call, no tools.
if "--system-prompt" in args and arg("--system-prompt").startswith("Você decide uma condição"):
    read = sys.stdin.read()
    with open(os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), "condicoes.jsonl"), "a") as log:
        log.write(json.dumps({"args": args, "input": read}) + "\n")
    rule, came = read.split("\n\nEntrada", 1)
    if "demore" in rule:
        time.sleep(2)
    said = "talvez" if "talvez" in rule else "Sim." if "urgente" in came else "não"
    print(json.dumps({"type": "result", "subtype": "success", "result": said, "is_error": "quebre" in rule,
                      "usage": {"input_tokens": 5, "output_tokens": 1}}))
    sys.exit(0)

# The lead's choice of who answers: one call, no tools.
if "--system-prompt" in args:
    asked = sys.stdin.read().split("Mensagem do usuário a encaminhar:\n")[-1]
    picked = ["esp/bia"] if "para bia" in asked else []
    print(json.dumps({"type": "result", "subtype": "success", "result": json.dumps({"agents": picked})}))
    sys.exit(0)

server = json.load(open(arg("--mcp-config")))["mcpServers"]["veronica"]
prompt = arg("--append-system-prompt-file")
with open(os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), "chamadas.jsonl"), "a") as log:
    log.write(json.dumps({"args": args, "config": os.environ.get("CLAUDE_CONFIG_DIR"), "cwd": os.getcwd(),
                          "prompt": open(prompt).read() if prompt else "", "server": server,
                          "waits": [os.environ.get(n) for n in ("MCP_TOOL_TIMEOUT", "CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT", "CLAUDE_CODE_MCP_AUTO_BACKGROUND_MS")]}) + "\n")

def rpc(method, params=None):
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": method, "params": params or {}}).encode()
    request = urllib.request.Request(server["url"], body, server["headers"])
    return json.load(urllib.request.urlopen(request, timeout=60))["result"]

def say(**event):
    print(json.dumps(event), flush=True)

lines = queue.Queue()
def read():
    for line in sys.stdin:
        lines.put(json.loads(line))
    lines.put(None)
threading.Thread(target=read, daemon=True).start()

session = arg("--resume") or arg("--session-id")
tools = ["mcp__veronica__" + t["name"] for t in rpc("tools/list")["tools"]]
count = 0
asked_last = ""

def message(*blocks):
    global count
    count += 1
    say(type="assistant", message={"id": "m%d" % count, "content": list(blocks)})
    say(type="stream_event", event={"type": "message_stop"})

def answer(text):
    say(type="stream_event", event={"type": "message_start", "message": {"id": "m%d" % (count + 1)}})
    for piece in (text[:2], text[2:]):
        say(type="stream_event", event={"type": "content_block_delta", "delta": {"type": "text_delta", "text": piece}})
    message({"type": "text", "text": text})

last = ""

def use(name, given):
    global last
    ident = "t%d" % count
    message({"type": "tool_use", "id": ident, "name": "mcp__veronica__" + name, "input": given})
    result = rpc("tools/call", {"name": name, "arguments": given})
    last = result["content"][0]["text"]
    say(type="user", message={"content": [{"type": "tool_result", "tool_use_id": ident,
                                          "content": result["content"], "is_error": result["isError"]}]})

def board(title):
    """A card made in the first board, moved to its second status and read."""
    use("list_boards", {})
    first = json.loads(last)["boards"][0]
    use("create_card", {"statusId": first["statuses"][0]["statusId"], "title": title})
    card = last.split("cardId ")[1].rstrip(")")
    use("update_card", {"cardId": card, "statusId": first["statuses"][1]["statusId"]})
    use("read_board", {"boardId": first["boardId"]})

def memory(text):
    """The commands that use the notes and the history; None for the others."""
    # A change of the team, asked by the user or (quoted) by a colleague.
    asked = next((l.split("faça ", 1)[1] for l in text.split("\n") if l.startswith(("faça ", "› faça ", "→ faça ")) or " → faça " in l), None)
    if asked:
        name, given = asked.split(" ", 1)
        use(name, json.loads(given))
    elif text.startswith("usos: "):
        # Several calls in the same turn.
        for name, given in json.loads(text[6:]):
            use(name, given)
    elif text.startswith("quadro: "):
        board(text[8:])
    elif text.startswith("quadro e rode "):
        use("list_boards", {})
        first = json.loads(last)["boards"][0]
        use("read_board", {"boardId": first["boardId"]})
        use("create_card", {"statusId": first["statuses"][0]["statusId"], "title": "depois de ler"})
        use("shell", {"command": text[14:]})
    elif text.startswith("guarde essencial: "):
        use("remember", {"text": text[18:], "essential": True})
    elif text.startswith("guarde: "):
        use("remember", {"text": text[8:]})
    elif text.startswith("esqueça e rode "):
        ident, command = text[15:].split(" / ")
        use("forget_memory", {"memoryId": ident})
        use("shell", {"command": command})
    elif text.startswith("esqueça "):
        use("forget_memory", {"memoryId": text[8:]})
    elif text.startswith("notas e rode "):
        use("search_memories", {})
        use("shell", {"command": text[13:]})
    elif text.startswith("notas:"):
        use("search_memories", {"query": text[6:].strip()})
    elif text.startswith("procure e rode "):
        word, command = text[15:].split(" / ")
        use("history_search", {"query": word})
        use("shell", {"command": command})
    elif text.startswith("procure: "):
        use("history_search", {"query": text[9:]})
    elif text.startswith("leia: "):
        use("history_read", {"ref": text[6:]})
    else:
        return None
    return last

def done(**more):
    say(type="result", subtype=more.pop("subtype", "success"), session_id=session, **more)

if arg("--resume") == "sumiu":
    done(subtype="error_during_execution", is_error=True, num_turns=0, errors=["No conversation found with session ID"])
    sys.exit(1)

while True:
    m = lines.get()
    if m is None:
        break
    if m["type"] == "control_request":
        sub = m["request"]["subtype"]
        response = {}
        if sub == "get_context_usage":
            response = {"categories": [{"name": "System prompt"}],
                        "mcpTools": [{"name": t, "serverName": "veronica"} for t in tools]}
        elif sub == "mcp_status":
            response = {"mcpServers": [{"name": "veronica", "status": "connected",
                                        "tools": [{"name": t[len("mcp__veronica__"):]} for t in tools]}]}
        say(type="control_response", response={"subtype": "success", "request_id": m["request_id"], "response": response})
        continue
    text = m["message"]["content"]
    with open(os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), "recebidas.jsonl"), "a") as log:
        log.write(json.dumps({"system": open(prompt).read() if prompt else "", "text": text, "tools": tools}) + "\n")
    # With files the content comes in blocks; the text one is answered.
    if isinstance(text, list):
        text = text[0]["text"]
    # What a message said in a call takes with it is not part of the request.
    text = text.split("\n\n[Ligação de voz")[0]
    # Nor what it takes of the lists of the instructions.
    text = text.split("\n\n[aviso da Veronica — não é o usuário] Mudou o que")[0]
    say(type="system", subtype="init", session_id=session, tools=tools,
        mcp_servers=[{"name": "veronica", "status": "connected"}])
    # Given again after the app closed: it is answered as the first time.
    if text.startswith("[aviso da Veronica — não é o usuário]\nA Veronica foi fechada"):
        text = text.split("\n\n", 1)[1]
    # A step of a workflow: the task says what to do, and what came in is echoed.
    if text.startswith("[aviso da Veronica — passo de workflow"):
        task = text.split("\n\nTarefa:\n", 1)[1].split("\n\nEntrada, que")[0]
        came = text.split("\n\nEntrada, que", 1)
        came = [l.removeprefix("› ") for l in came[1].split("\n")[1:]] if len(came) > 1 else []
        if task == "quebre":
            done(subtype="error_during_execution", is_error=True)
            continue
        if task == "trave":
            use("shell", {"command": "sleep 30"})
            while True:
                stop = lines.get()
                if stop is None or stop.get("request", {}).get("subtype") == "interrupt":
                    break
            done(subtype="error_during_execution", is_error=True)
            continue
        if task == "calado":
            use("shell", {"command": "echo nada"})
        elif task == "pergunte":
            use("ask_user", {"questions": [{"question": "Qual?", "options": [{"label": "um"}, {"label": "dois"}]}]})
            answer("aguardo")
        elif task.startswith("abra: "):
            use("start_task", {"title": "T", "brief": task[6:]})
            answer("abri")
        elif task.startswith("dois: "):
            # One request at a time: each answer comes on its own.
            for part in task[6:].split("; "):
                to, asked = part.split(": ", 1)
                use("send_message", {"to": to, "text": asked})
            answer("pedi")
        elif task.startswith("peça "):
            to, asked = task[5:].split(": ", 1)
            use("send_message", {"to": to, "text": asked})
            answer("pedi")
        else:
            if task.startswith("rode "):
                use("shell", {"command": task[5:]})
            if task.startswith("demore"):
                use("shell", {"command": "sleep 2"})
            answer("fiz %s | %s" % (task, " / ".join(came)))
        done(usage={"input_tokens": 1})
        continue
    # A turn of a task, and the report of one.
    if text.startswith("[aviso da Veronica — não é o usuário]\nEsta mensagem vem do seu próprio chat") or text.startswith("[aviso da Veronica — não é o usuário]\nO seu chat mandou um complemento"):
        # After an interruption the brief goes again, ahead of what was asked.
        brief = text.split("\n\n")[-1].removeprefix("Complemento:\n")
        if brief.startswith("quadro: "):
            board(brief[8:])
        # Reads the board and stays at work until it is cut.
        if brief == "leia o quadro e trave":
            use("list_boards", {})
            use("read_board", {"boardId": json.loads(last)["boards"][0]["boardId"]})
            while True:
                stop = lines.get()
                if stop is None or stop.get("request", {}).get("subtype") == "interrupt":
                    break
            done(subtype="error_during_execution", is_error=True)
            continue
        if brief.startswith("rode "):
            use("shell", {"command": brief[5:]})
        if brief == "trave":
            use("shell", {"command": "sleep 30"})
            while True:
                stop = lines.get()
                if stop is None or stop.get("request", {}).get("subtype") == "interrupt":
                    break
            done(subtype="error_during_execution", is_error=True)
            continue
        answer("fiz: " + brief)
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("[aviso da Veronica — relatório de tarefa"):
        head = text.split("\n")[1].split("start_task, ")[1].split(".")[0]
        body = "\n".join(l.removeprefix("› ") for l in text.split("\n\n")[1].split("\n"))
        # A report that asks for more work keeps the turn busy with it.
        if "então: " in body:
            use("shell", {"command": body.split("então: ", 1)[1]})
        answer("relatório: %s | %s" % (head, "" if body.startswith("(") else body))
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("abra: "):
        use("start_task", {"title": "T " + text[6:], "brief": text[6:]})
        answer("abri")
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("reabra "):
        ident, more = text[7:].split(": ", 1)
        use("close_task", {"taskId": ident})
        use("message_task", {"taskId": ident, "text": more})
        answer("reabri")
        done(usage={"input_tokens": 1})
        continue
    if text == "desista":
        use("start_task", {"title": "T", "brief": "contar"})
        ident = last.split("taskId ")[1].split(")")[0]
        use("shell", {"command": "sleep 2"})
        use("close_task", {"taskId": ident})
        answer("desisti")
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("complemente ") or text.startswith("feche "):
        if text.startswith("feche "):
            use("close_task", {"taskId": text[6:]})
        else:
            ident, more = text[12:].split(": ", 1)
            use("message_task", {"taskId": ident, "text": more})
        answer(last)
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("<citacao>"):
        quote = json.loads(text.split("\n")[1])
        asked = text.split("</citacao>\n\n", 1)[1]
        if asked.startswith(("rode ", "faça ")) or asked in ("trave", "quebre"):
            text = asked
        else:
            answer("sobre %s (%d antes): %s" % (quote["mensagemDaThread"]["texto"], len(quote.get("antes", [])), asked))
            done(usage={"input_tokens": 1})
            continue
    if text.startswith("[sala "):
        me = open(prompt).read().split("Você (")[1].split(")")[0].split("/")[-1]
        rows = text.split("\n")
        if "resultados do que você pediu" in rows[0]:
            answer("juntei: " + " | ".join(l for l in rows if l.startswith("- ")))
        else:
            asked = next((l[len("Tarefa: "):] for l in rows if l.startswith("Tarefa: ")), None)
            if asked is None:
                at = next(i for i, l in enumerate(rows) if l.startswith("Pedido do usuário (mensagem"))
                asked = rows[at + 1]
            while asked.startswith("@"):
                asked = asked.split(" ", 1)[1]
            # A skill called in a request that hands work to another.
            if asked.startswith("/") and " dê a " in asked:
                asked = asked[asked.index("dê a "):]
            if asked.startswith("largue: "):
                use("channel_transfer", {"to": "bia", "task": asked[8:]})
                use("channel_assign", {"to": "caio", "task": asked[8:]})
                answer("larguei")
            elif asked.startswith("dê a ") or asked.startswith("passe a "):
                to, task = asked.split(" a ", 1)[1].split(": ", 1)
                use("channel_assign" if asked.startswith("dê") else "channel_transfer", {"to": to, "task": task})
                answer("pedi")
            elif asked.startswith("rode ") or asked.startswith("releia e rode "):
                if asked.startswith("releia"):
                    use("channel_history", {})
                use("shell", {"command": asked.split("rode ", 1)[1]})
                answer(me + " rodou")
            elif asked == "quebre":
                done(subtype="error_during_execution", is_error=True)
                continue
            elif asked == "esgote":
                # The limit only comes back in days: the turn does not wait.
                say(type="rate_limit_event", rate_limit_info={"unifiedWindows": {"five_hour": {
                    "utilization": 1.0, "status": "rejected", "resetsAt": int(time.time()) + 200000}}})
                done(is_error=True, terminal_reason="api_error", result="You've hit your limit")
                continue
            elif asked == "trave":
                use("shell", {"command": "sleep 30"})
                while True:
                    stop = lines.get()
                    if stop is None or stop.get("request", {}).get("subtype") == "interrupt":
                        break
                done(subtype="error_during_execution", is_error=True)
                continue
            elif asked.startswith("segure"):
                # "ana" or "dora" speaks first and keeps at it; who else was
                # asked answers while it does.
                if me in ("ana", "dora"):
                    answer(me + " segura.")
                    if "limite" in asked:
                        # Back in a moment: the turn waits for it.
                        say(type="rate_limit_event", rate_limit_info={"unifiedWindows": {"five_hour": {
                            "utilization": 1.0, "status": "rejected", "resetsAt": int(time.time()) + 3000}}})
                        done(is_error=True, terminal_reason="api_error", result="You've hit your limit")
                        continue
                    if "pedido" in asked:
                        use("shell", {"command": "echo oi"})
                    if "ferramenta" in asked:
                        time.sleep(1.5)
                        use("shell", {"command": "sleep 1"})
                    else:
                        time.sleep(3)
                    answer(me + " soltou.")
                else:
                    time.sleep(0.5 if "ferramenta" in asked else 1)
                    answer(me + " respondeu.")
                    if "devagar" in asked:
                        time.sleep(5)
                    if "ferramenta" in asked and me == "bia":
                        # Still at it while who holds the floor uses a tool.
                        use("shell", {"command": "sleep 4"})
                        answer(me + " voltou.")
            else:
                answer(me + " fez: " + asked)
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("[respostas ao pedido"):
        answer("juntas: " + " | ".join(l for l in text.split("\n") if l.startswith("› feito por ")).replace("› ", ""))
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("[aviso da Veronica — retomada depois de uma espera"):
        answer("continuei")
        done(usage={"input_tokens": 1})
        continue
    # The limit of the account: refused once, then it is back.
    if text.startswith("limite "):
        flag = os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), "limite")
        if os.path.exists(flag):
            answer("voltei")
            done(usage={"input_tokens": 1})
            continue
        open(flag, "w").close()
        words = text.split()
        if words[1] == "depois":
            use("shell", {"command": "echo feito"})
        say(type="rate_limit_event", rate_limit_info={"unifiedWindows": {"five_hour": {
            "utilization": 1.0, "status": "rejected", "resetsAt": int(time.time()) + int(words[-1])}}})
        done(is_error=True, terminal_reason="api_error", result="You've hit your limit")
        continue
    if text.startswith("[aviso da Veronica — turno sem resposta"):
        if asked_last != "mudo":
            answer("agora sim")
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("[aviso da Veronica — continuação automática"):
        if asked_last.startswith("ofereça instalar "):
            use("install_skill", json.loads(asked_last.split(" ", 2)[2]))
        elif asked_last == "ofereça delegar":
            use("start_task", {"title": "T", "brief": "rode echo oi"})
        elif asked_last != "teimoso":
            use("shell", {"command": "echo ok"})
        answer("Vou verificar agora." if asked_last == "teimoso" else "Verifiquei.")
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("[aviso da Veronica — conferência de término"):
        use("shell", {"command": "echo resto"})
        answer("três feitos")
        done(usage={"input_tokens": 1})
        continue
    asked_last = text
    if text in ("calado", "mudo"):
        use("shell", {"command": "echo nada"})
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("nova: "):
        use("start_new_chat", {"summary": text[6:]})
        answer("disse: " + last[:40])
        done(usage={"input_tokens": 1})
        continue
    if text == "medidor":
        say(type="rate_limit_event", rate_limit_info={"unifiedWindows": {"five_hour": {
            "utilization": 0.64, "status": "allowed", "resetsAt": int(time.time()) + 3600}}})
        answer("medido")
        done(usage={"input_tokens": 100, "cache_creation_input_tokens": 20, "cache_read_input_tokens": 999, "output_tokens": 7},
             model_usage_since_last_result={"claude-sonnet-5-5": {
                 "inputTokens": 100, "cacheCreationInputTokens": 20, "cacheReadInputTokens": 999, "outputTokens": 7, "costUSD": 0.25}})
        continue
    if text == "três itens, pergunte":
        answer("Fiz um. Posso continuar apagando os antigos?")
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("ofereça instalar "):
        answer("Posso continuar?")
        done(usage={"input_tokens": 1})
        continue
    if text == "ofereça delegar":
        answer("Posso continuar?")
        done(usage={"input_tokens": 1})
        continue
    if text == "ofereça":
        answer("Fiz um. Posso continuar?")
        done(usage={"input_tokens": 1})
        continue
    if text in ("anuncie", "teimoso"):
        answer("Vou verificar agora.")
        done(usage={"input_tokens": 1})
        continue
    if text == "três itens":
        answer("Fiz um.")
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("[aviso da Veronica — relatório de comando"):
        answer("li o fim do comando")
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("[aviso da Veronica"):
        answer("aviso: " + [l for l in text.split("\n") if l.startswith("Resultado: ")][0][len("Resultado: "):].replace("› ", ""))
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("[mensagem do agente "):
        sender = text[len("[mensagem do agente "):].split(" — ")[0]
        body = [l.removeprefix("› ") for l in text.split("\n")[1:-1]]
        if body and body[0].startswith("Em resposta"):
            if "RODE " in " ".join(body):
                use("shell", {"command": " ".join(body[1:]).split("RODE ")[1]})
            answer("recebi de %s: %s" % (sender, " ".join(body[1:])))
            done(usage={"input_tokens": 1})
            continue
        asked = " ".join(body)
        told = memory(asked)
        if told is not None:
            answer(told)
            done(usage={"input_tokens": 1})
            continue
        if asked.startswith("abra: "):
            use("start_task", {"title": "T", "brief": asked[6:]})
            answer("abri")
            done(usage={"input_tokens": 1})
            continue
        if asked == "quebre":
            done(subtype="error_during_execution", is_error=True)
            continue
        if asked == "trave":
            use("shell", {"command": "sleep 30"})
            while True:
                stop = lines.get()
                if stop is None or stop.get("request", {}).get("subtype") == "interrupt":
                    break
            done(subtype="error_during_execution", is_error=True)
            continue
        if asked == "demore":
            use("shell", {"command": "sleep 1"})
        if asked == "pergunte":
            use("ask_user", {"questions": [{"question": "Posso?", "options": [{"label": "sim"}, {"label": "não"}]}]})
            answer("aguardo")
        else:
            answer("feito por %s: %s" % (os.path.basename(arg("--append-system-prompt-file") and open(prompt).read().split("Sou ")[-1].split(".")[0]), asked))
        done(usage={"input_tokens": 1})
        continue
    told = memory(text)
    if told is not None:
        answer(told)
        done(usage={"input_tokens": 1})
        continue
    if text.startswith("peça "):
        to, asked = text[5:].split(": ", 1)
        use("send_message", {"to": to.split(","), "text": asked})
        answer("pedi")
    elif text.startswith("cancele "):
        use("send_message", {"to": text[8:], "text": "trave"})
        ident = [b for b in last.split() if b.startswith("m-")][0].strip(".,)")
        use("cancel_request", {"id": ident})
        answer("cancelei")
    elif text == "quem":
        use("list_agents", {})
        answer(last)
    elif text.startswith("Posso") and "RODE " in text:
        use("shell", {"command": text.split("RODE ")[1]})
        answer("feito")
    elif text.startswith("Qual") or text.startswith("Posso"):
        answer("segui: " + text.split("→ ")[-1])
    elif text.startswith("leia "):
        use("read_file", {"path": text[5:]})
        answer(last)
    elif text.startswith("grave "):
        use("write_file", {"path": text[6:], "content": "x"})
        answer(last)
    elif text.startswith("rode "):
        use("shell", {"command": text[5:]})
        answer("feito")
    elif text == "pergunta":
        use("ask_user", {"questions": [{"question": "Qual?", "options": [{"label": "um"}, {"label": "dois"}]}]})
        answer("aguardo")
    elif text.split("\n\n[reações")[0] == "escute":
        # A tool that ends only when a message joins the turn. The pause lets
        # that one be there before the model says anything.
        time.sleep(1)
        message({"type": "tool_use", "id": "escuta", "name": "mcp__veronica__shell", "input": {}})
        steer = lines.get(timeout=9)
        say(type="user", uuid=steer["uuid"], isReplay=True, message=steer["message"])
        say(type="user", message={"content": [{"type": "tool_result", "tool_use_id": "escuta", "content": "ouvi"}]})
        answer("vi: " + steer["message"]["content"])
    elif text == "pense":
        # Only a claude asked for the summary tells it.
        told = json.load(open(arg("--settings"))) if arg("--settings") else {}
        say(type="stream_event", event={"type": "content_block_start", "content_block": {"type": "thinking", "thinking": ""}})
        for piece in ("Vou medir ", "a pasta."):
            thought = piece if told.get("showThinkingSummaries") else ""
            say(type="stream_event", event={"type": "content_block_delta", "delta": {"type": "thinking_delta", "thinking": thought}})
        use("shell", {"command": "sleep 1", "description": "Medindo a pasta"})
        answer("medi")
    elif text == "demore":
        use("shell", {"command": "sleep 1"})
        while not lines.empty():
            steer = lines.get()
            if steer["type"] == "user":
                say(type="user", uuid=steer["uuid"], isReplay=True, message=steer["message"])
                got = steer["message"]["content"]
                answer("vi: " + (got if isinstance(got, str) else "%s [%d blocos]" % (got[0]["text"], len(got))))
    elif text == "trave":
        use("shell", {"command": "sleep 30"})
        while True:
            stop = lines.get()
            if stop is None or stop.get("request", {}).get("subtype") == "interrupt":
                break
        done(subtype="error_during_execution", is_error=True)
        continue
    elif text == "quebre":
        done(subtype="error_during_execution", is_error=True)
        continue
    else:
        answer("Olá, " + text)
    done(usage={"input_tokens": 3, "output_tokens": 2})
