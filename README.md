# Rivet PLE

A single-task harness for Physical-Engineering’s Last Exam. A tool-free Gemini turn selects a Markdown workflow from the task instruction and available apps. The Go engine sends the task-scoped function catalog, dispatches model tool requests, and returns each result to the model. Afterward, the harness reopens the declared files in the task container and can run one repair turn before returning the handoff to PLE.

The Go entrypoint in `cmd/ple-harness` serves the PLE WebSocket and registers the separately versioned `rivet-ple-workflows` module with `rivet-engine`. The engine routes tasks and advances workflow turns. The plugin supplies workflow prompts, verification and repair policy. API-key and sponsored runs use Gemini generateContent directly from Go. The Python bridge executes task-container operations and MCP transport. Local subscription runs use agy as a text model with its built-in tools and MCP disabled. The submission vendors the exact module revisions in `go.mod` for standalone builds.

The plugin checks cover file existence, ZIP integrity, PDF page count when declared by the agent, and duplicated totals on supported Excel cost sheets. PDF and Excel checks use PyMuPDF and openpyxl in the task image. The workflow prompts cover source traceability and engineering self-checks. The official grader runs independently.

## Run with the official PLE kit

Use the PLE checkout alongside this repository. The submission defaults to the sponsored Gemini 3.8 Flash model and the native Gemini function-calling adapter.

- **Vertex AI**. Start the PLE model proxy with your Vertex AI project and local credentials. Export its `MODEL_PROXY_URL` and `MODEL_PROXY_KEY`, then run the command below from the PLE checkout.
- **Gemini API key**. Use a separate local checkout or copy of the entry and set its `model_api` to `gemini/<your-model>`. Export `GEMINI_API_KEY` in the environment and point the command to that copy.
- **Official evaluation**. The evaluator injects credentials for the declared sponsored model.

```sh
uv run python eval/run.py ../rivet-ple --tasks wind-diaphragm-shear
```

## Local Antigravity CLI experiment

With a signed-in local agy and the PLE Python environment, start Rivet on loopback. This is an experimental local comparison path, subject to the CLI plan's supported use. It reports available CLI usage in the evaluator logs.

```sh
uv run python ../rivet-ple/local_subscription.py --port 8765
```

Then from the PLE checkout in another terminal:

```sh
uv run python eval/run.py --url ws://127.0.0.1:8765 \
  --name rivet-ple-local --model gemini-3.8-flash-high \
  --tasks wind-diaphragm-shear
```

## License

Apache-2.0. The PLE bridge, MCP adapter and portions of the agy adapter are adapted from Google’s Apache-2.0 PLE kit, with its copyright notices retained.
