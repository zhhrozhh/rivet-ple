"""Locate verbatim intake evidence in participant-visible project sources."""
from contextlib import ExitStack
from functools import lru_cache
from io import BytesIO
from itertools import islice
from pathlib import Path
import re
import zipfile
import xml.etree.ElementTree as ET


def claims(report):
    out = {"/task_summary": report["task_summary"]}
    for field in ("objectives", "constraints", "deliverables", "open_issues", "task_plan", "notes"):
        out.update({f"/{field}/{i}": item for i, item in enumerate(report[field])})
    for i, row in enumerate(report["file_catalog"]["files"]):
        if row["status"] == "inspected":
            out[f"/file_catalog/files/{i}/summary"] = row["summary"]
    return out


def indices(locator, label):
    match = re.fullmatch(label + r":([1-9]\d*)(?:-([1-9]\d*))?", locator)
    if not match:
        raise ValueError(f"expected {label}:N or {label}:N-M, got {locator}")
    first, last = map(int, (match[1], match[2] or match[1]))
    if last < first or last - first > 24:
        raise ValueError("invalid or excessively broad citation range")
    return first, last


def window(rows, first, last):
    # rows are numbered from one. Keep three neighboring lines/paragraphs.
    start = max(1, first - 3)
    segment = list(islice(rows, start - 1, last + 3))
    if len(segment) < last - start + 1:
        raise ValueError("locator exceeds document length")
    offset = first - start
    end = last - start + 1
    return segment[offset:end], segment[:offset], segment[end:]


def excerpt(selected, before, after, quote):
    text = " ".join(" ".join(selected).split())
    q = " ".join(quote.split())
    if not q or len(q) > 480 or q not in text:
        raise ValueError("expected a verbatim quote of 1–480 characters at the specified locator")
    pos = text.index(q)
    left = " ".join([*before, text[:pos]]).strip()
    right = " ".join([text[pos+len(q):], *after]).strip()
    return " ".join(part for part in (left[-420:], q, right[:420]) if part)


def lookup(directory, allowed, ref):
    source, loc, q = (ref[key] for key in ("source", "locator", "quote"))
    if source != "instruction.md" and source not in allowed:
        raise ValueError(f"source outside intake catalog: {source}")
    outer, sep, member = source.partition("!")
    path = directory / "instruction.md" if source == "instruction.md" else Path(outer)
    if not path.is_absolute():
        raise ValueError("use the exact absolute catalog path")
    suffix = Path(member or outer).suffix.lower()
    with ExitStack() as stack:
        stream = stack.enter_context(path.open("rb"))
        if sep:
            archive = stack.enter_context(zipfile.ZipFile(stream))
            stream = BytesIO(archive.read(member.lstrip("/")))
        if suffix == ".pdf":
            import pymupdf
            pdf = stack.enter_context(pymupdf.open(stream=stream.read(), filetype="pdf"))
            match = re.fullmatch(r"page:([1-9]\d*)(?:/line:([1-9]\d*)(?:-([1-9]\d*))?)?", loc)
            if not match or int(match[1]) > len(pdf):
                raise ValueError("expected a valid one-based page:N or page:N/line:A-B")
            page_index = int(match[1]) - 1
            rows = pdf[page_index].get_text("text", sort=True).splitlines()
            a, b = 1, len(rows)
            if match[2]:
                a, b = indices(loc.split("/")[1], "line")
            elif " ".join(" ".join(rows).split()).count(" ".join(q.split())) != 1:
                raise ValueError("quote missing or ambiguous on PDF page; refine quote or supply line range")
            selected, before, after = window(rows, a, b)
            if len(before) < 3 and page_index:
                before = (pdf[page_index-1].get_text("text", sort=True).splitlines() + before)[-3:]
            if len(after) < 3 and page_index+1 < len(pdf):
                after = (after + pdf[page_index+1].get_text("text", sort=True).splitlines())[:3]
            return excerpt(selected, before, after, q)
        if suffix in (".xlsx", ".xlsm"):
            import openpyxl
            from openpyxl.utils.cell import range_boundaries
            sheet, bang, cells = loc.rpartition("!")
            if not bang:
                raise ValueError("expected Sheet!A1:B3")
            x,y,xx,yy = range_boundaries(cells)
            if None in (x,y,xx,yy) or not (1 <= x <= xx <= 16384 and 1 <= y <= yy <= 1048576) or (xx-x+1)*(yy-y+1)>100:
                raise ValueError("use a bounded range of at most 100 cells")
            book = openpyxl.load_workbook(stream,read_only=True,data_only=False)
            stack.callback(book.close)
            ws=book[sheet]
            left=max(1,x-1)
            selected, before, after = [], [], []
            for rownum,row in enumerate(ws.iter_rows(min_row=max(1,y-2),max_row=yy+2,min_col=left,max_col=min(xx+1,16384),values_only=True), max(1,y-2)):
                values=["" if value is None else str(value) for value in row]
                if rownum < y:
                    before.append(" ".join(values))
                elif rownum > yy:
                    after.append(" ".join(values))
                else:
                    selected.append(" ".join(values[x-left:xx-left+1]))
                    if rownum == y:
                        before.append(" ".join(values[:x-left]))
                    if rownum == yy:
                        after.append(" ".join(values[xx-left+1:]))
            return excerpt(selected,before,after,q)
        if suffix == ".docx":
            doc = stack.enter_context(zipfile.ZipFile(stream))
            xml = ET.fromstring(doc.read("word/document.xml"))
            ns = {"w":"http://schemas.openxmlformats.org/wordprocessingml/2006/main"}
            rows = ("".join(n.text or "" for n in p.findall(".//w:t",ns)) for p in xml.findall(".//w:body//w:p",ns))
            first,last=indices(loc,"paragraph")
        else:
            rows=(line.decode("utf-8-sig",errors="replace").rstrip() for line in stream)
            first,last=indices(loc,"line")
        return excerpt(*window(rows,first,last),q)


