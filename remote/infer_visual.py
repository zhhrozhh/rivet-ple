"""t3 inference entrypoint. Run the installed restricted text runner for ordinary turns."""
import base64
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parent
req = json.load(sys.stdin)
argv = req["argv"]
images = req.get("images", [])

allowed = {"--agent":{"task-agent","router"}, "--output-format":{"stream-json"},
           "--effort":{"low","medium","high","xhigh"}, "--model":{"gemini-4-neon-"+level for level in ("low","medium","high","xhigh")}, "--conversation":None}
import re
i = 0
while i < len(argv):
    key = argv[i]
    i += 1
    if key == "--dangerously-skip-permissions":
        continue
    if key not in allowed or i >= len(argv):
        sys.exit("invalid agy option")
    value = argv[i]
    if allowed[key] is None:
        if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}", value):
            sys.exit("invalid model or conversation")
    elif value not in allowed[key]:
        sys.exit("invalid agy option value")
    i += 1
if "--agent" not in argv or "--model" not in argv:
    sys.exit("missing agent or model")
if not images:
    msg = {"event":"user","message":{"role":"user","content":req["prompt"]}}
    sys.exit(subprocess.run([str(Path.home()/".local/bin/agy"),"--input-format","stream-json","-p=",*argv],
                            input=(json.dumps(msg)+"\n").encode(),cwd=root/"work",
                            env={**os.environ,"HOME":str(root),"AGY_CLI_DISABLE_AUTO_UPDATE":"true"}).returncode)
with tempfile.TemporaryDirectory(prefix="rivet-visual-",dir=root) as temp:
    home = Path(temp)
    gemini = home/".gemini"
    config = gemini/"config"
    config.mkdir(parents=True)
    for entry in (root/".gemini").iterdir():
        if entry.name != "config":
            (gemini/entry.name).symlink_to(entry.resolve())
    (config/"agents").symlink_to(root/".gemini/config/agents")
    for i, data in enumerate(images):
        if not base64.b64decode(data, validate=True).startswith(b"\x89PNG\r\n\x1a\n"):
            sys.exit("expected a PNG")
        (home/f"{i}.b64").write_text(data)
    server = {"command":sys.executable,"args":[str(root/"preview_server.py"),temp],"tools":{"image":{"eager":True}}}
    (config/"mcp_config.json").write_text(json.dumps({"mcpServers":{"preview":server}}))
    msg = {"event":"user","message":{"role":"user","content":req["prompt"]}}
    result = subprocess.run([str(Path.home()/".local/bin/agy"),"--input-format","stream-json","-p=",*argv],
                            input=(json.dumps(msg)+"\n").encode(),cwd=root/"work",
                            env={**os.environ,"HOME":temp,"AGY_CLI_DISABLE_AUTO_UPDATE":"true"})
    if result.returncode or not all((home/f"{i}.seen").exists() for i in range(len(images))):
        sys.exit("remote agy failed to retrieve every authorized preview")
