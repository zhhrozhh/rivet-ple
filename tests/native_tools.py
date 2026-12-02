"""Offline regression for Gemini REST -> Go tool loop -> PLE -> Gemini REST."""
import asyncio
import base64
import json
import os
import subprocess
from pathlib import Path
import sys
import tempfile

from websockets.asyncio.client import connect

ROOT = Path(__file__).resolve().parents[1]


def call(name, args, number):
    return {"functionCall": {"name": name, "args": args, "id": str(number)}}


def model_step(n, body, project):
    history = body["contents"]
    parts = history[-1]["parts"]
    names = {t["name"] for t in body["tools"][0]["functionDeclarations"]}
    assert names == {"shell","write_file","read_file","edit_file","find_app_tools",
                     "call_app_tool","workflow_proceed","workflow_finish"}
    instruction = str(project.parent / "instruction.md")
    dest = str(project / "hello.txt")
    if n == 1:
        assert len(history) == 1 and instruction in str(parts)
        return [dict(call("read_file", {"path":instruction}, 1),thoughtSignature="c2ln")]
    assert any(p.get("thoughtSignature")=="c2ln" for turn in history for p in turn["parts"])
    if n == 2:
        assert "Write hello.txt" in str(parts)
        return [call("workflow_finish", {}, 2)]
    if n == 3:
        assert "proceed with a plan" in str(parts)
        return [call("workflow_proceed", {"to_step":"1","prev_step_summary":"Look up the record, write hello.txt and reopen it."},3)]
    if n == 4:
        assert "[final]" in str(parts)
        return [call("find_app_tools", {"query":"lookup"},4)]
    if n == 5:
        assert "lookup" in str(parts)
        return [call("call_app_tool", {"server":"lab","tool":"lookup","arguments_json":'{"code":7}'},5)]
    if n == 6:
        assert "test-lookup-result" in str(parts)
        return [call("write_file", {"path":dest,"content":"hello"},6)]
    if n == 7:
        assert "wrote 5 bytes" in str(parts)
        return [call("read_file", {"path":dest},7)]
    if n == 8:
        assert "hello" in str(parts)
        return [call("workflow_finish", {"summary":"Saved and reopened hello.txt."},8)]
    assert n == 9 and "Workflow finished" in str(parts)
    return [{"text":"Delivered hello.txt."}]


async def test(binary, interpreter, scratch):
    project = scratch / "inputs"
    project.mkdir()
    (project / "source.txt").write_text("engineering input")
    count = 0
    errors = []
    async def model(reader, writer):
        nonlocal count
        try:
            headers = (await reader.readuntil(b"\r\n\r\n")).decode().lower().splitlines()
            assert headers[0].startswith("post /v1beta/models/test-model:generatecontent ")
            assert "x-goog-api-key: local-fixture" in headers
            size = int(next(h.split(":")[1] for h in headers if h.startswith("content-length:")))
            body = json.loads(await reader.readexactly(size))
            count += 1
            parts = model_step(count, body, project)
            data = json.dumps({"candidates": [{"content": {"role": "model", "parts": parts}}],
                               "usageMetadata": {"promptTokenCount": 11, "cachedContentTokenCount": 2,
                                                 "thoughtsTokenCount": 3, "candidatesTokenCount": 4}}).encode()
            writer.write(f"HTTP/1.1 200 OK\r\nContent-Length: {len(data)}\r\nConnection: close\r\n\r\n".encode()+data)
            await writer.drain()
        except Exception as exc:
            errors.append(exc)
        finally:
            writer.close()

    async with await asyncio.start_server(model, "127.0.0.1", 0) as stub:
        addr = stub.sockets[0].getsockname()[1]
        p = await asyncio.create_subprocess_exec(binary, "-listen", "127.0.0.1:0",
            "-python", interpreter, cwd=ROOT, stdout=asyncio.subprocess.PIPE,
            env={**os.environ, "RIVET_SUBSCRIPTION":"0", "MODEL_NAME":"test-model",
                 "GEMINI_API_KEY":"local-fixture", "GOOGLE_GEMINI_BASE_URL":f"http://127.0.0.1:{addr}"})
        try:
            url = (await p.stdout.readline()).decode().split()[-1]
            async with connect(url) as ws:
                await ws.send(json.dumps({"type":"task", "workdir":"/work","instruction":"Write hello.txt",
                    "mcp_servers":[{"name":"lab","url":"http://127.0.0.1:9000/mcp"}]}))
                actions = []
                usage = 0
                while True:
                    m = json.loads(await asyncio.wait_for(ws.recv(), 15))
                    if errors:
                        raise errors[0]
                    kind = m["type"]
                    if kind == "done":
                        assert m["final_message"] == "Delivered hello.txt."
                        break
                    if kind == "log":
                        continue
                    if kind == "usage":
                        assert (m["input_tokens"], m["output_tokens"], m["cache_read_tokens"]) == (11,7,2)
                        usage += 1
                        continue
                    assert kind != "error", m
                    if kind == "http":
                        rpc = json.loads(base64.b64decode(m["body_b64"]))
                        method = rpc["method"]
                        result = {}
                        if method == "tools/list":
                            result = {"tools":[{"name":"lookup","inputSchema":{"type":"object"}}]}
                        elif method == "tools/call":
                            assert rpc["params"] == {"name":"lookup","arguments":{"code":7}}
                            result = {"content":[{"type":"text","text":"test-lookup-result"}]}
                            actions.append("app")
                        data = json.dumps({"jsonrpc":"2.0","id":rpc.get("id"),"result":result}).encode()
                        fields = {"status":200,"headers":{},"body_b64":base64.b64encode(data).decode()}
                    elif kind == "exec" and m["command"].startswith("mktemp -d /tmp/rivet-delivery."):
                        fields = {"exit_code":0,"output":str(scratch)}
                    elif kind == "exec" and "RIVET_SOURCE" in m["command"]:
                        subprocess.run(["sh","-c",m["command"]],check=True)
                        fields={"exit_code":0,"output":""}
                    elif kind == "read_file":
                        path = Path(m["path"])
                        assert path in (scratch/"instruction.md", project/"hello.txt")
                        data = path.read_bytes()
                        actions.append("read:"+path.name)
                        fields = {"size":len(data),"content_b64":base64.b64encode(data).decode()}
                    elif kind == "write_file":
                        dest = Path(m["path"])
                        assert dest == project/"hello.txt"
                        data = base64.b64decode(m["content_b64"])
                        assert data == b"hello"
                        dest.write_bytes(data)
                        actions.append("write")
                        fields={"size":len(data)}
                    else:
                        raise AssertionError(m)
                    await ws.send(json.dumps({"type":"result","id":m["id"],"ok":True,**fields}))
                assert count == usage == 9 and actions == ["read:instruction.md","app","write","read:hello.txt"]
        finally:
            p.terminate()
            await p.wait()


if __name__ == "__main__":
    import subprocess
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "harness"
        subprocess.run(["go","build","-mod=vendor","-o",binary,"./cmd/ple-harness"],
                       cwd=ROOT, env={**os.environ,"GOWORK":"off"}, check=True)
        with tempfile.TemporaryDirectory(prefix="rivet-delivery.",dir="/tmp") as scratch:
            asyncio.run(test(binary, sys.executable, Path(scratch)))
    print("PASS native Gemini function calls, PLE file and MCP results, usage, and allowlist")
