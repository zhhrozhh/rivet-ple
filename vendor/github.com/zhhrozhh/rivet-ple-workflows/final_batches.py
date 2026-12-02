"""Versioned, restartable finalizer patch batches; executed inside the task workspace."""
import fcntl
from contextlib import contextmanager

@contextmanager
def batch_store(directory, review_hash):
    review = (directory / "task_review.json").read_bytes()
    draft = (directory / "task_plan.json").read_bytes()
    if hashlib.sha256(review).hexdigest() != review_hash or hashlib.sha256(draft).hexdigest() != json.loads(review)["plan_sha256"]:
        raise ValueError("draft or review version changed")
    root = directory / ("final-batches-" + review_hash)
    root.mkdir(exist_ok=True)
    with (root / ".lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        yield root

def stage_batch(root, directory, request, schema):
    key = request["batch_id"]
    if not re.fullmatch(r"[A-Za-z0-9_-]{1,64}", key):
        raise ValueError("invalid batch_id")
    payload = dict(schema_version="1.0", decisions=request["decisions"], edits=request["edits"])
    issues = list(schema_errors(payload, schema))
    if issues:
        raise ValueError("; ".join(issues[:8]))
    draft = json.loads((directory / "task_plan.json").read_bytes())
    ids = {r["id"] for r in json.loads((directory / "task_review.json").read_bytes())["issues"]}
    for d in payload["decisions"]:
        if d["issue_id"] not in ids:
            raise ValueError("unknown issue: "+d["issue_id"])
    paths=set()
    for e in payload["edits"]:
        ptr=e["path"]
        if not re.fullmatch(r"/tasks/(0|[1-9][0-9]*)/[^/]+(?:/.*)?",ptr):
            raise ValueError(f"expected a task field at {ptr}")
        if any(ptr==p or ptr.startswith(p+"/") or p.startswith(ptr+"/") for p in paths):
            raise ValueError(f"overlapping edits in {key}: {ptr}")
        paths.add(ptr)
        if not set(e["issue_ids"]) <= ids:
            raise ValueError("unknown issue at "+e["path"])
        resolve_pointer(draft,e["path"])
        json.loads(e["value_json"])
    data = json.dumps(payload, sort_keys=True, ensure_ascii=False).encode()
    digest = hashlib.sha256(data).hexdigest()
    path = root / (key + ".json")
    old = hashlib.sha256(path.read_bytes()).hexdigest() if path.exists() else ""
    if old != digest:
        if old != request.get("replaces",""):
            raise ValueError(f"{key}: existing revision {old}; supply its digest to replace it")
        with tempfile.NamedTemporaryFile(dir=root, delete=False) as tmp:
            tmp.write(data)
        os.replace(tmp.name,path)
    return dict(ok=True,batch_id=key,revision=digest)

def collect_batches(root):
    report=dict(schema_version="1.0",decisions=[],edits=[])
    for path in sorted(root.glob("*.json")):
        batch=json.loads(path.read_bytes())
        for key in ("decisions","edits"):
            report[key].extend(batch[key])
    return report

def batch_index(root):
    index=[]
    for path in sorted(root.glob("*.json")):
        raw=path.read_bytes()
        batch=json.loads(raw)
        index.append(dict(batch_id=path.stem,revision=hashlib.sha256(raw).hexdigest(),
                          issue_ids=[d["issue_id"] for d in batch["decisions"]],
                          paths=[e["path"] for e in batch["edits"]]))
    return index
