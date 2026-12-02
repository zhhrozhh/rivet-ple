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
    # Preparation runs before the tool-free router. Make the fixture inspect an
    # input, write both handoff files and advance the real workflow controls.
    source_path = str(project / "source.txt")
    def read_sources():
        return call("read_citation_context", {}, 41)
    def assess_sources():
        assert "engineering input" in str(parts) and "Write hello.txt" in str(parts)
        return call("assess_citation_context", {"reviews":[{"index":0,"status":"supported","reason":"The instruction requests hello.txt."},
                    {"index":1,"status":"supported","reason":"The indexed source contains this text."}]},42)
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
        declarations = body["tools"][0]["functionDeclarations"]
        assert "task_summary" in next(t for t in declarations if t["name"] == "save_intake")["parametersJsonSchema"]["required"]
        return [call("save_intake", {"schema_version":"1.0"}, 16)]
    if n == 6:
        assert "$.task_summary: missing" in str(parts)
        source = {"path":source_path,"summary":"engineering input","status":"inspected",
                  "importance":"high","reason":"task source","use":"deliverable","evidence":"line 1"}
        index = {"scope":"listed /work", "roots":[str(project)], "files":[source]}
        source["role"] = "input"
        report = {"schema_version":"1.1", "task_summary":"Use the indexed engineering input.",
                  "objectives":["Write hello.txt"],"deliverables":[{"target":"hello.txt","format":"text",
                  "acceptance_checks":["contains hello"]}], "constraints":[], "notes":[], "open_issues":[],
                  "task_plan":[{"action":"Write file","inputs":[source_path],"expected_result":"hello.txt"}],
                  "file_catalog":index, "references":[
                      {"claims":["/task_summary","/objectives/0","/deliverables/0","/task_plan/0"],
                       "source":"instruction.md","locator":"line:1","quote":"Write hello.txt"},
                      {"claims":["/file_catalog/files/0/summary"],"source":source_path,"locator":"line:1","quote":"engineering input"}]}
        return [call("save_intake", report,17),
                call("workflow_finish", {"summary":"inputs indexed"},18)]
    if n == 7:
        assert "intake.json" in str(parts)
        return [{"text":"Intake completed."}]
    if n == 8:
        assert "save_task_plan" in str(body["tools"]) and "Compile the validated intake" in str(parts)
        return [read_sources(),call("workflow_proceed", {"to_step":"1"}, 19)]
    if n == 9:
        return [assess_sources(),call("workflow_proceed", {"to_step":"2"}, 20)]
    if n in (10, 11):
        task = {"id":"write", "title":"Write", "goal":"Create hello.txt", "worker":"general",
                "milestone":"baseline", "sources":[source_path], "inputs":[], "after":[],
                "apps":["lab"], "requirements":[], "outputs":[{"id":"letter", "filename":"hello.txt",
                "format":"text", "contract":"UTF-8 greeting", "delivers":["hello.txt"]}],
                "checks":[{"output":"letter","method":"Read contents","basis":"Instruction",
                "pass_condition":"Text equals hello","rule":{"operation":"other","applies_to":"letter","unit":"text","stated_requirement":"Write hello.txt","relation":"equals hello","basis_kind":"derived","assumptions":["fixture defines greeting"],"boundary_example":"empty file fails","reference_indices":["0"]}}]}
        if n == 10:
            task["inputs"] = ["absent"]
        else:
            assert "unknown input artifacts" in str(parts)
        calls = [call("save_task_plan", {"schema_version":"1.2","tasks":[task]}, 21)]
        if n == 11:
            calls.append(call("workflow_finish", {"summary":"planned"}, 22))
        return calls
    if n == 12:
        assert "task_plan.json" in str(parts)
        return [{"text":"Plan completed."}]
    if n == 13:
        assert len(history) == 1 and "save_task_review" in str(body["tools"])
        assert "task_plan.json" in str(parts) and "intake.json" in str(parts)
        return [read_sources(),call("workflow_proceed", {"to_step":"1"}, 23)]
    if n in (14,15):
        return ([assess_sources()] if n==14 else [])+[call("workflow_proceed", {"to_step":str(n-12)}, n+10)]
    if n in (16,17):
        if n == 17:
            assert "reviewed_tasks must list each task" in str(parts)
        report = {"schema_version":"1.0","reviewed_tasks":["absent" if n==16 else "write"],
                  "issues":[], "limitations":[]}
        calls = [call("save_task_review",report,26)]
        if n == 17:
            calls.append(call("workflow_finish",{"summary":"audited"},27))
        return calls
    if n == 18:
        assert "task_review.json" in str(parts)
        return [{"text":"Reviewed."}]
    if n == 19:
        assert len(history) == 1 and "save_final_task_plan" in str(body["tools"])
        return [call("stage_final_batch", {"batch_id":"empty","decisions":[],"edits":[]}, 41),call("workflow_proceed", {"to_step":"1"}, 28)]
    if n in (20,21):
        return [call("workflow_proceed", {"to_step":str(n-18)}, n+10)]
    if n == 22:
        return [call("save_final_task_plan", {}, 32),
                call("workflow_finish", {"summary":"Finalized"},33)]
    if n == 23:
        assert "final_task_plan.json" in str(parts)
        return [{"text":"Finalized."}]
    script_path=str(project.parent/"acceptance/write/check.py")
    if n==24:
        return [call("shell",{"command":"mkdir -p -- "+str(Path(script_path).parent)},43)]
    if n==25:
        return [call("write_file",{"path":script_path,"content":"def check(outputs):\n    return [] if outputs['letter'].read_text() == 'hello' else ['wrong greeting']\ndef make_fixture(outputs, valid):\n    outputs['letter'].write_text('hello' if valid else 'bye')\n    return 'wrong greeting'\n"},44)]
    if n==26:
        return [call("save_acceptance_plan",{"schema_version":"1.0","tasks":[{"id":"write","checks":[{"index":"0","manual":"Inspect text","scripts":[script_path]}]}]},45),call("workflow_finish",{"summary":"saved"},46)]
    if n==27:
        return [{"text":"Acceptance tests written."}]
    n -= 26
    dest = str(project.parent / "tasks/write/hello.txt")
    if n == 8:
        assert len(history) == 1 and "independent verifier" in str(parts)
        return [call("run_check", {"index":0,"command":f'test "$(cat {dest})" = hello'}, 8)]
    if n == 9:
        assert "exit_code" in str(parts)
        return [{"text": '{"passed":true,"evidence":"read file, value hello"}'}]
    names = {t["name"] for t in body["tools"][0]["functionDeclarations"]}
    assert {"shell", "write_file", "read_file", "edit_file", "find_app_tools", "call_app_tool",
            "workflow_proceed", "workflow_finish","report_upstream_issue","read_context_view"} == names
    if n == 2:
        assert len(history) == 1 and "verified_input_artifacts" in str(parts) and dest in str(parts)
        return [dict(call("write_file", {"path": dest, "content": "hello"}, 1),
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
                        assert json.loads(m["final_message"])["write"]["state"] == "succeeded"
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
                        fields = {"exit_code":0,"output":str(scratch)}
                    elif kind == "exec" and m["command"].startswith("mkdir -p -- "):
                        subprocess.run(["sh","-c",m["command"]],check=True)
                        fields = {"exit_code":0,"output":""}
                    elif kind == "exec" and m["command"] == "ls /work":
                        fields = {"exit_code":0,"output":"source.txt"}
                    elif kind == "read_file":
                        if m["path"] == "/work/source.txt":
                            data = b"engineering input"
                        else:
                            assert Path(m["path"]) in (scratch / "intake.json", scratch / "final_task_plan.json",scratch/"acceptance-write.json")
                            data = Path(m["path"]).read_bytes()
                        fields = {"size":len(data),"content_b64":base64.b64encode(data).decode()}
                    elif kind == "exec" and m["command"].startswith("python3 -c ") and "hashlib.sha256" in m["command"]:
                        fields = {"exit_code":0,"output":subprocess.check_output(["bash","-c",m["command"]],text=True)}
                    elif kind=="exec" and any(marker in m["command"] for marker in ("RIVET_SOURCE","RIVET_VIEW","RIVET_STAGE","PYTHONOPTIMIZE=")):
                        cmd=subprocess.run(["sh","-c",m["command"]],capture_output=True,text=True)
                        fields={"exit_code":cmd.returncode,"output":cmd.stdout+cmd.stderr}
                    elif kind == "exec" and any(marker in m["command"] for marker in ("RIVET_INTAKE","RIVET_COMMIT")):
                        out = subprocess.check_output(["bash","-c",m["command"]], text=True)
                        receipt = json.loads(out)
                        planning = "def prepare_plan" in m["command"]
                        reviewing = "def validate_review" in m["command"]
                        finalizing = "def finalize(submission" in m["command"]
                        target = scratch / ("acceptance-write.json" if "expected_graph_hash =" in m["command"] else "final_task_plan.json" if finalizing else "task_review.json" if reviewing else "task_plan.json" if planning else "intake.json")
                        if receipt["ok"]:
                            assert receipt["path"] == str(target)
                            saved = json.loads(target.read_text())
                            if target.name=="acceptance-write.json":
                                assert saved["auto_verification_scripts"]
                            elif finalizing:
                                assert saved["tasks"] == json.loads((scratch / "task_plan.json").read_text())["tasks"]
                            elif reviewing:
                                assert len(saved["plan_sha256"]) == 64 and saved["issues"] == []
                            elif planning:
                                task = saved["tasks"][0]
                                assert task["depends_on"] == [] and task["exclusive_locks"] == ["app:lab","publication"]
                            else:
                                assert saved["task_summary"] == "Use the indexed engineering input."
                            actions.append(target.name)
                        else:
                            assert not target.exists()
                            actions.append("rejected")
                        fields = {"exit_code":0,"output":out}
                    elif kind == "write_file":
                        dest = Path(m["path"])
                        if dest == scratch/"acceptance/write/check.py":
                            dest.write_bytes(base64.b64decode(m["content_b64"]))
                            await ws.send(json.dumps({"type":"result","id":m["id"],"ok":True,"size":dest.stat().st_size}))
                            continue
                        assert dest == scratch / "tasks/write/hello.txt"
                        assert m["path"] == str(dest) and base64.b64decode(m["content_b64"]) == b"hello"
                        assert dest.parent.is_dir()
                        dest.write_text("hello")
                        actions.append("write")
                        fields = {"size":5}
                    else:
                        assert kind == "exec"
                        if "RIVET_CHECK" in m["command"]:
                            actions.append("validate")
                        else:
                            assert m["command"].startswith('test "$(cat ')
                            actions.append("run_check")
                        cmd = subprocess.run(["sh","-c",m["command"]],capture_output=True,text=True)
                        fields = {"exit_code":cmd.returncode,"output":cmd.stdout}
                    await ws.send(json.dumps({"type":"result","id":m["id"],"ok":True,**fields}))
                assert count == usage == 35 and actions == ["rejected","intake.json","rejected","task_plan.json","rejected","task_review.json","final_task_plan.json","acceptance-write.json","write","app","validate","run_check"]
        finally:
            p.terminate()
            await p.wait()


if __name__ == "__main__":
    import subprocess
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "harness"
        subprocess.run(["go","build","-mod=vendor","-o",binary,"./cmd/ple-harness"],
                       cwd=ROOT, env={**os.environ,"GOWORK":"off"}, check=True)
        with tempfile.TemporaryDirectory(prefix="rivet-intake.",dir="/tmp") as scratch:
            asyncio.run(test(binary, sys.executable, Path(scratch)))
    print("PASS native Gemini function calls, PLE file and MCP results, usage, and allowlist")
