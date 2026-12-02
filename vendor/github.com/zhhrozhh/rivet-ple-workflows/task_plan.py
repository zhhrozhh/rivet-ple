"""Compile a validated task graph; ready_batch is a pure dispatch policy."""
import json
import math
from pathlib import PurePosixPath


def compile_tasks(plan, intake, directory, workers, apps):
    refs = intake.get("references", [])
    rows = plan["tasks"]
    tasks = {t["id"]: t for t in rows}
    if len(tasks) != len(rows):
        raise ValueError("duplicate task id")
    sources = {f["path"] for f in intake["file_catalog"]["files"]}
    requirements = {f"/constraints/{i}" for i in range(len(intake["constraints"]))}
    targets = {d["target"] for d in intake["deliverables"]}
    baseline = {}
    publishers = {}
    covered = set()
    owners = {}
    filenames_by_id = {o["id"]: o["filename"] for t in rows for o in t["outputs"]}
    for t in rows:
        tid = t["id"]
        if t["worker"] not in workers:
            raise ValueError(f"{tid}: unknown worker {t['worker']}")
        for field, allowed in (("sources", sources), ("requirements", requirements),
                               ("apps", apps), ("after", tasks)):
            unknown = set(t[field]).difference(allowed)
            if unknown:
                raise ValueError(f"{tid}.{field}: unknown {sorted(unknown)}")
        covered.update(t["requirements"])
        filenames = set()
        output_ids = set()
        locks = {"app:" + server for server in t["apps"]}
        for o in t["outputs"]:
            aid, filename = o["id"], o["filename"]
            if aid in owners:
                raise ValueError(f"{tid}: duplicate artifact {aid}")
            if (filename in ("", ".", "..") or PurePosixPath(filename).name != filename
                    or "\x00" in filename or filename in filenames):
                raise ValueError(f"{tid}: invalid or duplicate output basename {filename!r}")
            owners[aid] = tid
            output_ids.add(aid)
            filenames.add(filename)
            o["path"] = str(directory / "tasks" / tid / filename)
            for target in o["delivers"]:
                if target not in targets:
                    raise ValueError(f"{tid}: unknown deliverable {target}")
                publishers.setdefault(target, set()).add(tid)
                if t["milestone"] == "baseline":
                    if target in baseline:
                        raise ValueError(f"{tid}: duplicate baseline delivery {target}")
                    baseline[target] = tid
                # Targets may name the same package/member in different ways.
                locks.add("publication")
        if plan.get("schema_version") in ("1.1","1.2"):
            for i, check in enumerate(t["checks"]):
                rule = check["rule"]
                predicates = rule.get("predicates", [])
                if predicates:
                    output = next((o for o in t["outputs"] if o["id"] == check["output"]), None)
                    if not output or not output["filename"].lower().endswith(".json") or rule["basis_kind"] == "unresolved":
                        raise ValueError(f"{tid} check {i}: predicates require a supported rule on a declared JSON output")
                    for pred in predicates:
                        rhs = validate_predicate(pred)
                        if pred["operator"] == "equals_artifact":
                            other = rhs["artifact"]
                            if (other == check["output"] or other not in set(t["inputs"]) | output_ids
                                    or not filenames_by_id.get(other, "").lower().endswith(".json")):
                                raise ValueError(f"{tid} check {i}: peer must be a different declared JSON input or output")
                boundary_refs = rule.get("boundary_reference_indices", [])
                if (rule["operation"] == "interval_count"
                        and rule["basis_kind"] != "unresolved" and not boundary_refs):
                    raise ValueError(f"{tid} check {i}: interval count needs source evidence for "
                                     "endpoint coverage/offsets; otherwise mark the convention unresolved")
                if not rule["reference_indices"] or any(
                    not n.isdecimal() or len(n) > 10 or int(n) >= len(refs)
                    for n in rule["reference_indices"] + boundary_refs
                ):
                    raise ValueError(f"{tid} check {i}: reference outside intake")
                if rule["basis_kind"] == "unresolved" and not rule["assumptions"]:
                    raise ValueError(f"{tid} check {i}: name the unresolved assumption")
        checked = {c["output"] for c in t["checks"]}
        if checked != output_ids:
            raise ValueError(f"{tid}: checks must cover exactly its outputs: {sorted(output_ids)}")
        t["exclusive_locks"] = sorted(locks)
    if targets - baseline.keys():
        raise ValueError(f"missing baseline delivery: {sorted(targets - baseline.keys())}")
    if requirements - covered:
        raise ValueError(f"unassigned intake constraints: {sorted(requirements - covered)}")
    for t in rows:
        unknown = set(t["inputs"]) - owners.keys()
        if unknown:
            raise ValueError(f"{t['id']}: unknown input artifacts {sorted(unknown)}")
        parents = set(t["after"]) | {owners[a] for a in t["inputs"]}
        if t["milestone"] == "refinement":
            parents.update(baseline.values())
        elif any(tasks[p]["milestone"] != "baseline" for p in parents):
            raise ValueError(f"{t['id']}: baseline depends on refinement")
        t["depends_on"] = sorted(parents)
    # Transitive predecessors also distinguish ordered revisions from two
    # unordered writers racing to become the final published deliverable.
    ancestors = {}
    while len(ancestors) < len(rows):
        ready = [t for t in rows if t["id"] not in ancestors and
                 all(p in ancestors for p in t["depends_on"])]
        if not ready:
            raise ValueError(f"dependency cycle involving {sorted(tasks.keys() - ancestors.keys())}")
        for t in ready:
            parents = t["depends_on"]
            ancestors[t["id"]] = set(parents).union(*(ancestors[p] for p in parents))
    validate_candidate_policies(rows, publishers, directory, plan.get("schema_version"))
    for target, ids in publishers.items():
        for i in ids:
            unordered = ids - ancestors[i] - {i} - {j for j in ids if i in ancestors[j]}
            if unordered:
                raise ValueError(f"unordered publishers for {target}: {i}, {sorted(unordered)}")
    plan["first_delivery"] = {"targets": sorted(baseline), "publishers": sorted(set(baseline.values())),
                              "required_tasks": sorted(set(baseline.values()).union(*(ancestors[t] for t in baseline.values())))}
    return plan


