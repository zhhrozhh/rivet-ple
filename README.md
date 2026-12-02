# Rivet PLE

The harness opens one model session per PLE task. The agent reads the supplied `instruction.md`, states an ordered plan, then uses the same conversation and tool catalog to produce the requested files or app changes. The workflow prompts it to deliver a complete usable version early and check the actual outputs before finishing.

The submission vendors its Go dependencies for standalone builds. Gemini, agy and the local Claude CLI adapter all pass model tool requests to the Go engine. The Python bridge forwards task-container operations and MCP requests. A request ID correlates each response to the originating call.

Edit `delivery/single-session/flow.md` in rivet-ple-workflows to change the planning or execution prompts. The harness vendors the workflow for standalone builds.

## Run with the official PLE kit

Use the PLE checkout alongside this repository. The submission defaults to the sponsored Gemini 3.8 Flash model and the native Gemini function-calling adapter.

- **Vertex AI**. Start the PLE model proxy with your Vertex AI project and local credentials. Export its `MODEL_PROXY_URL` and `MODEL_PROXY_KEY`, then run the command below from the PLE checkout.
- **Gemini API key**. Use a separate local checkout or copy of the entry and set its `model_api` to `gemini/<your-model>`. Export `GEMINI_API_KEY` in the environment and point the command to that copy.
- **Official evaluation**. The evaluator injects credentials for the declared sponsored model.

```sh
uv run python eval/run.py ../rivet-ple --tasks wind-diaphragm-shear
```

## Local subscription

Run `python local_subscription.py --provider agy --model <model> --port 8765` in the harness directory. Pass `--training` to retain the session for post-run learning. Set `RIVET_RUNS_DIR` and `RIVET_LESSONS_DIR` to persistent directories when running in a disposable container.

### Post-run learning

A main run with `RIVET_TRAINING=true` creates a private archive under
`RIVET_RUNS_DIR` (default `~/.cache/rivet/training-runs`). The harness logs its
directory. Persist this directory and the lesson store when running in a
disposable container. Successful delivery writes `completed.json`. A main run that exits with failure,
cancellation or timeout records its outcome in `terminal.json`. Learning from a
failed terminal run additionally requires official feedback JSON with
`measured: true`, a numerical score and evaluation status. Active runs are ineligible. The archive
contains task-specific prompts, tool results and model decisions. Native image
previews are represented by their attachment receipts.

Run the retrospective explicitly from the harness directory after obtaining a
reference answer, score breakdown or comments. Supply feedback as free-form
UTF-8 text on stdin or as a file, without a required schema. Text PDFs use
`pdftotext`. For other binary formats, pass `-decoder PROGRAM`; the program
receives the filename and writes its interpretation to stdout (including any
visual observations needed to interpret a drawing or scan).

```sh
RIVET_TRAINING=true RIVET_SUBSCRIPTION=1 ple-harness learning \
  -run "$RUN_DIR" -feedback feedback.md
```

The command uses the configured Gemini API client, Claude CLI, or agy
subscription. Set `RIVET_AGY_BIN` to the remote agy wrapper for t3. The
retrospective reads all archived sessions, compares feedback with the run,
and writes a private evidence report in the archive. Only substantiated causes
can generate shared task lessons. Both rework and retrospective lessons undergo
an abstraction check before publication. Reports about the particular task
remain in the private archive.
