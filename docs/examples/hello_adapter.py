#!/usr/bin/env python3
"""The smallest sctx adapter. It serves one tool, echo, over stdio."""
import json
import sys
from datetime import datetime, timezone

NAME = "hello"
SOURCE = {"url": "https://example.org/echo", "license": "CC0-1.0"}
TOOL = {
    "kind": "tool", "id": "echo", "title": "Echo", "summary": "Returns the text it gets.",
    "description": "Returns the text argument unchanged.",
    "input_schema": {"type": "object", "properties": {"text": {"type": "string"}}, "required": ["text"]},
    "source": SOURCE, "via": [NAME],
}


def ok(result):
    return {"ok": True, "result": result}


def fail(kind, message, **extra):
    return {"ok": False, "error": dict(kind=kind, message=message, **extra)}


def handle(req):
    if req.get("sctx") != "1":
        return fail("unsupported_version", "this adapter speaks protocol 1", supported=["1"])
    op, params = req.get("op"), req.get("params", {})
    if not isinstance(params, dict):
        return fail("bad_request", "params must be an object")
    path = params.get("path", "")
    if op == "describe" and path == "":
        return ok({"kind": "library", "name": NAME, "protocol": "1",
                   "children": [{"name": "echo", "kind": "tool", "title": "Echo"}]})
    if op == "search":
        if params.get("in"):
            return fail("not_found", "this adapter has no branches", path=params["in"])
        return ok({"hits": [{"id": "echo", "title": TOOL["title"], "summary": TOOL["summary"]}]})
    if op not in ("describe", "call"):
        return fail("bad_request", "unknown op")
    if path != "echo":
        return fail("not_found", "no tool with this path", path=path)
    if op == "describe":
        return ok(TOOL)
    args = params.get("args", {})
    text = args.get("text") if isinstance(args, dict) else None
    if not isinstance(text, str):
        return fail("bad_request", "args.text must be a string")
    fetched = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return ok({"content": text, "source": dict(SOURCE, fetched_at=fetched), "via": [NAME]})


for line in sys.stdin:
    try:
        request = json.loads(line)
    except ValueError:
        request = None
    if isinstance(request, dict):
        reply, request_id = handle(request), request.get("id", "")
    else:
        reply, request_id = fail("bad_request", "a request must be a JSON object"), ""
    reply.update(sctx="1", id=request_id)
    print(json.dumps(reply), flush=True)
