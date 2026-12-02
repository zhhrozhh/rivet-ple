"""Exercise the read-only image MCP and bridge staging without a model subscription."""
import asyncio
import base64
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from preview_mcp import with_images
from visual_review import prepare_views
import pymupdf


async def main():
    with tempfile.TemporaryDirectory() as root:
        home = Path(root)
        config = home / ".gemini/config/mcp_config.json"
        config.parent.mkdir(parents=True)
        config.write_text('{"mcpServers":{}}')
        document = home / "doc.pdf"
        with pymupdf.open() as doc:
            doc.new_page().insert_text((72,72), "Render check")
            doc.save(document)

        class Session:
            async def exec(self, command):
                result = subprocess.run(["sh", "-c", command], capture_output=True, text=True)
                return {"exit_code":result.returncode,"output":result.stdout}
            async def read_result(self,path):
                data = Path(path).read_bytes()
                return {"ok":True,"size":len(data),"content_b64":base64.b64encode(data).decode()}
            async def write_file(self,path,data):
                Path(path).write_bytes(data.encode() if isinstance(data,str) else data)

        manifest = await prepare_views(Session(), str(document), str(home/"views"))
        view, = manifest["views"]
        png = Path(view["path"]).read_bytes()
        assert png.startswith(b"\x89PNG")
        async def turn(*args, **kwargs):
            server = json.loads(config.read_text())["mcpServers"]["preview"]
            requests = [{"id":1,"method":"tools/list"},{"id":2,"method":"tools/call","params":{"name":"image","arguments":{"index":0}}}]
            proc = subprocess.run([server["command"],*server["args"]], input="".join(json.dumps(r)+"\n" for r in requests),
                                  capture_output=True, text=True, env={**os.environ,**server.get("env",{})},check=True)
            results = {r["id"]:r["result"] for r in map(json.loads,proc.stdout.splitlines())}
            assert [t["name"] for t in results[1]["tools"]] == ["image"]
            assert base64.b64decode(results[2]["content"][0]["data"]) == png
            return "retrieved"

        runner = SimpleNamespace(home=home,turn=turn)
        images = [base64.b64encode(png).decode()]
        assert await with_images(runner,"test",images) == "retrieved"
        runner.turn = lambda *a,**k: asyncio.sleep(0,result="ignored")
        try:
            await with_images(runner,"test",images)
        except RuntimeError as e:
            assert "did not retrieve" in str(e)
        else:
            raise AssertionError("accepted an unread image")
        assert json.loads(config.read_text()) == {"mcpServers":{}}
    print("PASS visual staging, PNG transfer, missing receipt and MCP cleanup")


if __name__ == "__main__":
    asyncio.run(main())
