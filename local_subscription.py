"""Launch the same Go entrypoint on loopback using a local model subscription."""
import argparse
import os
from pathlib import Path
import sys

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--port", type=int, default=8765)
parser.add_argument("--provider", choices=("agy", "claude-cli"), default="agy")
parser.add_argument("--model")
parser.add_argument("--training", action="store_true", help="Persist abstract lessons after each review")
parser.add_argument("--fast", action="store_true", help="Focus reviews on recurring errors")
parser.add_argument("--lessons-dir", type=Path, help="Persistent directory for review lessons")
args = parser.parse_args()
if args.training:
    os.environ["RIVET_TRAINING"] = "true"
if args.fast:
    os.environ["RIVET_FAST"] = "true"
if args.lessons_dir:
    os.environ["RIVET_LESSONS_DIR"] = str(args.lessons_dir.resolve())
os.chdir(Path(__file__).resolve().parent)
if args.provider == "claude-cli":
    os.environ.update(RIVET_LOCAL_PROVIDER="claude-cli", RIVET_SUBSCRIPTION="0")
    if args.model:
        os.environ["RIVET_CLAUDE_MODEL"] = args.model
else:
    os.environ.pop("RIVET_LOCAL_PROVIDER", None)
    model = args.model or "gemini-3.8-flash-high"
    os.environ.update(RIVET_SUBSCRIPTION="1", AGY_MODEL=model, MODEL_NAME=model)
# Build before exec so the evaluator can terminate the actual server process.
import subprocess
import tempfile

with tempfile.TemporaryDirectory() as build:
    binary = Path(build) / "ple-harness"
    subprocess.run(["go", "build", "-mod=vendor", "-o", binary, "./cmd/ple-harness"], check=True, env={**os.environ, "GOWORK": "off"})
    fd = os.open(binary, os.O_RDONLY)
    os.set_inheritable(fd, True)
os.execve(fd, ["ple-harness", "-listen", f"127.0.0.1:{args.port}", "-python", sys.executable], os.environ)
