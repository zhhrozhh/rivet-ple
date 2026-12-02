"""Runs inside the task workspace against the deliverables named by the turn."""
import io
import json
from pathlib import Path, PurePosixPath
import sys
import zipfile


def inspect_file(name, data, rules, problems, depth=0):
    if not data:
        problems.append(f"{name}: empty")
        return
    suffix = PurePosixPath(name).suffix.lower()
    if suffix == ".zip":
        if depth > 1:
            problems.append(f"{name}: nested archive not checked")
            return
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            members = [item for item in archive.infolist() if not item.is_dir()]
            names = [item.filename for item in members]
            if len(set(names)) != len(names):
                problems.append(f"{name}: duplicate archive members")
            if len(members) > 200 or sum(item.file_size for item in members) > 100_000_000:
                problems.append(f"{name}: archive too large to check")
                return
            for item in members:
                path = PurePosixPath(item.filename)
                if path.is_absolute() or ".." in path.parts:
                    problems.append(f"{name}: unsafe member {item.filename}")
                    continue
                inspect_file(item.filename, archive.read(item), rules, problems, depth + 1)
    elif suffix == ".pdf":
        import pymupdf
        with pymupdf.open(stream=data, filetype="pdf") as pdf:
            rule = rules.get(PurePosixPath(name).name, {})
            minimum = rule.get("min_pages", 1)
            if len(pdf) < minimum:
                problems.append(f"{name}: {len(pdf)} pages, expected at least {minimum}")
    elif suffix == ".xlsx":
        import openpyxl
        workbook = openpyxl.load_workbook(io.BytesIO(data), read_only=True, data_only=True)
        try:
            if "Cost" in workbook:
                rows = iter(workbook["Cost"].values)
                header = next(rows, ())
                if "item" in header and "total_usd" in header:
                    item, total = header.index("item"), header.index("total_usd")
                    values = [row for row in rows if len(row) > max(item, total) and isinstance(row[total], (int, float))]
                    breakdown = sum(row[total] for row in values if not str(row[item]).lower().startswith("total"))
                    if breakdown and any(str(row[item]).lower().startswith("total") and abs(row[total] - breakdown) < 0.01 * breakdown for row in values):
                        problems.append(f"{name}: Cost includes a grand-total row alongside its matching line items; check for double counting")
        finally:
            workbook.close()


def validate(paths, rules):
    problems = []
    for name in paths:
        path = Path(name)
        try:
            if path.stat().st_size > 100_000_000:
                problems.append(f"{name}: file too large to check")
                continue
            inspect_file(name, path.read_bytes(), rules, problems)
        except (ImportError, TypeError, AttributeError, NameError, AssertionError):
            # Validator implementation or dependency fault: preserve the traceback.
            raise
        except Exception as error:
            problems.append(f"{name}: {type(error).__name__}: {error}")
    return problems


if __name__ == "__main__":
    request = json.loads(sys.argv[1])
    print(json.dumps(validate(request["paths"], request["rules"])))