def validate_candidate_policies(rows, publishers, directory, version):
    contracts = {}
    covered = {}
    for t in rows:
        policy = t.get("candidate_policy")
        if policy is None:
            continue
        outputs = {o["id"]: o for o in t["outputs"]}
        files = policy["files"]
        metrics = policy["metrics"]
        targets = tuple(sorted(f["target"] for f in files))
        if not targets or len(set(targets)) != len(targets):
            raise ValueError("candidate policy requires unique publication files")
        for f in files:
            target = PurePosixPath(f["target"])
            if (f["target"] not in outputs.get(f["output"], {}).get("delivers", [])
                    or str(target) != f["target"] or ".." in target.parts or "::" in str(target)
                    or not target.name or target.is_relative_to(directory)):
                raise ValueError("candidate target must be a declared physical publication outside scratch")
            covered.setdefault(str(target), set()).add(t["id"])
        signature = []
        for m in metrics:
            if (not outputs.get(m["output"], {}).get("filename","").lower().endswith(".json")
                    or (m["pointer"] and not m["pointer"].startswith("/"))):
                raise ValueError("candidate metric must select a number in a declared JSON output")
            signature.append((m["name"], m["unit"], m["role"]))
        if (len({m[0] for m in signature}) != len(metrics)
                or not any(role in ("minimize","maximize") for _,_,role in signature)):
            raise ValueError("candidate comparison needs unique metrics and a ranked objective")
        for target in targets:
            contract = (targets, signature)
            if contracts.setdefault(target, contract) != contract:
                raise ValueError("candidate target set, metric order, direction and units must match")
    for target, ids in publishers.items():
        if target in covered and covered[target] != ids:
            raise ValueError(f"every publisher of {target} must share the candidate policy")
        physical = "://" not in target and "::" not in target and (PurePosixPath(target).is_absolute() or bool(PurePosixPath(target).suffix))
        if version == "1.2" and len(ids)>1 and physical and target not in covered:
            raise ValueError(f"repeated publication {target} requires a candidate policy")


