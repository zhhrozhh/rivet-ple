"""Apply reviewed replacements to draft fields and compile a fresh dispatch graph."""
import copy
import hashlib
import json
import re


def finalize(submission, directory, review_hash, plan_schema, catalog):
    draft_bytes = (directory / "task_plan.json").read_bytes()
    review_bytes = (directory / "task_review.json").read_bytes()
    draft, review = json.loads(draft_bytes), json.loads(review_bytes)
    digest = hashlib.sha256(draft_bytes).hexdigest()
    if hashlib.sha256(review_bytes).hexdigest() != review_hash or digest != review.get("plan_sha256"):
        raise ValueError("draft or review changed; restart adjudication")
    intake = json.loads((directory / "intake.json").read_bytes())
    docs = {"intake.json": intake, "task_plan.json": draft}
    sources = {f["path"] for f in intake["file_catalog"]["files"]}
    required = {issue["id"] for issue in review["issues"]}
    decisions = submission["decisions"]
    if len(decisions) != len(required) or {d["issue_id"] for d in decisions} != required:
        ids = [d["issue_id"] for d in decisions]
        duplicates = sorted({key for key in ids if ids.count(key) > 1})
        raise ValueError(f"decisions must cover every review issue ID exactly once: missing={sorted(required-set(ids))}, unknown={sorted(set(ids)-required)}, duplicates={duplicates}")
    fixes = set()
    for d in decisions:
        if d["action"] == "fix":
            if d["verdict"] not in ("confirmed", "partial") or d["severity"] not in ("minor","major","blocker"):
                raise ValueError(f"{d['issue_id']}: a fix needs a substantiated defect and severity")
            fixes.add(d["issue_id"])
        for ev in d["evidence"]:
            if ev["source"] in docs:
                resolve_pointer(docs[ev["source"]], ev["locator"])
            elif ev["source"] != "instruction" and ev["source"] not in sources:
                raise ValueError(f"{d['issue_id']}: unknown primary evidence source {ev['source']}")
    result = copy.deepcopy(draft)
    result.pop("first_delivery", None)  # recomputed by the compiler after edits
    for t in result["tasks"]:
        for key in ("depends_on", "exclusive_locks"):
            t.pop(key)
        for out in t["outputs"]:
            out.pop("path")
    applied, paths = set(), set()
    for edit in submission["edits"]:
        ids, path = set(edit["issue_ids"]), edit["path"]
        if not ids or not ids <= fixes:
            raise ValueError(f"{path}: edits must reference fix decisions")
        if not re.fullmatch(r"/tasks/(0|[1-9][0-9]*)/[^/]+(?:/.*)?", path):
            raise ValueError(f"expected a task field pointer: {path}")
        overlap = next((p for p in paths if p == path or p.startswith(path + "/") or path.startswith(p + "/")), None)
        if overlap is not None:
            raise ValueError(f"overlapping edits at {path} and {overlap}; inspect list_final_batches for owning batches")
        old = resolve_pointer(result, path)
        parent_path, token = path.rsplit("/", 1)
        parent = resolve_pointer(result, parent_path)
        key = int(token) if isinstance(parent, list) else token.replace("~1","/").replace("~0","~")
        new = json.loads(edit["value_json"])
        if new == old:
            raise ValueError(f"no change at {path}")
        parent[key] = new
        paths.add(path)
        applied.update(ids)
    if applied != fixes:
        raise ValueError(f"missing edit for {sorted(fixes - applied)}")
    if draft.get("schema_version") in ("1.0", "1.1"):
        plan_schema = copy.deepcopy(plan_schema)
        plan_schema["properties"]["schema_version"]["enum"] = [draft["schema_version"]]
    if draft.get("schema_version") == "1.0":
        checks = plan_schema["properties"]["tasks"]["items"]["properties"]["checks"]["items"]
        if "rule" in checks["required"]:
            checks["required"].remove("rule")
    errors = list(schema_errors(result, plan_schema))
    if errors:
        raise ValueError("; ".join(errors[:12]))
    compile_tasks(result, intake, directory, catalog["workers"], catalog["apps"])
    result["adjudication"] = dict(draft_sha256=digest, review_sha256=review_hash,
                                  decisions=decisions, edits=[{"path": e["path"],"issue_ids": e["issue_ids"]}
                                                            for e in submission["edits"]])
    return result
