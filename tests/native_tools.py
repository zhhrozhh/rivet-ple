"""Offline regression for Gemini REST -> Go tool loop -> PLE -> Gemini REST."""
import asyncio
import base64
import json
import os
import runpy
from pathlib import Path
import sys
import tempfile

from websockets.asyncio.client import connect

ROOT = Path(__file__).resolve().parents[1]


def call(name, args, number):
    return {"functionCall": {"name": name, "args": args, "id": str(number)}}


def model_step(n, body):
    history = body["contents"]
    parts = history[-1]["parts"]
    # Preparation runs before the tool-free router. Make the fixture inspect an
    # input, write both handoff files and advance the real workflow controls.
    scratch = "/tmp/rivet-intake.fixture"
    if n == 1:
        assert "evidence-backed brief" in str(parts)
        return [call("workflow_proceed", {"to_step":"1"}, 11)]
    if n == 2:
        return [call("shell", {"command":"ls /work"}, 12),
                call("workflow_proceed", {"to_step":"2"}, 13)]
    if n == 3:
        return [call("read_file", {"path":"/work/source.txt"}, 14)]
    if n == 4:
        assert "engineering input" in str(parts)
        return [call("workflow_proceed", {"to_step":"3"}, 15)]
    if n == 5:
        source = {"path":"/work/source.txt","summary":"engineering input","status":"inspected",
                  "importance":"high","reason":"task source","use":"deliverable","evidence":"line 1"}
        index = {"scope":"listed /work", "roots":["/work"], "files":[source]}
        source["role"] = "input"
        report = {"schema_version":"1.0", "task_summary":"Use the indexed engineering input.",
                  "objectives":["Write hello.txt"],"deliverables":[{"target":"hello.txt","format":"text",
                  "acceptance_checks":["contains hello"]}], "constraints":[], "notes":[], "open_issues":[],
                  "task_plan":[{"action":"Write file","inputs":["/work/source.txt"],"expected_result":"hello.txt"}],
                  "file_catalog":index}
        return [call("write_file", {"path":scratch+"/intake.json","content":json.dumps(report)},17),
                call("workflow_finish", {"summary":"inputs indexed"},18)]
    if n == 6:
        return [{"text":"Intake completed."}]
    n -= 6
    if n == 1:
        assert "tools" not in body and "indexed engineering input" in str(parts) and "Coverage check: OK" in str(parts)
        return [{"text": '{"workflow":"general"}'}]
    names = {t["name"] for t in body["tools"][0]["functionDeclarations"]}
    assert {"shell", "write_file", "read_file", "edit_file", "find_app_tools", "call_app_tool",
            "workflow_proceed", "workflow_finish"} == names
    if n == 2:
        assert "intake.json" in str(parts)
        return [dict(call("write_file", {"path": "hello.txt", "content": "hello"}, 1),
                     thoughtSignature="c2ln"), call("find_app_tools", {"query": "lookup"}, 2)]
    assert any(p.get("thoughtSignature") == "c2ln" for turn in history for p in turn["parts"])
    responses = [p["functionResponse"] for p in parts]
    if n == 3:
        assert [r["id"] for r in responses] == ["1", "2"]
        assert "wrote 5 bytes" in str(responses[0])
        assert responses[1]["response"]["tools"][0]["name"] == "lookup"
        return [call("call_app_tool", {"server": "lab", "tool": "lookup",
                                       "arguments_json": '{"code":7}'}, 3),
                call("exec", {"command": "forbidden"}, 4)]
    if n == 4:
        assert "test-lookup-result" in str(responses[0])
        assert "unknown tool" in responses[1]["response"]["error"]
        return [call("workflow_proceed", {"to_step":"9"}, 5)]
    if n == 5:
        assert "no transition" in str(responses[0])
        return [call("workflow_proceed", {"to_step":"1","prev_step_summary":"checked"}, 6)]
    if n == 6:
        assert "[final]" in str(responses[0])
        return [call("workflow_finish", {"summary":"verified"}, 7)]
    assert n == 7 and "Workflow finished" in str(responses[0])
    return [{"text": '{"paths":["hello.txt"],"summary":"verified"}'}]


async def test(binary, interpreter):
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
            parts = model_step(count, body)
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
                        assert m["final_message"] == "verified"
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
                    elif kind == "exec" and m["command"].startswith("mktemp -d /tmp/rivet-intake."):
                        fields = {"exit_code":0,"output":"/tmp/rivet-intake.fixture"}
                    elif kind == "exec" and m["command"] == "ls /work":
                        fields = {"exit_code":0,"output":"source.txt"}
                    elif kind == "read_file":
                        assert m["path"] == "/work/source.txt"
                        fields = {"size":17,"content_b64":base64.b64encode(b"engineering input").decode()}
                    elif kind == "write_file" and m["path"].startswith("/tmp/rivet-intake.fixture/"):
                        actions.append(Path(m["path"]).name)
                        intake_bytes = base64.b64decode(m["content_b64"])
                        fields = {"size":len(intake_bytes)}
                    elif kind == "exec" and "RIVET_INTAKE" in m["command"]:
                        assert actions == ["intake.json"]
                        pkg = ROOT / "vendor/github.com/zhhrozhh/rivet-ple-workflows"
                        schema = json.loads((pkg/"intake.schema.json").read_text())
                        with tempfile.TemporaryDirectory() as td:
                            scratch = Path(td)/"scratch"
                            scratch.mkdir()
                            project = Path(td)/"work"
                            project.mkdir()
                            (project/"source.txt").write_text("engineering input")
                            (scratch/"intake.json").write_text(intake_bytes.decode().replace("/work",str(project)))
                            inspect = runpy.run_path(str(pkg/"check_intake.py"))["inspect"]
                            result = inspect(scratch, schema)
                            assert result["issues"] == [], result
                            fields = {"exit_code":0,"output":json.dumps(result)}
                    elif kind == "write_file":
                        assert m["path"] == "/work/hello.txt" and base64.b64decode(m["content_b64"]) == b"hello"
                        actions.append("write")
                        fields = {"size":5}
                    else:
                        assert kind == "exec" and "RIVET_CHECK" in m["command"]
                        actions.append("validate")
                        fields = {"output":"[]","exit_code":0}
                    await ws.send(json.dumps({"type":"result","id":m["id"],"ok":True,**fields}))
                assert count == usage == 13 and actions == ["intake.json","write","app","validate"]
        finally:
            p.terminate()
            await p.wait()


if __name__ == "__main__":
    import subprocess
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "harness"
        subprocess.run(["go","build","-mod=vendor","-o",binary,"./cmd/ple-harness"],
                       cwd=ROOT, env={**os.environ,"GOWORK":"off"}, check=True)
        asyncio.run(test(binary, sys.executable))
    print("PASS native Gemini function calls, PLE file and MCP results, usage, and allowlist")
