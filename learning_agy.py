"""One tool-free post-run review request using the selected agy executable."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

import agy_runner

def main():
    executable = shutil.which(os.environ.get("RIVET_AGY_BIN", "agy"))
    if not executable:
        raise SystemExit("agy executable unavailable")
    args, payload = agy_runner.prompt_input(sys.stdin.read())
    with tempfile.TemporaryDirectory(prefix="rivet-learning-agy-") as temp:
        home = Path(temp)
        config = home / ".gemini" / "config"
        (config / "agents").mkdir(parents=True)
        (config / "agents/task-agent.md").write_text(
            "---\nname: task-agent\ndescription: Reviews supplied evidence.\ntools: []\n---\n"
            "# System Prompt\nAnalyze only the supplied data. Return the requested JSON.")
        (config / "mcp_config.json").write_text('{"mcpServers":{}}')
        settings = home / ".gemini/antigravity-cli/settings.json"
        settings.parent.mkdir()
        settings.write_text(json.dumps(agy_runner.SETTINGS))
        workspace = home / "workspace"
        workspace.mkdir()
        stream = home / "events.jsonl"
        with stream.open("wb") as out:
            subprocess.run([executable, *args, "--agent", "task-agent", "--model",
                            os.environ.get("AGY_MODEL","gemini-4-neon-xhigh"),
                            "--output-format","stream-json"], cwd=workspace,
                           env={**os.environ, "HOME":temp,"AGY_CLI_DISABLE_AUTO_UPDATE":"true"},
                           stdout=out,input=payload,check=True)
        print(agy_runner.final_message([agy_runner.read_stream(stream)]))

if __name__ == "__main__":
    main()
