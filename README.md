# Rivet PLE

Rivet accepts one PLE task over WebSocket. The instruction intake produces a validated source and requirement index. Task planning compiles a graph with named workers, output contracts, artifact dependencies and resource locks. Two fresh sessions review and adjudicate that graph before execution. Local agy preparation uses Neon XHigh. Sponsored evaluation uses the injected Gemini model.

The Go dispatcher consumes the tasks in `final_task_plan.json`. It starts up to four independent assignments at a time (override with `RIVET_MAX_PARALLEL`). Each worker receives the project context, its own workflow, resolved input paths, constraints, checks and expected outputs. Go creates the task directory before starting the worker. Tasks hold their exclusive locks through verification.

After a worker finishes, the harness reopens its declared private artifacts. A fresh verifier inspects the outputs and published targets, executes an acceptance command for every declared check, and returns its verdict with evidence. Only passing assignments release their dependants. Independent branches continue after failures. The final response reports task states, verification evidence and failure details. The official grader runs separately.

The submission vendors its Go dependencies for standalone builds. Gemini, agy and the local Claude CLI adapter all pass model tool requests to the Go engine. The Python bridge forwards task-container operations and MCP requests. A request ID correlates each response to the originating call.

## Authoring workflows

Edit `workflows/<name>/flow.md` in the `rivet-ple-workflows` repository. Registration discovers documents under that directory. The nested directory name is the workflow ID. The loader also accepts a flat `<name>.md` and prefers the nested file when both exist.

Use Plexum frontmatter (`name`, `description`, inline `tags`) and its Markdown sections. Put the routing description in `## Description`, numbered steps in `## Procedure`, and permitted edges such as `0 -> 1` in `## Rule`. Mark a terminal step with `[final]`. Optional `## Appendix` and `## QnA` sections provide reference material. The four bundled workflows run one step at a time using `workflow_proceed` and `workflow_finish`. The PLE plugin checks the delivered files after the workflow finishes.

The parser and expression syntax follow Plexum revision `a85337dff5c7`. Host-driven `[auto]` steps can address tools available in the task catalog. Workflows requiring Plexum-only tools, nested agent workflows or persistent agent state need the corresponding host capabilities.

## Run with the official PLE kit

Use the PLE checkout alongside this repository. The submission defaults to the sponsored Gemini 3.8 Flash model and the native Gemini function-calling adapter.

- **Vertex AI**. Start the PLE model proxy with your Vertex AI project and local credentials. Export its `MODEL_PROXY_URL` and `MODEL_PROXY_KEY`, then run the command below from the PLE checkout.
- **Gemini API key**. Use a separate local checkout or copy of the entry and set its `model_api` to `gemini/<your-model>`. Export `GEMINI_API_KEY` in the environment and point the command to that copy.
- **Official evaluation**. The evaluator injects credentials for the declared sponsored model.

```sh
uv run python eval/run.py ../rivet-ple --tasks wind-diaphragm-shear
```

## Task plan dispatch contract

The planner assigns a registered workflow to each task. Each task consumes read-only catalog sources and/or immutable output IDs from upstream tasks. Each output has a contract, a format, a unique ID and a generated task-private path. Checks name the output, method, independent basis and pass condition. Explicit intake constraint pointers cover the original requirements. A package can bind its member deliverables to the same publication artifact.

The saved plan extends the model's tool arguments with `depends_on`, `exclusive_locks` and each output's `path`. Data inputs add an edge from their producer. `after` adds a control-only edge. Refinement additionally waits for all baseline deliveries. Different tasks can use the same output basename in their own private directories. All tasks accessing the same app acquire its exclusive lock; all publication takes a shared-name exclusive lock. Multiple revisions of the same deliverable must have an explicit dependency order.

The workflow plugin's `task_plan.py` also provides `ready_batch` for offline simulation. Production dispatch runs in Go and starts newly eligible tasks when any worker and its verifier finish. Runtime state is separate from the saved plan.

### Task review issue list

