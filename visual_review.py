"""Render participant-produced PDFs and DXFs, including members of delivery ZIPs."""
import base64
import hashlib
import io
import json
from pathlib import Path
import shlex
import tempfile
import zipfile


def render(source, data, destination):
    import pymupdf

    views = []
    def page_views(page, label, detail):
        rect = page.rect
        scale = 1200 / max(rect.width, rect.height)
        def save(region, zoom, role):
            pix = page.get_pixmap(matrix=pymupdf.Matrix(zoom, zoom), clip=region, alpha=False)
            png = pix.tobytes("png")
            name = hashlib.sha256(png).hexdigest()
            (destination / (name + ".png")).write_bytes(png)
            views.append(dict(label=label, view=role, sha256=name, region=list(region)))
            return pix
        pix = save(rect, scale, "overview")
        if detail:
            # Select the quadrant with most ink; render again from vector geometry.
            gray = pymupdf.Pixmap(pymupdf.csGRAY, pix)
            pixels = gray.samples
            w,h = gray.width,gray.height
            quadrants = [(x,y) for y in range(2) for x in range(2)]
            def ink(q):
                x,y = q
                return sum(255-v for r in range(y*h//2,(y+1)*h//2,4)
                           for v in pixels[r*w+x*w//2:r*w+(x+1)*w//2:4])
            x,y = max(quadrants,key=ink)
            half = pymupdf.Rect(rect.x0+x*rect.width/2, rect.y0+y*rect.height/2,
                                rect.x0+(x+1)*rect.width/2, rect.y0+(y+1)*rect.height/2)
            save(half, scale*2, "detail")

    def visit(label, raw, depth):
        suffix = Path(label).suffix.lower()
        if suffix == ".zip":
            if depth > 1:
                raise ValueError("nested archive exceeds delivery validation depth")
            with zipfile.ZipFile(io.BytesIO(raw)) as archive:
                members = archive.infolist()
                if len(members) > 200 or sum(m.file_size for m in members) > 100_000_000:
                    raise ValueError("archive exceeds delivery review limits")
                for m in members:
                    if Path(m.filename).suffix.lower() in (".zip", ".pdf", ".dxf"):
                        visit(label+"!"+m.filename, archive.read(m), depth+1)
        elif suffix == ".pdf":
            with pymupdf.open(stream=raw, filetype="pdf") as doc:
                for n in sorted({0,len(doc)//2,len(doc)-1}):
                    page_views(doc[n], f"{label} page {n+1}/{len(doc)}", False)
        elif suffix == ".dxf":
            import ezdxf
            from ezdxf.addons.drawing import Frontend, RenderContext, layout
            from ezdxf.addons.drawing.config import Configuration, BackgroundPolicy
            from ezdxf.addons.drawing.pymupdf import PyMuPdfBackend
            with tempfile.TemporaryDirectory() as tmp:
                p = Path(tmp)/"input.dxf"
                p.write_bytes(raw)
                drawing = ezdxf.readfile(p)
                if not any(len(sheet) for sheet in drawing.layouts):
                    raise ValueError(f"{label}: no renderable layout")
                for sheet in drawing.layouts:
                    if not len(sheet):
                        continue
                    backend = PyMuPdfBackend()
                    Frontend(RenderContext(drawing), backend, config=Configuration(
                        background_policy=BackgroundPolicy.WHITE)).draw_layout(sheet)
                    pdf = backend.get_pdf_bytes(layout.Page(297,210))
                    with pymupdf.open(stream=pdf,filetype="pdf") as doc:
                        page_views(doc[0], label+" layout "+sheet.name, True)
    visit(source, data, 0)
    if Path(source).suffix.lower() == ".dxf" and not views:
        raise ValueError("no renderable DXF layout")
    return views


async def prepare_views(session, path, directory):
    import asyncio
    async def shell(cmd):
        result = await session.exec(cmd)
        if result["exit_code"] or result.get("timed_out") or result.get("truncated"):
            raise ValueError("preview staging failed: "+str(result.get("output",""))[:400])
        return result["output"].strip()

    first = await session.read_result(path)
    if not first.get("ok"):
        raise ValueError(first.get("error") or "cannot read visual artifact")
    if first.get("truncated"):
        tmp = await shell("mktemp -d /tmp/rivet-views.XXXXXXXX")
        import re
        if not re.fullmatch(r"/tmp/rivet-views\.[a-zA-Z0-9]{8}", tmp):
            raise ValueError("invalid preview staging directory")
        try:
            await shell("split -b 4M -- "+shlex.quote(path)+" "+shlex.quote(tmp+"/part"))
            names = (await shell("ls -1 -- "+shlex.quote(tmp))).splitlines()
            data = b"".join([await session.read_file(tmp+"/"+n) for n in names])
        finally:
            await shell("rm -rf -- "+shlex.quote(tmp))
    else:
        data = base64.b64decode(first["content_b64"], validate=True)
    if len(data) != first["size"]:
        raise ValueError("visual artifact changed size while staging")
    with tempfile.TemporaryDirectory() as tmp:
        local = Path(tmp)
        views = await asyncio.to_thread(render, path, data, local)
        await shell("mkdir -p -- "+shlex.quote(directory))
        for png in local.glob("*.png"):
            await session.write_file(directory+"/"+png.name, png.read_bytes())
        for view in views:
            view["path"] = directory+"/"+view["sha256"]+".png"
        manifest = dict(source=path, source_sha256=hashlib.sha256(data).hexdigest(), views=views)
        await session.write_file(directory+"/"+manifest["source_sha256"]+".json", json.dumps(manifest))
        return manifest
