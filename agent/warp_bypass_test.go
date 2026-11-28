package agent

import (
	"os/exec"
	"testing"
)

func TestWARPBypassReconcilesLiveRules(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		python, err = exec.LookPath("python")
	}
	if err != nil {
		t.Skip("Python unavailable")
	}
	cmd := exec.Command(python, "-c", `
from collections import Counter
import json
from pathlib import Path
import runpy
import socket
import subprocess
import tempfile

module = runpy.run_path("warp-ru/files/warp-bypass.py")["refresh"].__globals__
with tempfile.TemporaryDirectory() as tmp:
    state = Path(tmp)
    domains = state / "bypass-domains"
    domains.write_text("domain:a.example\nb.example # secondary\nc.example\n")
    endpoint = "192.0.2.1"
    (state / "endpoints").write_text(endpoint + ":443\n")
    old = ["192.0.2." + str(n) for n in range(10, 17)]
    legacy = state / "bypass.ips"
    legacy.write_text("\n".join(old))
    answers = {"a.example": old[:3] + [endpoint], "b.example": old[2:5], "c.example": old[5:]}
    live = Counter()
    operations = []
    failed = {old[3]}

    def resolve(domain):
        if domain not in answers:
            raise socket.gaierror("fixture DNS unavailable")
        return answers[domain]

    def change(action, address):
        if address in failed:
            raise subprocess.CalledProcessError(1, "ip")
        operations.append((action, address))
        live[address] += 1 if action == "add" else -1
        if not live[address]:
            del live[address]

    module["resolve_ipv4"] = resolve
    module["owned_rules"] = live.copy
    module["change_rule"] = change

    def refresh():
        module["refresh"](state, state)

    try:
        refresh()
    except subprocess.CalledProcessError:
        pass
    else:
        raise AssertionError("expected a simulated kernel failure")
    assert set(live) < set(old) and legacy.exists()
    assert json.loads((state / "bypass-dns.json").read_text())["b.example"] == old[2:5]
    failed.clear()
    del answers["b.example"]
    refresh()
    assert set(live) == set(old) and not legacy.exists()

    operations.clear()
    refresh()
    assert not operations
    del live[old[-1]]  # rule disappeared without a change in DNS
    refresh()
    assert operations == [("add", old[-1])]

    module["reconcile"](set())  # service stop
    assert not live
    refresh()  # restart while b.example still cannot resolve
    assert set(live) == set(old)

    moved = "192.0.2.90"
    answers["a.example"] = [moved]
    domains.write_text("domain:a.example\nb.example\n")  # c.example explicitly removed
    refresh()
    assert set(live) == {moved, *old[2:5]}
    assert endpoint not in live
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("WARP bypass reconciliation: %v\n%s", err, out)
	}
}
