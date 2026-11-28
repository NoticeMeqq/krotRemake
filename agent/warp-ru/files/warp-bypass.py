#!/usr/bin/env python3
"""Reconcile WARP's domain bypass with the IPv4 policy routing rules."""
import argparse
from collections import Counter
import ipaddress
import json
from pathlib import Path
import socket
import subprocess
import sys

# Priority 202 precedes the WARP marks at 203/204. The protocol tag identifies
# only these rules. Endpoint and administrator rules at 202 are untagged.
PRIORITY = "202"
PROTOCOL = "242"
MAIN_TABLE = "254"


def resolve_ipv4(domain):
    answers = socket.getaddrinfo(domain, None, socket.AF_INET, socket.SOCK_STREAM)
    return sorted({str(ipaddress.IPv4Address(row[4][0])) for row in answers})


def resolve_domains(config, previous):
    domains = set()
    for line in config.read_text().splitlines() if config.exists() else []:
        domain = line.split("#", 1)[0].strip().removeprefix("domain:").strip()
        if domain:
            domains.add(domain)
    current = {}
    for domain in sorted(domains):
        try:
            addresses = resolve_ipv4(domain)
        except socket.gaierror:
            addresses = []
        if addresses:
            current[domain] = addresses
        elif domain in previous:
            current[domain] = previous[domain]
    return current


def owned_rules():
    rules = json.loads(subprocess.check_output(["ip", "-j", "-N", "-4", "rule", "show"], text=True))
    owned = Counter()
    for rule in rules:
        if (str(rule.get("priority")) != PRIORITY or str(rule.get("protocol")) != PROTOCOL
                or str(rule.get("table")) != MAIN_TABLE or rule.get("src", "all") != "all" or "dst" not in rule):
            continue
        network = ipaddress.IPv4Network(rule["dst"])
        if network.prefixlen == 32:
            owned[str(network.network_address)] += 1
    return owned


def change_rule(action, address):
    subprocess.run(
        ["ip", "-4", "rule", action, "to", address + "/32", "lookup", "main", "priority", PRIORITY, "protocol", PROTOCOL],
        check=True,
    )


def reconcile(desired):
    owned = owned_rules()
    for addr in sorted(desired - owned.keys()):
        change_rule("add", addr)
    for addr, count in sorted(owned.items()):
        for _ in range(count - int(addr in desired)):
            change_rule("del", addr)


def refresh(config, state):
    cache = state / "bypass-dns.json"
    previous = json.loads(cache.read_text()) if cache.exists() else {}
    current = resolve_domains(config / "bypass-domains", previous)
    # Keep DNS evidence even if a kernel operation fails. The next pass reads
    # the kernel again and retries the incomplete changes.
    if current != previous:
        tmp = cache.with_suffix(".new")
        tmp.write_text(json.dumps(current) + "\n")
        tmp.replace(cache)
    endpoints = {line.partition(":")[0] for line in (config / "endpoints").read_text().splitlines()}
    desired = {str(ipaddress.IPv4Address(addr)) for addresses in current.values() for addr in addresses} - endpoints
    reconcile(desired)
    (state / "bypass.ips").unlink(missing_ok=True)


def main():
    import fcntl
    import os

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("refresh", "clear"))
    parser.add_argument("config", type=Path)
    parser.add_argument("state", type=Path)
    args = parser.parse_args()
    os.umask(0o077)
    try:
        args.state.mkdir(parents=True, exist_ok=True)
        with (args.state / "bypass.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            if args.action == "refresh":
                refresh(args.config, args.state)
            else:
                reconcile(set())
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(f"warp-ru: сверка маршрутов исключений не выполнена: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
