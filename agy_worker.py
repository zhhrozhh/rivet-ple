"""Run isolated agy calls and bridge their tools to the parent Go process."""
import asyncio
import json
import os
from pathlib import Path
import shutil
import signal
import sys
import tempfile
import time

import agy_runner as agy
import taskbridge

class TaskRunner:
    def __init__(self, session, relay, home, agy_path):
        self.agy_path = agy_path
        self.session = session
        self.relay = relay
        self.home = home
        self.conversation = None
        self.turn_number = 0

    async def turn(self, prompt, *, agent="task-agent", reserve=30, max_seconds=None):
        started = time.monotonic()
        self.turn_number += 1
        stream = self.home / f"turn-{self.turn_number}.jsonl"
        args, standard_input = agy.prompt_input(prompt)
        argv = [self.agy_path, *args, "--agent", agent, "--model", os.environ["AGY_MODEL"],
                "--output-format", "stream-json", "--dangerously-skip-permissions"]
        if agent == "task-agent" and self.conversation:
            argv.extend(("--conversation", self.conversation))
        if max_seconds is not None:
            argv.extend(("--print-timeout", f"{max_seconds}s"))
        with stream.open("wb") as events:
            async def capture(line):
                events.write(line + b"\n")

            result = await taskbridge.run_process(
                argv, self.session, cwd=str(self.home / "workspace"),
                env=self.relay.env({**os.environ, "HOME": str(self.home),
                                    "AGY_CLI_DISABLE_AUTO_UPDATE": "true"}),
                stdin=standard_input, on_line=capture, stop_before_sec=reserve,
                log_prefix="agy: ",
            )
        report = agy.read_stream(stream)
        if agent == "task-agent":
            self.conversation = report["conversation"] or self.conversation
        usage = report["usage"]
        if usage:
            cached = usage.get("cache_read_tokens", 0)
            await self.session.usage(
                os.environ["MODEL_NAME"], usage.get("input_tokens", 0) + cached,
                usage.get("output_tokens", 0), cached,
            )
        await self.session.log(json.dumps({
            "turn": self.turn_number, "agent": agent, "status": report["status"],
            "exit_code": result.code, "seconds": round(time.monotonic() - started, 2),
            "usage": usage, "tools": dict(report["tools"]),
        }))
        return agy.final_message([report])


def emit(message):
    print(json.dumps(message), flush=True)


class Transport:
    async def send(self, frame):
        emit({"frame": json.loads(frame)})


async def main():
    asyncio.get_running_loop().add_signal_handler(signal.SIGTERM, asyncio.current_task().cancel)
    stream = asyncio.StreamReader(limit=32 * 1024 * 1024)
    await asyncio.get_running_loop().connect_read_pipe(
        lambda: asyncio.StreamReaderProtocol(stream), sys.stdin.buffer
    )
    session = taskbridge.Session(Transport(), json.loads(await stream.readline()))
    if os.environ.get("RIVET_SUBSCRIPTION") == "1":
        agy_path = shutil.which("agy")
        if not agy_path:
            raise RuntimeError("agy executable missing")
    requests = asyncio.Queue()

    async def read():
        while line := await stream.readline():
            msg = json.loads(line)
            if "frame" in msg:
                frame = msg["frame"]
                waiter = session._waiting.get(frame.get("id"))
                if waiter is not None and not waiter.done():
                    waiter.set_result(frame)
            else:
                await requests.put(msg)
        session.cancelled.set()
        await requests.put(None)

    reader = asyncio.create_task(read())
    try:
        with tempfile.TemporaryDirectory(prefix="rivet-") as scratch:
            home = Path(scratch)
            async with taskbridge.Relay(session) as relay:
                os.environ.update(TASK_RELAY_URL=relay.url, TASK_WORKDIR=session.workdir)
                import task_mcp
                catalog = list(task_mcp.TOOLS)
                apps = {}
                for server in session.mcp_servers:
                    client = taskbridge.MCPClient(session, server["url"], client="rivet")
                    try:
                        await client.initialize()
                        tools = await client.list_tools()
                    except Exception as exc:
                        await session.log(f"MCP discovery failed for {server['name']}: {exc}")
                        continue
                    apps[server["name"]] = (client, {t["name"]: t for t in tools})
                if apps:
                    for name, description, props in [
                        ("find_app_tools", "Search task MCP tool names and descriptions. Use offset to page through available schemas.", {"query": "string", "offset": "integer"}),
                        ("call_app_tool", "Call a discovered task MCP tool. Supply arguments_json as a JSON object encoded as a string.", {"server": "string", "tool": "string", "arguments_json": "string"}),
                    ]:
                        catalog.append({"name": name, "description": description, "inputSchema": {
                            "type": "object", "properties": {k: {"type": v} for k, v in props.items()},
                            "required": list(props) if name == "call_app_tool" else [],
                        }})
                if os.environ.get("RIVET_SUBSCRIPTION") == "1":
                    config = home / ".gemini" / "config"
                    (config / "agents").mkdir(parents=True)
                    (config / "mcp_config.json").write_text('{"mcpServers":{}}')
                    for name in ("router", "task-agent"):
                        (config / "agents" / f"{name}.md").write_text(
                            f"---\nname: {name}\ndescription: Returns model decisions.\ntools: []\n---\n"
                            "# System Prompt\nRespond to the supplied prompt. All external actions are handled by the caller."
                        )
                    settings = home / ".gemini" / "antigravity-cli" / "settings.json"
                    settings.parent.mkdir()
                    settings.write_text(json.dumps(agy.SETTINGS))
                    (home / "workspace").mkdir()
                    runner = TaskRunner(session, relay, home, agy_path)
                while req := await requests.get():
                    try:
                        args = req["args"]
                        if req["op"] == "catalog":
                            value = [{"name": t["name"], "description": t["description"],
                                      "parametersJsonSchema": t["inputSchema"]} for t in catalog]
                        elif req["op"] == "model":
                            if args.get("require_resume"):
                                if not runner.conversation:
                                    raise ValueError("Cannot correct the response without its agy conversation ID")
                                await session.log("Retrying malformed tool batch in the same agy conversation")
                            value = await runner.turn(args["prompt"], agent=args["agent"], reserve=0)
                        elif req["op"] == "tool":
                            name, params = args["name"], args.get("args") or {}
                            if name in task_mcp.HANDLERS:
                                value = {"content": await asyncio.to_thread(task_mcp.HANDLERS[name], **params)}
                            elif name == "find_app_tools":
                                query = params.get("query", "").casefold()
                                offset = max(0, params.get("offset", 0))
                                matches = [{"server": server, **tool} for server, (_, tools) in apps.items()
                                           for tool in tools.values() if query in
                                           (server + " " + tool["name"] + " " + tool.get("description", "")).casefold()]
                                value = {"tools": matches[offset:offset+10], "total": len(matches)}
                            elif name == "call_app_tool":
                                client, tools = apps[params["server"]]
                                tool = tools[params["tool"]]
                                arguments = json.loads(params["arguments_json"])
                                if not isinstance(arguments, dict):
                                    raise ValueError("arguments_json must encode an object")
                                value = await client.call_tool(tool["name"], arguments)
                            else:
                                raise ValueError(f"unknown tool {name}")
                        elif req["op"] == "exec":
                            value = await session.exec(**req["args"])
                        else:
                            raise ValueError("unknown host operation")
                        emit({"value": value})
                    except Exception as exc:
                        emit({"error": str(exc)})
    finally:
        reader.cancel()


if __name__ == "__main__":
    try:
        asyncio.run(main())
    except asyncio.CancelledError:
        pass
