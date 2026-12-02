"""Keep immutable verified publication candidates and select by the planned objectives."""
import hashlib
import json
import math
import os
from pathlib import Path
import shutil
import tempfile


def file_hash(p):
    sha = hashlib.sha256()
    with p.open("rb") as f:
        for chunk in iter(lambda: f.read(1024*1024), b""):
            sha.update(chunk)
    return sha.hexdigest()


def atomic_copy(source, dest, expected=None):
    dest.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=dest.parent, delete=False) as tmp:
        name = Path(tmp.name)
    try:
        shutil.copy2(source, name)
        if expected and file_hash(name) != expected:
            raise ValueError(f"candidate snapshot digest mismatch for {dest}")
        os.replace(name, dest)
    finally:
        name.unlink(missing_ok=True)


def candidate_operation(root, req):
    root.mkdir(parents=True, exist_ok=True)
    state_path = root / "journal.json"
    state = json.loads(state_path.read_bytes()) if state_path.exists() else {"history":[], "original":{}, "selected":None}
    def persist():
        with tempfile.NamedTemporaryFile(dir=root, mode="w",delete=False) as tmp:
            json.dump(state,tmp,indent=2)
        os.replace(tmp.name,state_path)

    def store(p):
        digest = file_hash(p)
        if not (root/digest).exists():
            atomic_copy(p,root/digest,digest)
        return digest

    def publish(bundle):
        for target, digest in bundle.items():
            dest = Path(target)
            if digest is None:
                dest.unlink(missing_ok=True)
            else:
                atomic_copy(root/digest, dest,digest)

    def chosen():
        idx=state["selected"]
        return state["original"] if idx is None else state["history"][idx]["files"]

    action = req["action"]
    if action == "begin":
        if not state_path.exists():
            for f in req["policy"]["files"]:
                p = Path(f["target"])
                if p.is_symlink() or (p.exists() and not p.is_file()):
                    raise ValueError(f"publication target is not a regular file: {p}")
                state["original"][str(p)] = store(p) if p.exists() else None
            persist()
        return {"journal":str(state_path),"selected":state["selected"]}
    if action == "restore":
        publish(chosen())
        state.setdefault("restorations",[]).append({"task":req.get("id"),"reason":req.get("evidence"),"selected":state["selected"]})
        persist()
        return {"restored":True}
    if action in ("measure","accept"):
        policy=req["policy"]
        values=[]
        for m in policy["metrics"]:
            v=json.loads(Path(req["outputs"][m["output"]]).read_bytes())
            for token in m["pointer"].split("/")[1:]:
                k=token.replace("~1","/").replace("~0","~")
                if isinstance(v,list) and not k.isdecimal():
                    raise ValueError("invalid metric array index")
                v=v[int(k)] if isinstance(v,list) else v[k]
            if type(v) not in (float,int) or not math.isfinite(v):
                raise ValueError(f"missing finite numeric metric {m['name']}")
            values.append(dict(name=m["name"],unit=m["unit"],role=m["role"],value=v))
        if action=="measure":
            return {"metrics":values}
        state["history"].append({"task":req["id"],"milestone":req["milestone"],"evidence":req["evidence"],"metrics":values,
                                "files":{f["target"]:store(Path(req["outputs"][f["output"]])) for f in policy["files"]}})
    elif action != "reconcile":
        raise ValueError(f"unknown candidate action {action}")

    candidates=state["history"]
    latest={c["task"]:i for i,c in enumerate(candidates)}
    selected=None
    for i,c in enumerate(candidates):
        if latest[c["task"]]!=i or ("eligible" in req and c["task"] not in req["eligible"]):
            c["decision"]="superseded or invalidated"
            continue
        if selected is None:
            if c["milestone"] != "baseline":
                c["decision"]="no eligible baseline"
                continue
            selected=i
            c["decision"]="accepted baseline"
            continue
        best=candidates[selected]
        pairs=list(zip(c["metrics"], best["metrics"],strict=True))
        if any((m["name"],m["unit"],m["role"])!=(n["name"],n["unit"],n["role"]) for m,n in pairs):
            raise ValueError("incompatible candidate metrics")
        deltas=[m["value"]-n["value"] for m,n in pairs]
        c["compared_to"]=selected
        c["deltas"]=dict(zip((m["name"] for m,_ in pairs),deltas))
        blocked=any((m["role"]=="guard_min" and d<0) or (m["role"]=="guard_max" and d>0) for (m,_),d in zip(pairs,deltas))
        ranks=[d if m["role"]=="maximize" else -d for (m,_),d in zip(pairs,deltas) if m["role"] in ("minimize","maximize")]
        if not blocked and next((d for d in ranks if d!=0),0)>0:
            selected=i
            c["decision"]="accepted improvement"
        else:
            c["decision"]="retained incumbent: guard regression" if blocked else "retained incumbent: tie or worse objective"
    previous=chosen()
    state["selected"]=selected
    try:
        publish(chosen())
        persist()
    except BaseException:
        publish(previous)
        raise
    return {"journal":str(state_path),"selected":None if selected is None else candidates[selected]["task"],
            "decision":candidates[-1]["decision"] if candidates else "original"}
