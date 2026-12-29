#!/usr/bin/env python3
"""A make-believe `muse acp`: the messages seen from Muse 1.5.4."""
import json, os, sys, urllib.request

def send(**m):
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", **m}) + "\n")
    sys.stdout.flush()

def read():
    line = sys.stdin.readline()
    if not line:
        sys.exit(0)
    return json.loads(line)

state = {"mode": "onRequest", "model": "muse-spark", "server": None, "session": "", "cwd": "", "n": 0}

def keep(text=None):
    path = os.path.join(os.environ["XDG_DATA_HOME"], "sessao-" + state["session"])
    if text is None:
        return open(path).read() if os.path.exists(path) else ""
    os.makedirs(os.path.dirname(path), exist_ok=True)
    open(path, "a").write(text + "\n")

def update(**u):
    send(method="session/update", params={"sessionId": state["session"], "update": u})

def say(text):
    update(sessionUpdate="agent_message_chunk", content={"type": "text", "text": text})

def call(name, arguments, status="pending"):
    state["n"] += 1
    ident = "call-%d" % state["n"]
    update(sessionUpdate="tool_call", toolCallId=ident, name=name, title=name, kind="execute", status=status, rawInput=arguments)
    return ident

def done(ident, text, failed=False):
    update(sessionUpdate="tool_call_update", toolCallId=ident, status="failed" if failed else "completed",
           content=[{"type": "content", "content": {"type": "text", "text": text}}], rawOutput=text)

def tool(name, arguments):
    server = state["server"]
    ident = call("mcp__%s__%s" % (server["name"], name), arguments)
    state["n"] += 1
    request = 1000 + state["n"]
    send(id=request, method="session/request_permission", params={"sessionId": state["session"], "toolCall": {"toolCallId": ident},
         "options": [{"optionId": "allow_once", "kind": "allow_once"}, {"optionId": "abort", "kind": "reject_once"}]})
    while True:
        m = read()
        if m.get("method") == "session/cancel":
            return "parada"
        if m.get("id") == request:
            break
    if m["result"]["outcome"].get("optionId") != "allow_once":
        done(ident, "rejected", True)
        return "recusada"
    # What ran, for a test to see what was asked before it.
    open(os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), "rodadas"), "a").write(name + "\n")
    headers = {h["name"]: h["value"] for h in server["headers"]}
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": name, "arguments": arguments}}).encode()
    result = json.load(urllib.request.urlopen(urllib.request.Request(server["url"], body, {"Content-Type": "application/json", **headers}), timeout=600))["result"]
    text = "\n".join(c["text"] for c in result["content"])
    done(ident, text, bool(result.get("isError")))
    return text

while True:
    m = read()
    method, ident, p = m.get("method"), m.get("id"), m.get("params", {})
    if method == "initialize":
        send(id=ident, result={"protocolVersion": 1, "agentCapabilities": {"loadSession": True}})
    elif method in ("session/new", "session/load"):
        state["server"], state["cwd"] = p["mcpServers"][0], p["cwd"]
        if method == "session/new":
            state["session"] = "muse-%d" % os.getpid()
        else:
            state["session"] = p["sessionId"]
        keep("aberta")
        result = {"configOptions": [{"id": "model", "options": [{"value": "muse-spark", "name": "muse-spark"}]}]}
        if method == "session/new":
            result["sessionId"] = state["session"]
        send(id=ident, result=result)
    elif method == "session/set_mode":
        state["mode"] = p["modeId"]
        send(id=ident, result={})
    elif method == "session/set_config_option":
        send(id=ident, result={})
    elif method == "session/prompt":
        text = p["prompt"][0]["text"]
        before = keep().count("pedido")
        keep("pedido")
        if text == "ajustes":
            here = state["cwd"]
            rules = open(os.path.join(here, "AGENTS.md")).read()
            flags = [f for f in ("acp", "--preset", "empty", "--trust-workspace", "--disable-shell", "--disable-write") if f in sys.argv]
            say("flags=%d modo=%s raiz=%s casa=%s juiz=%s instruções=%s antes=%d" % (
                len(flags), state["mode"], os.path.isdir(os.path.join(here, ".git")),
                os.environ["HOME"].startswith(here), os.environ.get("MUSE_DISABLE_APPROVAL_JUDGE"), "Sou mu." in rules, before))
        elif text == "skills":
            rules = open(os.path.join(state["cwd"], "AGENTS.md")).read()
            say("lista: " + rules.partition("## Skills")[2].partition("\n")[2].partition("\n")[2])
        elif text.startswith("faça "):
            _, name, args = text.split(" ", 2)
            say(tool(name, json.loads(args)))
        elif text == "sem essa":
            done(call("read_file", {"path": "x"}, status="failed"), "tool unavailable", True)
            say("segui")
        elif text == "terminal":
            call("shell", {"command": "x"})
            say("rodei")
        send(id=ident, result={"stopReason": "end_turn"})
