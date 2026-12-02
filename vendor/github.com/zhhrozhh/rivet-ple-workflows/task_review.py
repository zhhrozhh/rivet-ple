"""Validate finding locators and bind the saved review to its input graph."""
import hashlib
import json
import re


def resolve_pointer(document, pointer):
    if not pointer.startswith("/") or re.search(r"~(?![01])", pointer):
        raise ValueError(f"invalid JSON Pointer: {pointer}")
    current = document
    for token in pointer[1:].split("/"):
        key = token.replace("~1", "/").replace("~0", "~")
        if isinstance(current, list) and re.fullmatch(r"0|[1-9][0-9]*", key):
            # Check length before converting untrusted long numeric strings.
            if len(key) <= len(str(len(current))) and int(key) < len(current):
                current = current[int(key)]
                continue
        elif isinstance(current, dict) and key in current:
            current = current[key]
            continue
        raise ValueError(f"unresolved JSON Pointer: {pointer}")
    return current


def validate_review(report, directory, expected_hash, focused=False):
    raw = (directory / "task_plan.json").read_bytes()
    digest = hashlib.sha256(raw).hexdigest()
    if digest != expected_hash:
        raise ValueError("task_plan.json changed since the review started")
    plan = json.loads(raw)
    intake = json.loads((directory / "intake.json").read_bytes())
    task_ids = {t["id"] for t in plan["tasks"]}
    reviewed = report["reviewed_tasks"]
    if len(set(reviewed)) != len(reviewed) or not set(reviewed) <= task_ids or (not focused and set(reviewed) != task_ids):
        raise ValueError(f"reviewed_tasks must list each task once; missing={sorted(task_ids-set(reviewed))}, extra={sorted(set(reviewed)-task_ids)}")
    sources = {f["path"] for f in intake["file_catalog"]["files"]}
    docs = {"intake.json": intake, "task_plan.json": plan}
    for n, issue in enumerate(report["issues"], 1):
        ids = set()
        for ref in issue["plan_refs"]:
            if ref != "/tasks" and not ref.startswith("/tasks/"):
                raise ValueError(f"issue {n}: plan_refs must identify a task field or /tasks")
            resolve_pointer(plan, ref)
            if ref != "/tasks":
                ids.add(plan["tasks"][int(ref.split("/")[2])]["id"])
        if focused and not ids <= set(reviewed):
            raise ValueError("issue targets tasks outside reviewed_tasks")
        for item in issue["evidence"]:
            source = item["source"]
            if source in docs:
                resolve_pointer(docs[source], item["locator"])
            elif source != "instruction" and source not in sources:
                raise ValueError(f"issue {n}: unknown evidence source {source}")
        issue["id"] = f"R{n:03}"
        issue["task_ids"] = sorted(ids)
    if focused:
        report["review_scope"] = "lesson_patterns_only"
    report["plan_sha256"] = digest
    return report