The read-only review workflow produces `task_review.json` alongside the plan. The report contains `schema_version`, the exact-byte `plan_sha256`, `reviewed_tasks`, `issues` and `limitations`. Each finding includes a generated ID, category, severity, affected task IDs derived from plan JSON Pointers, evidence (source, locator, observation), impact, suggested fix and retest. A plan-wide finding can use `/tasks`. Empty findings are valid. Save checks coverage and machine-resolvable references; source observations and severity are the reviewer's judgments. The report is advisory and does not edit the graph or change dispatch state.

### Final execution plan

The finalizer independently records a verdict, severity, action, reasoning, source evidence and retest for every review ID. A confirmed issue can be retained or deferred if a change is disproportionate. Partial findings can receive narrow fixes; unsupported or disproven claims cannot authorize edits. The model checkpoints small groups of decisions and edits with `stage_final_batch`. Identical batches are idempotent; revising a batch requires its current digest. `list_final_batches` lists checkpoints. The empty `save_final_task_plan({})` commit applies field replacements only for fix decisions, checks the exact review and draft fingerprints, and recompiles artifact dependencies and resource locks. The resulting `final_task_plan.json` keeps the normal dispatch graph and adds an `adjudication` ledger. Input artifacts remain available for comparison.

### Source-backed task rules

A v1.1 task plan includes a rule for each output check. Reviewers see its applicability, units, source references, stated relationship, derived assumptions and a worked boundary example. An interval count requires separate evidence for its end conditions to become binding. Unresolved conventions remain manual. Supported JSON constraints can use built-in pointer predicates for types, equality, bounds, selected counts and uniqueness. Previously compiled v1.0 graphs retain their original checks.

### Acceptance planning and rework

After finalization, the competition entry schedules the dependency chain for the graph's first complete delivery. When a task becomes ready, its acceptance session writes and pins Python tests under `acceptance/<task-id>/` and saves its acceptance contract in `acceptance-<task-id>.json`. The scheduler runs the valid and invalid preflights before starting that worker. Standalone whole-plan acceptance and dispatch of existing acceptance plans remain available. To reproduce either case use `python3 <script> --dry-run --stub valid` or `python3 <script> --dry-run --stub invalid`. Both run the production check with temporary output paths. The invalid case must trigger its specified diagnostic. A preflight error identifies the checker and blocks dispatch. The scheduler records the digest, attempted cases, elapsed times and any fixture exception in an adjacent `.preflight.json`. To use an older acceptance plan containing scripts, rerun task_acceptance on its existing finalized graph.

After each work or repair attempt the dispatcher runs the pinned tests and artifact checks. A demonstrated delivery violation goes back to the original work conversation with diagnostics. An unexpected Python exception opens an independent checker diagnosis with the declared output contract and traceback. A proposed checker revision is saved separately with its digest and rationale, calibrated against a synthetic passing and failing fixture, and run against the original outputs. Indeterminate incidents and failed calibration block release. The final verifier receives the active revision paths. Once the automatic checks pass, a separate verifier inspects the deliverables. Passing both gates releases dependents.

A worker or verifier can call `report_upstream_issue` with an ancestor task ID, affected artifact, observations and requested correction. Dispatch pauses the reporter, reopens the producer and queues the report for each previously started descendant. Sessions resume in dependency order and must confirm what changed or why their outputs remain valid. Each affected task passes both gates again. A concurrent attempt using superseded inputs cannot release its dependents. Session reuse and graph state are scoped to the running harness process.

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

### Local Claude CLI

With a signed-in Claude CLI, start the same local harness with `python local_subscription.py --provider claude-cli --model haiku`. This provider starts a distinct Claude conversation per work or verification session and resumes it across Go tool calls. The CLI's built-in tools and MCP servers are disabled. The model selection applies to preparation as well as execution. For a synthetic three-task smoke run against the local provider, run `RIVET_TEST_LIVE_CLAUDE=1 go test -count=1 -run TestSyntheticDispatch -v ./rivet-ple-workflows/...` from the development workspace. The default test uses an offline model fixture.

## License

Apache-2.0. The PLE bridge, MCP adapter and portions of the agy adapter are adapted from Google’s Apache-2.0 PLE kit, with its copyright notices retained.

