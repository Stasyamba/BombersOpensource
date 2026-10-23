#!/usr/bin/env python3
"""Inventory literal SmartFox extension commands in the archived references.

Read-only, Python standard library only. This is a source inventory, not an AS3
or Java parser, a reachability analysis, or a runtime compatibility test.
Comments are masked while string literals and source line numbers are kept.
"""

import argparse
import json
from pathlib import Path
import re
import subprocess


TOKENS = re.compile(r'"(?:\\.|[^"\\])*"|\'(?:\\.|[^\'\\])*\'|//[^\n]*|/\*[\s\S]*?\*/')
AS_CONSTANT = re.compile(r'\bconst\s+(\w+)\s*:\s*String\s*=\s*([\'\"])(.*?)\2')
CLIENT_SEND = re.compile(r'new\s+ExtensionRequest\s*\(\s*([^,\n]+)')
CLIENT_RECEIVE = re.compile(r'\bcase\s+([^:\n]+)\s*:')
SERVER_RECEIVE = re.compile(r'\baddRequestHandler\s*\(\s*("[^"\n]*")')
SERVER_SEND = re.compile(r'\bsend\s*\(\s*("[^"\n]*")')

CLIENTS = {
    "Bombers---development": "Client/Bombers/src/theGame/model/gameServer/GameServer.as",
    "Bombers-Client": "src/engine/model/gameServer/GameServer.as",
    "Bombers-Client-New": "src/engine/model/gameServer/GameServer.as",
}
SERVERS = {
    "Bombers---development": "Server/Bombers/src",
    "Bombers-Server": "src",
}


def mask_comments(source):
    def replace(match):
        token = match.group()
        if token.startswith(("//", "/*")):
            return "".join("\n" if c == "\n" else " " for c in token)
        return token
    return TOKENS.sub(replace, source)


def commands(path, reference_root, pattern, constants=None):
    source = mask_comments(path.read_text(encoding="utf-8-sig"))
    found = {}
    for match in pattern.finditer(source):
        expression = match.group(1).strip()
        if len(expression) >= 2 and expression[0] in "\"'" and expression[-1] == expression[0]:
            command = expression[1:-1]
        else:
            command = (constants or {}).get(expression)
        if command is not None:
            found.setdefault(command, []).append({
                "path": str(path.relative_to(reference_root)),
                "line": source.count("\n", 0, match.start()) + 1,
            })
    return dict(sorted(found.items()))


def git(repo, *args):
    return subprocess.check_output(["git", "-C", str(repo), *args], text=True).strip()


def inventory(reference_root):
    result = {"repositories": {}, "clients": {}, "servers": {}, "pairs": []}
    for name in sorted(set(CLIENTS) | set(SERVERS)):
        repo = reference_root / name
        result["repositories"][name] = {
            "head": git(repo, "rev-parse", "HEAD"),
            "commit_date": git(repo, "show", "-s", "--format=%cI", "HEAD"),
            "dirty": bool(git(repo, "status", "--porcelain")),
        }
    for name, relative_path in CLIENTS.items():
        path = reference_root / name / relative_path
        source = mask_comments(path.read_text(encoding="utf-8-sig"))
        constants = {key: value for key, _, value in AS_CONSTANT.findall(source)}
        result["clients"][name] = {
            "sends": commands(path, reference_root, CLIENT_SEND, constants),
            "receives": commands(path, reference_root, CLIENT_RECEIVE, constants),
        }
    for name, relative_path in SERVERS.items():
        repo = reference_root / name
        tracked = git(repo, "ls-files", "--", relative_path).splitlines()
        entry = {"receives": {}, "sends": {}}
        for file in sorted(tracked):
            if not file.endswith(".java"):
                continue
            for direction, pattern in (("receives", SERVER_RECEIVE), ("sends", SERVER_SEND)):
                for command, anchors in commands(repo / file, reference_root, pattern).items():
                    entry[direction].setdefault(command, []).extend(anchors)
        result["servers"][name] = {k: dict(sorted(v.items())) for k, v in entry.items()}
    for client_name, client in result["clients"].items():
        for server_name, server in result["servers"].items():
            sent, received = set(client["sends"]), set(client["receives"])
            handled, emitted = set(server["receives"]), set(server["sends"])
            result["pairs"].append({
                "client": client_name,
                "server": server_name,
                "client_requests": len(sent),
                "matching_request_names": len(sent & handled),
                "server_events": len(emitted),
                "matching_event_names": len(received & emitted),
                "client_requests_without_handler": sorted(sent - handled),
                "client_response_cases_without_server_send": sorted(received - emitted),
                "server_events_without_client_case": sorted(emitted - received),
            })
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--reference", type=Path, default=Path(__file__).resolve().parents[2] / "reference")
    parser.add_argument("--json", action="store_true", help="Include command names and path/line evidence")
    args = parser.parse_args()
    result = inventory(args.reference.resolve())
    if args.json:
        print(json.dumps(result, ensure_ascii=False, indent=2))
        return
    for name, repo in result["repositories"].items():
        print(f"{name}: {repo['head']} dirty={repo['dirty']}")
    for pair in result["pairs"]:
        print(f"\n{pair['client']} -> {pair['server']}")
        print(f"  Requests with matching names: {pair['matching_request_names']}/{pair['client_requests']}")
        print(f"  Server events with matching names: {pair['matching_event_names']}/{pair['server_events']}")
        for key in ("client_requests_without_handler", "client_response_cases_without_server_send", "server_events_without_client_case"):
            print(f"  {key}: {', '.join(pair[key]) or '(none)'}")


if __name__ == "__main__":
    main()
