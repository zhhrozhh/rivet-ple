"""Check the preparation handoff against the declared input roots."""
import base64
import json
import tempfile
import os
import re
from pathlib import Path
import sys


def schema_errors(value, schema, path="$"):
    """Evaluate the assertion keywords used in the bundled intake schema."""
    if "const" in schema:
        if value != schema["const"]:
            yield f"{path}: expected {schema['const']!r}"
        return
    kind = schema["type"]
    types = {"object": dict, "array": list, "string": str}
    if not isinstance(value, types[kind]):
        yield f"{path}: expected {kind}"
    elif kind == "object":
        for key in schema["required"]:
            if key not in value:
                yield f"{path}.{key}: missing"
        for key, item in value.items():
            if key in schema["properties"]:
                yield from schema_errors(item, schema["properties"][key], f"{path}.{key}")
            elif not schema["additionalProperties"]:
                yield f"{path}.{key}: unknown field"
    elif kind == "array":
        if len(value) < schema.get("minItems", 0):
            yield f"{path}: too few entries"
        for i, item in enumerate(value):
            yield from schema_errors(item, schema["items"], f"{path}[{i}]")
    elif "enum" in schema and value not in schema["enum"]:
        yield f"{path}: expected one of {schema['enum']}"
    elif "pattern" in schema and not re.search(schema["pattern"], value):
        yield f"{path}: expected pattern {schema['pattern']}"


def coverage(directory, index):
    roots, rows = index["roots"], index["files"]
    seen = set()
    for row in rows:
        path = row["path"]
        if path in seen:
            yield f"duplicate record: {path}"
        seen.add(path)
        if path.startswith("/") and not Path(path.split("!", 1)[0]).is_file():
            yield f"file does not exist: {path}"
    for name in roots:
        root = Path(name)
        if not root.is_absolute() or not root.exists():
            yield f"missing or relative root: {root}"
            continue
        if root == Path("/") or root == directory or root in directory.parents:
            yield f"use specific input roots: {root}"
            continue
        if root.is_file():
            if str(root) not in seen:
                yield f"missing file: {root}"
            continue
        def fail(error):
            raise error
        for base, _, files in os.walk(root, onerror=fail):
            for filename in files:
                path = Path(base) / filename
                if path.is_file() and str(path) not in seen:
                    yield f"missing file: {path}"


def save_encoded(directory, schema, encoded, name="intake.json", prepare=None):
    from itertools import islice
    try:
        report = json.loads(base64.b64decode(encoded, validate=True))
        issues = list(islice(schema_errors(report, schema), 40))
        if not issues and prepare is None:
            issues = list(islice(coverage(directory, report["file_catalog"]), 40))
        if issues:
            return {"ok": False, "issues": issues}
        if prepare is not None:
            report = prepare(report)
        output = directory / name
        with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=directory, delete=False) as tmp:
            try:
                json.dump(report, tmp, ensure_ascii=False, indent=2)
                tmp.write("\n")
                tmp.close()
                os.replace(tmp.name, output)
            finally:
                Path(tmp.name).unlink(missing_ok=True)
        return {"ok": True, "path": str(output)}
    except (OSError, ValueError, KeyError, TypeError) as exc:
        return {"ok": False, "issues": [str(exc)]}


if __name__ == "__main__":
    directory, schema = Path(sys.argv[1]), json.loads(sys.argv[2])
