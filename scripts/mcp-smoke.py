#!/usr/bin/env python3
"""Smoke-test the reify MCP server and its four unified tools over stdio.

Usage:
  scripts/mcp-smoke.py [reify-binary]

Environment:
  REIFY_JAR  optional jar/class path for an analyze action=java call
"""
import json
import os
import subprocess
import sys

binary = sys.argv[1] if len(sys.argv) > 1 else os.environ.get("REIFY_BIN", "reify")
proc = subprocess.Popen(
    [binary, "mcp"],
    stdin=subprocess.PIPE,
    stdout=subprocess.PIPE,
    stderr=subprocess.PIPE,
    text=True,
    bufsize=1,
)


def send(message):
    proc.stdin.write(json.dumps(message) + "\n")
    proc.stdin.flush()


def recv():
    line = proc.stdout.readline()
    if not line:
        raise RuntimeError("no response; stderr:\n" + proc.stderr.read())
    return json.loads(line)


def call(request_id, name, arguments):
    send({"jsonrpc": "2.0", "id": request_id, "method": "tools/call",
          "params": {"name": name, "arguments": arguments}})
    response = recv()
    if "error" in response:
        raise RuntimeError(f"{name}: {response['error']}")
    result = response["result"]
    return result.get("isError", False), result.get("structuredContent") or {}


try:
    send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
        "protocolVersion": "2025-06-18", "capabilities": {},
        "clientInfo": {"name": "mcp-smoke", "version": "1"}}})
    init = recv()
    print("initialize:", init["result"]["serverInfo"])

    send({"jsonrpc": "2.0", "method": "notifications/initialized"})
    send({"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}})
    tools = [tool["name"] for tool in recv()["result"]["tools"]]
    print("tools:", tools)
    want = {"reify_inspect", "reify_analyze", "reify_search", "reify_project"}
    if set(tools) != want or len(tools) != len(want):
        raise SystemExit(f"want unified 4 tools {sorted(want)}, got {tools}")

    is_error, report = call(3, "reify_inspect", {
        "path": "/bin/ls", "view": "detect", "detail": "summary"})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_inspect detect failed: {report.get('error')}")
    if report.get("stats", {}).get("output_bytes", 0) <= 0:
        raise SystemExit("reify_inspect detect missing stats.output_bytes")
    print("detect:", report["format"], report.get("arch"), report["stats"]["symbols_total"])

    is_error, report = call(6, "reify_inspect", {
        "path": "/bin/ls", "view": "imports", "limit": 5, "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_inspect imports failed: {report.get('error')}")
    print("imports:", len(report.get("imports") or []), "returned",
          report.get("stats", {}).get("imports_total", 0), "total")

    is_error, report = call(7, "reify_inspect", {
        "path": "/bin/ls", "view": "debuglink", "debuglink_verify": True,
        "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_inspect debuglink failed: {report.get('error')}")
    print("debuglink:", report.get("debuglink"))

    is_error, report = call(8, "reify_inspect", {
        "path": "/bin/ls", "view": "dynamic", "reachability": True,
        "limit": 5, "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_inspect dynamic failed: {report.get('error')}")
    print("reachability:", len(report.get("reachability") or []), "returned",
          report.get("stats", {}).get("reachability_total", 0), "total")

    is_error, report = call(9, "reify_inspect", {
        "path": "/bin/ls", "view": "functions", "check_boundary": True,
        "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_inspect functions failed: {report.get('error')}")
    print("boundary issues:", len(report.get("boundary_issues") or []))

    is_error, report = call(10, "reify_search", {
        "path": "/bin/ls", "action": "search", "value": "GNU",
        "substring": True, "limit": 2, "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_search failed: {report.get('error')}")
    print("search:", len(report.get("constants") or []), "matches")

    structs_sample = os.environ.get("REIFY_STRUCTS_SAMPLE", "")
    if structs_sample:
        is_error, report = call(5, "reify_analyze", {
            "path": structs_sample, "action": "structs", "max_structs": 2,
            "detail": "summary", "deterministic": True, "timeout_seconds": 120})
        if is_error or not report.get("ok"):
            raise SystemExit(f"reify_analyze structs failed: {report.get('error')}")
        print("structs:", len(report.get("structs") or []), "returned",
              report.get("stats", {}).get("structs_total", 0), "total")

    jar = os.environ.get("REIFY_JAR", "")
    if jar:
        is_error, report = call(4, "reify_analyze", {
            "path": jar, "action": "java", "max_classes": 2, "detail": "summary"})
        if is_error or not report.get("ok"):
            raise SystemExit(f"reify_analyze java failed: {report.get('error')}")
        print("java:", report["stats"]["classes_total"], "classes")
finally:
    proc.stdin.close()
    proc.wait(timeout=10)
