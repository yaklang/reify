#!/usr/bin/env python3
"""Smoke-test the reify MCP server over stdio.

Usage:
  scripts/mcp-smoke.py [reify-binary]

Environment:
  REIFY_JAR  optional jar/class path for the reify_java call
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
    if len(tools) != 30:
        raise SystemExit(f"want 30 tools, got {len(tools)}")

    is_error, report = call(3, "reify_detect", {"path": "/bin/ls", "detail": "summary"})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_detect failed: {report.get('error')}")
    if report.get("stats", {}).get("output_bytes", 0) <= 0:
        raise SystemExit("reify_detect missing stats.output_bytes")
    print("detect:", report["format"], report.get("arch"), report["stats"]["symbols_total"])

    is_error, report = call(6, "reify_imports", {
        "path": "/bin/ls", "limit": 5, "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_imports failed: {report.get('error')}")
    print("imports:", len(report.get("imports") or []), "returned",
          report.get("stats", {}).get("imports_total", 0), "total")

    is_error, report = call(7, "reify_debuglink", {
        "path": "/bin/ls", "verify": True, "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_debuglink failed: {report.get('error')}")
    print("debuglink:", report.get("debuglink"))

    is_error, report = call(8, "reify_dynamic", {
        "path": "/bin/ls", "reachability": True, "limit": 5, "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_dynamic failed: {report.get('error')}")
    print("reachability:", len(report.get("reachability") or []), "returned",
          report.get("stats", {}).get("reachability_total", 0), "total")

    is_error, report = call(9, "reify_functions", {
        "path": "/bin/ls", "check_boundary": True, "deterministic": True})
    if is_error or not report.get("ok"):
        raise SystemExit(f"reify_functions failed: {report.get('error')}")
    print("boundary issues:", len(report.get("boundary_issues") or []))

    structs_sample = os.environ.get("REIFY_STRUCTS_SAMPLE", "")
    if structs_sample:
        is_error, report = call(5, "reify_structs", {
            "path": structs_sample, "max_structs": 2, "detail": "summary",
            "deterministic": True, "timeout_seconds": 120})
        if is_error or not report.get("ok"):
            raise SystemExit(f"reify_structs failed: {report.get('error')}")
        print("structs:", len(report.get("structs") or []), "returned",
              report.get("stats", {}).get("structs_total", 0), "total")

    jar = os.environ.get("REIFY_JAR", "")
    if jar:
        is_error, report = call(4, "reify_java", {
            "path": jar, "max_classes": 2, "detail": "summary"})
        if is_error or not report.get("ok"):
            raise SystemExit(f"reify_java failed: {report.get('error')}")
        print("java:", report["stats"]["classes_total"], "classes")
finally:
    proc.stdin.close()
    proc.wait(timeout=10)