def ready_batch(plan, states, max_parallel):
    """Return new task IDs for one scheduler snapshot. Absent state is pending.

    The caller atomically reserves this batch before polling again. Success
    means outputs are committed and checks passed for the current attempt.
    """
    tasks = plan["tasks"]
    active = [t for t in tasks if states.get(t["id"]) == "running"]
    slots = max_parallel - len(active)
    locks = {lock for t in active for lock in t["exclusive_locks"]}
    selected = []
    for t in sorted(tasks, key=lambda t: (t["milestone"] != "baseline", t["id"])):
        if len(selected) >= slots:
            break
        if states.get(t["id"], "pending") != "pending":
            continue
        if all(states.get(p) == "succeeded" for p in t["depends_on"]) and locks.isdisjoint(t["exclusive_locks"]):
            selected.append(t["id"])
            locks.update(t["exclusive_locks"])
    return selected

JSON_TYPES = {dict: "object", list: "array", str: "string", float: "number",
              int: "number", bool: "boolean", type(None): "null"}


def validate_predicate(pred):
    op = pred["operator"]
    pointer = pred["pointer"]
    if pointer and not pointer.startswith("/"):
        raise ValueError(f"invalid rule pointer {pointer!r}")
    expected = json.loads(pred["expected_json"])
    if op == "equals_artifact":
        if (not isinstance(expected, dict) or set(expected) != {"artifact", "pointer"}
                or not isinstance(expected["artifact"], str) or not expected["artifact"]
                or not isinstance(expected["pointer"], str)
                or (expected["pointer"] and not expected["pointer"].startswith("/"))):
            raise ValueError("equals_artifact expects an artifact ID and a JSON pointer")
    if op == "type" and expected not in JSON_TYPES.values():
        raise ValueError("unknown JSON type")
    if op == "unique" and expected is not True:
        raise ValueError("unique expects true")
    if op == "count" and (type(expected) is not int or expected < 0):
        raise ValueError("count expects a nonnegative integer")
    if op in ("at_most", "at_least") and (type(expected) not in (int,float) or not math.isfinite(expected)):
        raise ValueError("numeric bound must be finite")
    return expected


def select_values(document, pointer):
    values = [document]
    for raw in pointer.split("/")[1:]:
        key = raw.replace("~1", "/").replace("~0", "~")
        selected = []
        for v in values:
            if key == "*" and isinstance(v, list):
                selected.extend(v)
            elif isinstance(v, dict) and key in v:
                selected.append(v[key])
            elif isinstance(v, list) and key.isdecimal() and int(key) < len(v):
                selected.append(v[int(key)])
            else:
                raise ValueError(f"cannot select {key!r} from {JSON_TYPES[type(v)]}")
        values = selected
    return values


def json_equal(a, b):
    if JSON_TYPES[type(a)] != JSON_TYPES[type(b)]:
        return False
    if isinstance(a, dict):
        return a.keys() == b.keys() and all(json_equal(a[k], b[k]) for k in a)
    if isinstance(a, list):
        return len(a) == len(b) and all(json_equal(x, y) for x, y in zip(a, b))
    return a == b


def check_predicate(document, pred, peers=None):
    expected = validate_predicate(pred)
    op = pred["operator"]
    try:
        values = select_values(document, pred["pointer"])
        if op == "equals_artifact":
            other = select_values(peers[expected["artifact"]], expected["pointer"])
            if not values or not other:
                return "empty cross-artifact selection"
            if not json_equal(values, other):
                return f"observed {repr(values)[:180]}, peer {repr(other)[:180]}"
            return None
    except ValueError as e:
        return str(e)
    if op == "count":
        return None if len(values) == expected else f"selected {len(values)} values"
    if not values:
        return "selection was empty"
    if op == "unique":
        keys = [json.dumps(v, sort_keys=True) for v in values]
        return None if len(set(keys)) == len(keys) else "selection contains duplicates"
    for i,v in enumerate(values):
        if op == "type":
            ok = JSON_TYPES[type(v)] == expected
        elif op == "equals":
            ok = json_equal(v, expected)
        else:
            ok = type(v) in (int,float) and math.isfinite(v) and (v <= expected if op == "at_most" else v >= expected)
        if not ok:
            return f"item {i}: {JSON_TYPES[type(v)]} {repr(v)[:180]}"
    return None
