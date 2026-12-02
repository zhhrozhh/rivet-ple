"""Read-only projections over the authoritative preparation artifacts."""
import hashlib
import json
from pathlib import Path

ARTIFACTS = {"intake","task_plan","task_review","final_task_plan","acceptance_plan"}

def project_view(directory, request):
    artifact = request.get("artifact","intake")
    if artifact not in ARTIFACTS:
        raise ValueError("unknown artifact")
    raw = (directory / (artifact+".json")).read_bytes()
    data = json.loads(raw)
    selector = request.get("selector","")
    mode = request.get("kind","overview")
    if mode == "overview" and artifact=="intake":
        value={k:data.get(k) for k in ("task_summary","objectives","deliverables","constraints","open_issues")}
        value["files"]=[{k:r[k] for k in ("path","importance","summary") if k in r} for r in data["file_catalog"]["files"]]
    elif mode=="overview" and "tasks" in data:
        value=[{k:t.get(k) for k in ("id","goal","inputs","requirements","milestone")} for t in data["tasks"]]
    elif mode=="overview" and "issues" in data:
        value=[{k:r.get(k) for k in ("id","finding","plan_refs","severity")} for r in data["issues"]]
    elif mode=="pointer":
        if not selector.startswith("/"):raise ValueError("expected a JSON Pointer")
        value=data
        for key in selector[1:].split("/"):
            key=key.replace("~1","/").replace("~0","~")
            if isinstance(value,list):
                if not key.isdecimal():raise ValueError("expected an array index")
                key=int(key)
            value=value[key]
    elif mode=="file":
        value=next(r for r in data["file_catalog"]["files"] if r["path"]==selector)
    elif mode=="task":
        value=next(t for t in data["tasks"] if t["id"]==selector)
        value={k:v for k,v in value.items() if k not in ("exclusive_locks","checker_protocol","candidate_policy")}
    elif mode=="issue":
        value=next(r for r in data["issues"] if r["id"]==selector)
    elif mode=="evidence":
        ids=request.get("indices",[])
        if not ids or len(ids)>12 or any(type(i)!=int or not 0<=i<len(data["references"]) for i in ids):raise ValueError("request 1 to 12 valid reference indices")
        value=citation_rows(directory,data,data["references"],review=True,selected=set(ids))
    else: raise ValueError("unsupported view for artifact")
    if request.get("include_sources") and mode in ("issue","task"):
        intake=json.loads((directory/"intake.json").read_bytes())
        tasks=data["tasks"] if mode=="task" else json.loads((directory/"task_plan.json").read_bytes())["tasks"]
        relevant={selector} if mode=="task" else set(value.get("task_ids",[]))
        indices=set()
        for task in tasks:
            if task["id"] not in relevant:continue
            for check in task.get("checks",[]):
                rule=check.get("rule",{})
                indices.update(int(i) for i in rule.get("reference_indices",[])+rule.get("boundary_reference_indices",[]))
            claims=set(task.get("requirements",[]))
            indices.update(i for i,r in enumerate(intake.get("references",[])) if claims.intersection(r["claims"]))
        passages=citation_rows(directory,intake,intake["references"],review=True,selected=indices) if indices else []
        value=passages if request.get("passages_only") else {"record":value,"source_context":passages}
    text=json.dumps(value,ensure_ascii=False,separators=(",",":"))
    start=request.get("offset",0)
    if type(start)!=int or not 0<=start<=len(text):raise ValueError("invalid character offset")
    end=min(start+12000,len(text))
    return dict(version=hashlib.sha256(raw).hexdigest(),view_version=hashlib.sha256(text.encode()).hexdigest(),offset=start,next_offset=end if end<len(text) else None,content=text[start:end])
