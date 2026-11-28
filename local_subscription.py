"""Launch the same Go entrypoint on loopback using the local agy login."""
import argparse
import os
from pathlib import Path
import sys

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--port", type=int, default=8765)
parser.add_argument("--model", default="gemini-3.8-flash-high")
args = parser.parse_args()
os.chdir(Path(__file__).resolve().parent)
os.environ.update(RIVET_SUBSCRIPTION="1", AGY_MODEL=args.model, MODEL_NAME=args.model)
# Build before exec so the evaluator can terminate the actual server process.
import subprocess
import tempfile

with tempfile.TemporaryDirectory() as build:
    binary = Path(build) / "ple-harness"
    subprocess.run(["go", "build", "-mod=vendor", "-o", binary, "./cmd/ple-harness"], check=True, env={**os.environ, "GOWORK": "off"})
    fd = os.open(binary, os.O_RDONLY)
    os.set_inheritable(fd, True)
os.execve(fd, ["ple-harness", "-listen", f"127.0.0.1:{args.port}", "-python", sys.executable], os.environ)