def citation_rows(directory, report, refs, start=0, limit=None, review=False, selected=None):
    targets=claims(report)
    allowed={r["path"] for r in report["file_catalog"]["files"]}
    covered=set()
    result=[]
    @lru_cache(maxsize=None)
    def read(source,locator,quote):
        return lookup(directory,allowed,dict(source=source,locator=locator,quote=quote))
    for i,r in enumerate(refs):
        pointers=r["claims"]
        if not pointers or any(p not in targets for p in pointers):
            raise ValueError(f"reference {i}: unresolved claim pointer")
        covered.update(pointers)
        if (selected is not None and i not in selected) or i < start or (limit is not None and i >= start+limit):
            continue
        try:
            context=read(r["source"],r["locator"],r["quote"])
        except Exception as e:
            if not review:
                raise ValueError(f"reference {i} {r['source']} {r['locator']}: {e}") from e
            result.append(dict(index=i, **r, lookup_error=str(e)))
            continue
        result.append(dict(index=i,claims={p:targets[p] for p in pointers},source=r["source"],locator=r["locator"],quote=r["quote"],context=context))
    missing=targets.keys()-covered
    if missing:
        raise ValueError("missing references for "+", ".join(sorted(missing)))
    return result


def search_evidence(directory, report, ref, query):
    """Retrieve passages from other catalog sources. Ranking does not assess support."""
    from collections import Counter
    from heapq import nlargest

    terms = set(re.findall(r"[^\W_]{2,}", query.casefold())) - {
        "the", "and", "for", "that", "from", "with", "does", "not", "this", "are", "what"}
    if not terms:
        raise ValueError("provide search terms describing the missing evidence")
    sources = dict.fromkeys(["instruction.md", *(f["path"] for f in report["file_catalog"]["files"])])
    skipped = Counter()

    def passages(source):
        outer, _, member = source.partition("!")
        path = directory / outer if source == "instruction.md" else Path(outer)
        if not path.is_absolute():
            raise ValueError("expected absolute catalog path")
        suffix = Path(member or outer).suffix.lower()
        if suffix not in {".txt", ".md", ".json", ".csv", ".pdf", ".docx", ".yaml", ".yml", ".tsv"}:
            skipped["requires specific reader"] += 1
            return
        with ExitStack() as stack:
            stream = stack.enter_context(path.open("rb"))
            if member:
                archive = stack.enter_context(zipfile.ZipFile(stream))
                stream = stack.enter_context(archive.open(member.lstrip("/")))
            if suffix == ".pdf":
                import pymupdf
                pdf = stack.enter_context(pymupdf.open(stream=stream.read(), filetype="pdf"))
                for n, page in enumerate(pdf, 1):
                    for i, line in enumerate(page.get_text("text", sort=True).splitlines(), 1):
                        yield f"page:{n}/line:{i}", line
            elif suffix == ".docx":
                doc = stack.enter_context(zipfile.ZipFile(stream))
                ns = {"w": "http://schemas.openxmlformats.org/wordprocessingml/2006/main"}
                tree = ET.fromstring(doc.read("word/document.xml"))
                for i, p in enumerate(tree.findall(".//w:body//w:p", ns), 1):
                    yield f"paragraph:{i}", "".join(t.text or "" for t in p.findall(".//w:t", ns))
            else:
                for i, line in enumerate(stream, 1):
                    yield f"line:{i}", line.decode("utf-8-sig", errors="replace")

    candidates = []
    for source in sources:
        if source == ref["source"]:
            continue
        def matches():
            for locator, line in passages(source):
                line = " ".join(line.split())
                tokens = list(re.finditer(r"[^\W_]{2,}", line))
                hits = [t for t in tokens if t.group().casefold() in terms]
                if hits:
                    start = max(0, hits[0].start()-80)
                    quote = line[start:start+400]
                    score = len({t.group().casefold() for t in hits if t.end() <= start+400})
                    if score:
                        yield score, dict(source=source, locator=locator, quote=quote)
        try:
            candidates.extend(nlargest(2, matches(), key=lambda hit: hit[0]))
        except (OSError, ImportError, ValueError, KeyError, RuntimeError, zipfile.BadZipFile, ET.ParseError) as e:
            skipped[type(e).__name__] += 1
    hits = [r for _, r in nlargest(5, candidates, key=lambda hit: hit[0])]
    for hit in hits:
        hit["context"] = lookup(directory, sources, hit)
    return {"query": query, "candidates": hits,
            "skipped_sources_by_reason": dict(skipped)}
