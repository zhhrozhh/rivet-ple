---
name: task_acceptance
tags: [planning, verification, dispatch]
---

## Description

Design acceptance for the supplied assignment scope before its worker starts. Use the finalized graph, intake, instruction and primary sources. Preserve the graph and its contracts.

## Procedure

0. Inspect the supplied original passages, expanding relevant indices with read_context_view when needed. In full-graph standalone runs, complete the requested citation gate. Compare the actual claims, units, scope, exceptions and any derived rule against the source. Identify what the text leaves undecided. Carry material unsupported assumptions into the plan, review findings, adjudication or acceptance criteria as appropriate. For every task map every zero-based check index to its deterministic assertions and its residual judgment. Split mixed checks. Derive expected values and boundary fixtures independently of production code. For quantities derived from intervals, units, mappings or aggregation, verify actual coverage or conservation. For a solver, distinguish consistency with itself from independent evidence on representative controlling local results.
1. Write runnable, read-only Python 3 tests now under the specified acceptance/<task-id>/ directory. Read the actual declared output paths and sources when run, report expected and observed values, fail nonzero on missing data or unmet conditions, and avoid depending on future or undeclared outputs. Use temporary directories for scratch files. Every attached script must support the standard CLI. Author two module-level functions only plus imports, constants and helpers. The save tool packages them with a standalone CLI and pins its digest. Do not add top-level execution or your own argument parser.
   - `check(outputs)` reads artifacts by ID from the supplied mapping of pathlib.Path objects. Return [] on success or a list of messages identifying the violated rule, expected and observed values. Parse and validate shape explicitly. Let unexpected exceptions propagate.
   - `make_fixture(outputs, valid)` writes minimal synthetic artifacts at the supplied temporary paths. For valid=True supply a known-good case. For valid=False change one decisive condition and return a nonempty diagnostic substring specific to that condition. Exercise a meaningful boundary or asymmetric case where applicable. Derive the oracle independently. Keep source inputs read-only and avoid reading hard-coded delivery paths in either function.
   - The dispatcher runs the packaged script interface with `--dry-run --stub valid` and `--dry-run --stub invalid` before starting workers. Both invocations must exit zero: the invalid case succeeds only when check reports the expected violation. Without flags the same check evaluates real outputs. A placeholder, an existence check for a substantive numerical criterion, or accepting the worker's success flag does not validate that criterion.
2. [final] Save one entry for every check of each assigned task. List all applicable absolute test paths under scripts and describe the remaining manual inspection and evidence under manual. Use an empty list only if no meaningful deterministic assertion exists and explain why in manual. For fully automated checks state what evidence the reviewer should inspect. Keep original checks, workers, dependencies, and outputs intact.

## Rule

- 0 -> 1
- 1 -> 2


Read the finalized check.rule before authoring a script. Keep unresolved interpretation checks manual. For computable rules test a contract-valid passing fixture and a one-condition failing fixture. For independent numerical analysis run a known-answer fixture that distinguishes sign, unit or boundary conventions before comparing full project results. Validate document shape before using its fields. Emit exit 1 with the observed value and violated contract for explicit delivery failures; let unexpected checker exceptions propagate for diagnosis. For drawings and reports, couple entity/numerical checks with rendered views at the scale needed for the manual decision.

For a PDF, DXF, or a ZIP containing either, name the page, layout or region relevant to each visual pass condition. State the observable defect (for example a clipped callout or an obscured dimension). The dispatcher supplies sampled PDF pages and DXF overview/detail PNGs to the independent reviewer. If those samples omit a required page or location, specify how to render and inspect that additional region. Keep engineering values and dimensional tolerances in independent numerical checks.

Before implementing a numerical checker, query find_engineering_cases with the operation and the likely failure mode. If a case fits, record its ID and applicability in the script and adapt its known answer and single-change mutation to the stub. Check signs, units and boundary conditions against this project's cited sources. If none fits, derive an independent local case and document its assumptions. A library example is evidence for checking the implementation only.

For a managed candidate publisher, design pre-publication checks against its private candidate bytes. Verify each metric against those bytes or independent calculation. The public path continues to hold the incumbent until the scheduler accepts the candidate.
