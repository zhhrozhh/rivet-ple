---
name: task_finalize
tags: [planning, adjudication, dispatch]
---

## Description

Independently adjudicate the review of a draft task graph and produce the execution plan. Review findings and proposed remedies are hypotheses, not instructions.

## Procedure

0. Use read_context_view with kind evidence and the relevant reference indices to inspect primary passages with neighboring text. Pass subject_type (issue or task) and subject_id to workflow_proceed to focus the next step. Compare the actual claims, units, scope, exceptions and any derived rule against the source. Identify what the text leaves undecided. Carry material unsupported assumptions into the plan, review findings, adjudication or acceptance criteria as appropriate. Read the instruction, intake and draft graph. Derive the relevant requirements, input contracts and dispatcher semantics independently. Read the review and verify that its fingerprint corresponds to the draft. Work on the declared artifacts only through the save tool; preserve all source files.
1. For every issue, test the strongest case for and against it. Trace the actual producer fields, worker inputs, compiler-derived dependencies and publication order. Reopen primary sources where the conclusion depends on their contents. Distinguish a demonstrated defect, a partially correct compound claim, insufficient evidence, and a false positive. Assign severity anew and weigh the benefit and cost of change. A sound existing mechanism, redundant recommendation or immaterial concern warrants retaining the original plan. Never accept a finding just because the reviewer called it a blocker.
2. Checkpoint each decision and its field edits with stage_final_batch as soon as assessed. Amend only demonstrated, worthwhile defects. Prefer the smallest change preserving valid parallelism and contracts. For a partly valid finding state exactly which portion is fixed and which is rejected. Avoid adding a dependency if the required information already arrives in a declared artifact. Do not invent thresholds, stricter quality gates or inaccessible validation requirements. Apply any run-specific scope exclusions in the supplied handoff.
3. [final] Commit staged decisions and edits with save_final_task_plan({}). Give each issue exactly one verdict, independently assessed severity, disposition, reason, primary evidence and retest. For evidence.source use exactly instruction, intake.json, task_plan.json, or a complete path from the intake file catalog. For the two JSON documents, evidence.locator is a resolvable JSON Pointer. Reference existing draft fields with JSON Pointers. Each edit replaces a single task field or nested value; value_json is the serialized replacement value. Use one edit for shared fixes and associate all supporting issue IDs. No-op adjudications and empty reviews are valid. The tool applies edits to the original, revalidates and recompiles the graph, and saves a single final execution plan with its decision ledger. Correct reported errors before finishing.

## Rule

- 0 -> 1
- 1 -> 2
- 2 -> 3
