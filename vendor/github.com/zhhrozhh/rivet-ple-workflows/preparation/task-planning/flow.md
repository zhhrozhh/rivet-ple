---
name: task-planning
tags: [planning, dependencies, dispatch]
---

## Description

Compile the validated intake into a task graph that a scheduler can dispatch without a routing model.

## Procedure

0. Use read_citation_context and assess_citation_context to inspect primary passages with neighboring text. Compare the actual claims, units, scope, exceptions and any derived rule against the source. Identify what the text leaves undecided. Carry material unsupported assumptions into the plan, review findings, adjudication or acceptance criteria as appropriate. Use the supplied planning view. Page through its remaining sections with read_context_view; retrieve individual catalog records and constraints when needed. Identify independent chains and the earliest complete delivery. Determine which tasks consume the exact same intermediate; assign one producer.
1. Specify independently assignable work. Give each task a registered worker workflow, concrete goal, exact catalog source paths, immutable artifact input IDs, control-only predecessors, milestone, and required app server names. Keep independent analysis, parsing and verification branches separate when they can really overlap. Declare all shared app access (including reads). Filesystem scratch is private to each task. Put optional optimization after a first complete publication. Use fresh artifact IDs for revised outputs. Make recomputation explicit via a dependency on the changed design.
2. [final] Submit the whole graph with save_task_plan. Correct returned issues. Finish after a successful receipt. Planning ends before execution.

## Rule

- 0 -> 1
- 1 -> 2

## Appendix

Every output is a private file with a unique artifact ID, a basename, format and a contract describing the data/units/keys downstream needs. For app work use a receipt file identifying the affected record. Each check names an output and gives a method, independent basis and observable pass condition. A worker reports success only after committing its outputs and passing all checks. Make checking a report of known design failures distinct from requiring a flawless design.

Use after only for completion gates without an artifact transfer. Link each intake constraint using its zero-based JSON pointer (/constraints/0 etc.). On an output, delivers lists exact intake deliverable targets it publishes or verifies as included in a package. The baseline phase collectively delivers every target. Prefer one atomic publication task per package. In refinement use new private outputs and explicitly order any repeated publication. Assign apps from the supplied server list; all access to a named app is exclusive during a task. Treat original sources as read-only snapshots even when a target updates an existing document. Exchange generated files only through declared artifact IDs; each task writes in its assigned private output directory. Shared mutable filesystem writes are restricted to explicit deliverable publication. The tool derives depends_on, exclusive_locks and private output paths; omit these from the tool call.


Before writing a pass condition, attach its rule: state the applicable entity and aggregation level, unit (or unitless), the explicit source requirement, its reference_indices in intake.references, the resulting relation, assumptions and a concrete boundary example. For a derived count, orientation, conversion or aggregate, work the example from physical placement or an independent invariant and test an alternative interpretation. Use basis_kind=unresolved when the sources leave a consequential convention open. Split this from the supported checks so it can be adjudicated manually. Seek corroboration in the supplied details and drawings; do not convert one plausible interpretation into a binding formula.

Use operation=interval_count whenever converting maximum spacing or pitch and an extent into a count of discrete items. Supply boundary_reference_indices that specifically support endpoints or end offsets to make the count binding. A clause specifying only the distance between adjacent items cannot establish a boundary convention. Otherwise record the competing placements as unresolved and keep the explicit spacing/strength rule as a separate check.

For supported checks on a declared JSON output, prefer the built-in rule.predicates where applicable. A predicate has pointer (JSON Pointer, with * to expand an array), operator, and expected_json (serialized JSON). Available operators are type, equals, at_most, at_least, count (number of selected values), and unique (expected true). Use /rows/*/id for unique IDs, /rows/* for a row count, and separate predicates for the unit and the numeric value when the artifact declares both. Keep engineering calculations and human judgment in the appropriate checks.

When two JSON deliverables must agree, use equals_artifact on the consumer check. Supply expected_json encoding {"artifact":"peer_id","pointer":"/path/in/peer"}. The peer must be a different declared input or sibling output. Both selected sequences must be nonempty and agree in order, values and JSON types. Compare stable keyed paths if array order is unspecified. Compare units as well as values when the contract requires both.

For computational steps use find_engineering_cases to look for an independently derived example that distinguishes competing implementations. Document a matching case ID and its applicability in the check method, or describe a project-appropriate independent calculation.

Use task graph version 1.2. For a file publication with baseline and refinement candidates, put the same candidate_policy on every publisher. In files bind each physical intake target to its complete private output. For ZIP member targets bind the outer ZIP once. In metrics bind each named finite numeric objective to a JSON output and pointer; describe that output's reproducible derivation from actual deliverables and add a check for it. Use identical units and ordering across candidates. minimize/maximize are lexicographic goals; guard_min means a higher value is better and any decrease rejects a challenger, guard_max prevents increases; observe records a trade-off only. Choose guards only when the brief requires non-regression. Preserve hard constraints as acceptance checks. Skip optional optimization when the brief supplies no defensible comparison. Workers stage candidate files privately. Only the scheduler updates managed public targets after acceptance.
