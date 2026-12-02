---
name: instruction-intake
tags: [intake, requirements, source-inventory]
---

## Description

Turn the original instruction and its supporting material into an evidence-backed brief and source index for the engineer who will do the work.

## Procedure

0. Read the whole instruction and any document it says to read first. Extract the requested outcome, deliverable names/paths/formats, hard limits, units, acceptance checks, deadlines and unresolved questions. Identify the task workspace, named directories and available project applications. Keep quoted requirements distinct from your interpretation.
1. Recursively list the supplied project directories, including templates, archives and prior revisions. Follow document references to other supplied paths. List archive members and relevant app records where applicable. Use the assigned scratch directory for notes. Keep exact paths, file names, revisions and relative locations. Do not look in evaluator, verifier, credential or host system directories.
2. Inspect each potentially relevant file with a reader appropriate to its format. Look at document titles, sections and pages; workbook sheets and headers; drawing units, layers and extents; model metadata; dataset fields, units and representative records. Batch similar reads. Record what each file actually contains and precisely where the evidence came from. For every relevant file assign importance, explain why, and name the decision, calculation, check or deliverable it informs. Distinguish governing sources, inputs, reference material, templates, superseded files and other-project material. Record conflicting versions and the evidence for precedence. Mark unreadable or ambiguous files explicitly.
3. [final] Call `save_intake` with the fields below as named arguments. If it returns `ok: false`, correct the reported issues and call it again. Call `workflow_finish` after the tool returns the validated file path. Give each deliverable its acceptance checks. Order the task plan by dependency; for each step identify its inputs and expected result. Compare the index against the recursive listing, documenting exclusions and remaining gaps. Order the next reads by dependency and importance. Put the routing summary in task_summary.

## Rule

- 0 -> 1
- 1 -> 2
- 2 -> 3

## Appendix

Use exact document paths and concrete locators (page, clause, sheet/range, layer, entity, archive member or app record ID). A filename alone is insufficient evidence for an inspected source. For a template describe the fields, units or layers to preserve. For obsolete material explain what can go wrong if it is used. When there are no input files, an empty index is valid; document which task locations or applications you checked.

### Required output — `intake.json`

The tool writes one UTF-8 JSON file from the following arguments. Keep every key; use an empty array for an empty optional collection.

| Field | What to record |
|---|---|
| `schema_version` | The literal string `"1.1"`. |
| `task_summary` | A concise description of the task and its primary deliverable for routing. |
| `objectives` | A nonempty list of outcomes to achieve. |
| `deliverables` | For each output, give its `target`, `format`, and testable `acceptance_checks`. |
| `constraints` | Pair each `requirement` with its `source`, including a clause or locator where available. |
| `task_plan` | An ordered, nonempty list. Give the `action`, `inputs`, and `expected_result` for each step. |
| `file_catalog` | Explain the search `scope`, list the absolute input `roots`, and include one entry per file in `files`. For each entry record `path`, `status`, `role`, `summary`, `importance`, `reason`, `use`, and `evidence`. |
| `open_issues` | For each conflict, unknown or assumption, give its `kind`, the `issue`, its `evidence`, and the `next_action` that could resolve it. |
| `references` | Link every summary, objective, deliverable (including acceptance), constraint, proposed step, inspected file summary, issue and note to one or more original passages. |
| `notes` | Additional handoff observations. |

See the [JSON Schema](../../intake.schema.json) for accepted values and a [complete example](../../intake.example.json) for how to record evidence and intended use.


Each reference has `claims` (JSON Pointers), `source`, `locator` and `quote`. Use /task_summary, /objectives/0, /constraints/0, /deliverables/0, /task_plan/0, /open_issues/0, /notes/0, or /file_catalog/files/0/summary. One passage can support multiple claims; cite multiple passages for compound claims. Quote a short contiguous excerpt verbatim, preserving numbers, units, conditions, scope and exceptions. Give separate evidence for separate premises. Label derived decisions and unresolved boundary conditions explicitly. For an assumption cite the closest governing language and record exactly what it leaves open.

Use source `instruction.md` for the original user message or an exact file_catalog path for a project source. Locators are one-based. For text use `line:10-12`; for PDFs use `page:2` and a unique quote, or `page:2/line:8-10` in PyMuPDF sorted text. For DOCX use `paragraph:7` counting body paragraphs in document order, including tables. For workbooks use `Sheet Name!B4:C5` (cell values separated by whitespace). For a scan, diagram or binary without extractable words cite a textual legend, transmittal, companion source or instruction and explicitly flag what requires visual/manual verification. Do not invent text or cite your own paraphrase.
