#!/usr/bin/env python3
"""A make-believe `gemini --acp`: the messages seen from Gemini CLI 0.74.1."""
import json, os, sys, urllib.request

def send(**m):
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", **m}) + "\n")
    sys.stdout.flush()

def read():
    line = sys.stdin.readline()
    if not line:
        sys.exit(0)
    return json.loads(line)

# Its own user settings: the ones of system are ignored on Windows.
settings = json.load(open(os.path.join(os.environ["GEMINI_CLI_HOME"], ".gemini", "settings.json")))
name, server = next(iter(settings["mcpServers"].items()))
state = {"mode": "", "model": "auto", "session": "", "cwd": "", "n": 0}

def keep(text=None):
    path = os.path.join(os.environ["GEMINI_CLI_HOME"], "sessao-" + state["session"])
    if text is None:
        return open(path).read() if os.path.exists(path) else ""
    open(path, "a").write(text + "\n")

def update(**u):
    send(method="session/update", params={"sessionId": state["session"], "update": u})

def say(text):
    update(sessionUpdate="agent_message_chunk", content={"type": "text", "text": text})

def rpc(method, params):
    body = json.dumps({"jsonrpc": "2.0", "id": 1, "method": method, "params": params}).encode()
    request = urllib.request.Request(server["httpUrl"], body, {"Content-Type": "application/json", **server["headers"]})
    return json.load(urllib.request.urlopen(request, timeout=600))["result"]

def tool(tool_name, arguments):
    state["n"] += 1
    ident = "mcp_%s_%s__mcp_%s_%s_%d_0" % (name, tool_name, name, tool_name, state["n"])
    update(sessionUpdate="tool_call", toolCallId=ident, status="pending", title="x", content=[], kind="other")
    request = 1000 + state["n"]
    send(id=request, method="session/request_permission", params={"sessionId": state["session"], "toolCall": {"toolCallId": ident},
         "options": [{"optionId": "proceed_once", "kind": "allow_once"}, {"optionId": "cancel", "kind": "reject_once"}]})
    while True:
        m = read()
        if m.get("method") == "session/cancel":
            return "parada"
        if m.get("id") == request:
            break
    if m["result"]["outcome"].get("optionId") != "proceed_once":
        return "recusada"
    result = rpc("tools/call", {"name": tool_name, "arguments": arguments})
    text = "\n".join(c["text"] for c in result["content"])
    update(sessionUpdate="tool_call_update", toolCallId=ident, status="failed" if result.get("isError") else "completed",
           content=[{"type": "content", "content": {"type": "text", "text": text}}])
    return text

while True:
    m = read()
    method, ident, p = m.get("method"), m.get("id"), m.get("params", {})
    if method == "initialize":
        send(id=ident, result={"protocolVersion": 1})
    elif method in ("session/new", "session/load"):
        state["cwd"] = p["cwd"]
        state["session"] = p.get("sessionId") or "gem-%d" % os.getpid()
        result = {"models": {"availableModels": [{"modelId": "auto", "name": "Auto"}, {"modelId": "gemini-2.5-pro", "name": "gemini-2.5-pro"}], "currentModelId": "auto"}}
        if method == "session/new":
            result["sessionId"] = state["session"]
        if not os.path.exists(os.path.join(state["cwd"], "sem-ajustes")):
            rpc("tools/list", {})
        send(id=ident, result=result)
    elif method == "session/set_mode":
        state["mode"] = p["modeId"]
        send(id=ident, result={})
    elif method == "session/set_model":
        state["model"] = p["modelId"]
        send(id=ident, result={})
    elif method == "session/prompt":
        text = p["prompt"][0]["text"]
        if len(p["prompt"]) > 1:
            say("protegido=%s" % (not p["prompt"][0]["text"].lstrip(" \t\r\n\u00a0\ufeff").startswith(("/", "$"))))
            if "\n\n## Skill " in p["prompt"][1]["text"]:
                say("\n" + p["prompt"][1]["text"])
        elif text == "ajustes":
            here = state["cwd"]
            memory = open(os.path.join(here, "GEMINI.md")).read()
            say("modo=%s chave=%s casa=%s raiz=%s instruções=%s núcleo=%s tempo=%s extensões=%s" % (
                state["mode"], os.environ.get("GEMINI_API_KEY"), os.environ["GEMINI_CLI_HOME"].startswith(here),
                os.path.isdir(os.path.join(here, ".git")) and os.path.isfile(os.path.join(here, ".env")),
                "Chame @\u200bana." in memory,
                all(t.startswith("mcp_%s_" % name) for t in settings["tools"]["core"]) and {"mcp_%s_%s" % (name, t) for t in ("read_file", "shell")} <= set(settings["tools"]["core"]) and "_" not in name,
                "%s/%s" % (server["timeout"], os.environ.get("GEMINI_API_HEADERS_TIMEOUT_MS")), sys.argv[sys.argv.index("-e") + 1]))
        elif text.startswith("faça "):
            _, tool_name, args = text.split(" ", 2)
            say(tool(tool_name, json.loads(args)))
        elif text == "terminal":
            update(sessionUpdate="tool_call", toolCallId="run_shell_command__1", status="pending", title="x", kind="execute")
            say("rodei")
        send(id=ident, result={"stopReason": "end_turn"})
