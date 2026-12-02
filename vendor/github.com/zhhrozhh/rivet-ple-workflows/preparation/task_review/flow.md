---
name: task_review
tags: [planning, review, dispatch]
---

## Description

Audit a proposed task graph before dispatch. Produce a location-specific issue list tied to the exact plan under review.

## Procedure

0. Use read_citation_context and assess_citation_context to inspect primary passages with neighboring text. Compare the actual claims, units, scope, exceptions and any derived rule against the source. Identify what the text leaves undecided. Carry material unsupported assumptions into the plan, review findings, adjudication or acceptance criteria as appropriate. Read the original instruction, the complete intake and the saved task graph at the supplied paths. Enumerate task IDs and reconstruct producer-consumer edges, milestones and resource locks. Trace each requested deliverable back to the tasks that make and verify it. Record inaccessible evidence in limitations.
1. Walk each task as an isolated worker. For every value, reference, tool and executable used in its checks or goal, identify the declared source, input artifact contract, app or documented runtime capability that supplies it. Check whether independent branches can run safely, retries are isolated, prerequisites are necessary, shared writes are ordered, and the verification is possible at that point. Replay an upstream failure or revision: determine which milestones it blocks and which outputs must be regenerated.
2. Audit the meaning of each blocking check. Trace thresholds, precision, units, exceptions and success gates to the instruction or a supplied source; reopen the relevant source where needed. Distinguish a task that must produce a truthful diagnostic from a task that must meet a final acceptance limit. Distinguish internal targets from mandatory requirements. Check whether a correct result could fail, an incorrect result could pass, or a failed publication could replace a usable result. Consider grain size and handoff overhead only when there is a concrete consequence.
3. [final] Call save_task_review with the complete reviewed task ID list, findings and limitations. For each distinct defect cite existing plan fields using JSON Pointers, name the supporting evidence, explain a concrete failure mechanism, propose the smallest correction, and give a repeatable retest. For an omission point to the existing parent array or object. Combine repeated instances of one cause when the fix is shared. Use an empty issues array when evidence supports no findings. Resolve validation errors and finish after a successful save.

## Rule

- 0 -> 1
- 1 -> 2
- 2 -> 3

## Appendix

Review only. Preserve the plan, task inputs and deliverables. Use the original instruction and participant-visible sources as the authority. A concern that cannot be substantiated belongs in limitations with the missing evidence. Never assume access to an external evaluator. For intake.json and task_plan.json evidence, locator is a resolvable RFC 6901 JSON Pointer. For instruction or a catalog file, give a concrete section, passage, record or entity. A graph-wide issue can target /tasks. Use blocker when following the plan can prevent required delivery or destroy the last valid result; major for incorrect results, missing inputs or material rework; minor for local defects with limited impact. Severity informs a later decision; the review does not authorize an edit or change task states.


Review each check.rule against the passages at reference_indices. Independently work its boundary example and try one alternative convention. Report a derived formula promoted to a hard rule without adequate evidence; identify the task/check to split or correct. In legacy graphs apply the same review directly to the free-text pass condition.
