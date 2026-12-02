"""Read-only stdio MCP. No relay, project paths or account access are required."""
import json
from pathlib import Path
import sys

folder = Path(sys.argv[1])
for line in sys.stdin:
    req = json.loads(line)
    if "id" not in req:
        continue
    params = req.get("params", {})
    reply = {"jsonrpc":"2.0","id":req["id"]}
    seen = None
    try:
        method = req["method"]
        if method == "initialize":
            result = {"protocolVersion":params.get("protocolVersion","2025-06-18"),"capabilities":{"tools":{}},
                      "serverInfo":{"name":"preview","version":"1"}}
        elif method == "tools/list":
            result = {"tools":[{"name":"image","description":"View an authorized drawing preview by index.",
                      "inputSchema":{"type":"object","properties":{"index":{"type":"integer"}},"required":["index"]}}]}
        elif method == "tools/call":
            n = params["arguments"]["index"]
            if params.get("name") != "image" or type(n) is not int or n < 0:
                raise ValueError("invalid image request")
            result = {"content":[{"type":"image","mimeType":"image/png","data":(folder/f"{n}.b64").read_text()}]}
            seen = folder/f"{n}.seen"
        elif method == "ping":
            result = {}
        else:
            raise ValueError("unsupported method")
        reply["result"] = result
    except (KeyError, ValueError, OSError) as exc:
        reply["error"] = {"code":-32602,"message":str(exc)}
    print(json.dumps(reply),flush=True)
    if seen:
        seen.touch()
