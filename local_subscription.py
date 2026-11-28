"""Start Rivet on loopback with the installed agy CLI and its local login."""
import argparse
import asyncio
import os
import shutil

import agy_runner
import serve
import taskbridge


async def run(port):
    async def handle(socket):
        await taskbridge._session(socket, serve.solve)

    async with taskbridge._ws_serve(
        handle, "127.0.0.1", port, max_size=taskbridge.MAX_FRAME, ping_interval=None
    ):
        print(f"Rivet listening on ws://127.0.0.1:{port}", flush=True)
        await asyncio.Future()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=8765)
    parser.add_argument("--model", default="gemini-3.8-flash-high")
    args = parser.parse_args()
    agy_runner.AGY = shutil.which("agy")
    if not agy_runner.AGY:
        parser.error("Install agy and sign in before running this command.")
    agy_runner.SETTINGS.pop("modelProvider")
    os.environ["AGY_MODEL"] = args.model
    os.environ["MODEL_NAME"] = args.model
    asyncio.run(run(args.port))
