"""Serve only the PNGs approved by the current verifier turn."""
import json
from pathlib import Path
import sys
import tempfile


async def with_images(runner, prompt, images):
    config = runner.home / ".gemini/config/mcp_config.json"
    original = config.read_bytes()
    with tempfile.TemporaryDirectory(dir=runner.home) as tmp:
        folder = Path(tmp)
        for index, data in enumerate(images):
            (folder / f"{index}.b64").write_text(data)
        server = {"command": sys.executable, "args": [str(Path(__file__).resolve().parent / "remote" / "preview_server.py"), tmp],
                  "tools":{"image":{"eager":True}}}
        runner.turn_env = {"RIVET_PREVIEW_FOLDER":tmp}
        try:
            config.write_text(json.dumps({"mcpServers":{"preview":server}}))
            answer = await runner.turn(prompt + f"\nUse mcp_preview_image for each attached image index (0 through {len(images)-1}) before responding.",
                                       agent="task-agent", reserve=0)
            if any(not (folder / f"{i}.seen").exists() for i in range(len(images))):
                raise RuntimeError("agy did not retrieve all preview images; verify that its CLI and preview MCP share the inference host")
            return answer
        finally:
            runner.turn_env = {}
            config.write_bytes(original)
