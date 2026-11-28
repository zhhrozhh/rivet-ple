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
    def __init__(self, session, relay, home):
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
        argv = [agy.AGY, *args, "--agent", agent, "--model", agy.model_slug(),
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
        agy.AGY = shutil.which("agy")
        if not agy.AGY:
            raise RuntimeError("agy executable missing")
        agy.SETTINGS.pop("modelProvider", None)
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
                await agy.configure(session, relay, home)
                config = home / ".gemini" / "config"
                mcp = config / "mcp_config.json"
                enabled = mcp.read_bytes()
                (config / "agents" / "router.md").write_text(
                    "---\nname: router\ndescription: Selects a workflow.\ntools: []\n---\n"
                    "# System Prompt\nClassify the input and return the requested JSON."
                )
                runner = TaskRunner(session, relay, home)
                while req := await requests.get():
                    try:
                        if req["op"] == "turn":
                            turn = req["args"]
                            mcp.write_bytes(enabled if turn["tools"] else b'{"mcpServers":{}}')
                            value = await runner.turn(
                                turn["prompt"], agent="task-agent" if turn["tools"] else "router",
                                reserve=turn["reserve"], max_seconds=turn.get("timeout"),
                            )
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