Manual verification renders PDFs (first, middle and last pages) and each nonempty DXF layout (overview and the quadrant with most ink), including members of ZIP deliverables. Each verification attempt writes content-addressed PNGs and a source-hash manifest in the task workspace under `previews/<task-id>/`. A passing reviewer must retrieve each sampled PNG and record an observation on a later turn. The accepted observations are saved in `review.json`. Verify additional pages or regions whenever the assignment requires them. A render, image transport or missing observation failure blocks release. The harness Python environment needs the packages in requirements.txt for local visual runs.

The native Gemini provider sends image parts directly. Local Claude CLI uses stream-json image input. Local agy exposes the current turn's authorized images via a temporary read-only preview MCP server. The t3 wrapper ships the authorized preview batch to the inference host.

For the t3 inference setup, `remote/agy` is the local executable on PATH. Place `remote/infer_visual.py` and `remote/preview_server.py` beside the existing restricted `infer.py` in the t3 Rivet directory. Ordinary text turns use that runner. Visual turns create a private temporary MCP configuration on t3, exposing only the PNGs authorized in the current batch. Each image must be retrieved before the wrapper acknowledges delivery. Workspace files and project commands stay on the task host.

Planning and acceptance expose `find_engineering_cases` with analytic fixtures, applicability, expected results and discriminating mutations. A task graph v1.2 with competing file publications declares candidate files and metric pointers on the baseline and each refinement. Each verified candidate is archived by SHA-256. The scheduler ranks the listed objectives in order and retains the incumbent on a tie, failed hard check or guard regression. The planning workspace contains publication history under `candidates/<run>/<group>/journal.json`, including measured values, deltas, selection and restored attempts. Final selection excludes tasks invalidated by upstream rework. Prior compiled graphs keep their original publication behavior until replanned with a policy.

### Review modes and persistent lessons

`RIVET_TRAINING=true` adds a post-review model step that groups findings into general error patterns and audit questions. The harness writes one atomic JSON report per reflection to `RIVET_LESSONS_DIR` (default: the current user's cache directory under `rivet/review-lessons`). Mount or reuse the same directory to share history between processes or containers. Every review reads the current summary, including when training is off. Counts represent reported finding occurrences, not a measured model failure rate. A new store starts with three generic prompts marked with zero occurrences.

Before each dispatched assignment or rework, the worker classifies the task with 5–8 abstract tags and selects 0–4 tags from the existing task-lesson catalog. The harness supplies matching lessons before enabling execution tools. In training mode the worker records an abstract failure pattern and a prevention check when repairing its own rejected output or a reported upstream root cause. Each record carries both task and issue tags and is saved under `RIVET_LESSONS_DIR/task-lessons/`. Impact-only notifications to consumers do not generate root-cause lessons. Task-lesson lookup also runs with training disabled.

`RIVET_FAST=true` limits discretionary review to the five highest-ranked patterns. Task-plan reviews record the targeted scope and actual task IDs inspected. Finalization must still adjudicate submitted findings, and dispatch still enforces automated and explicit manual acceptance gates. Both flags default to false and can be combined. Set them in the environment of the Go harness, for example:

```sh
RIVET_TRAINING=true RIVET_FAST=true RIVET_LESSONS_DIR="$PWD/review-lessons" python local_subscription.py --port 8765
```

### Step context, reasoning and measurements

The workflow plugin's `preparation/step_policy.json` sets the overview and effort at step entry. Transitions can carry `subject_type` (issue or task) and `subject_id` to inject a focused record and its primary passages. `read_context_view` retrieves versioned artifact pages, JSON pointers, file records and referenced passages; `refresh=true` replays a page in the current session. The on-disk intake and graph remain the authoritative artifacts. Set `RIVET_FIXED_EFFORT=xhigh` for fixed-effort comparisons. Local agy maps each Neon effort to its matching model ID. Model family and provider determine supported effort levels.

The agy logs include requested prompt bytes, first and last stream-event latency, cumulative usage and per-call usage deltas. Remote forwarding logs the SSH launch time. Stream-event latency includes startup and transport. Scheduler logs identify the first worker, the first verified baseline covering all required destinations, and completion.

### Post-run learning

A main run with `RIVET_TRAINING=true` creates a private archive under
`RIVET_RUNS_DIR` (default `~/.cache/rivet/training-runs`). The harness logs its
directory. Persist this directory and the lesson store when running in a
disposable container. Successful dispatch writes `completed.json`. A main run that exits with failure,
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
