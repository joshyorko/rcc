"""Replay the test purge's behavioral faults in a disposable checkout (Linux)."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from xml.etree import ElementTree


CASES = [
    ("timer start", "common/elapsed.go", "started: time.Now(),", "started: time.Time{},",
     "./common", {"TestCanUseStopwatch": "elapsed_test.go:17: Expected false", "TestStopwatchReportsTimeSinceCreation": "reported 2562047h"}),
    ("overwrite existing carrier", "operations/carrier.go", "os.O_WRONLY|os.O_TRUNC|os.O_CREATE",
     "os.O_WRONLY|os.O_EXCL|os.O_CREATE", "./operations", {"TestCanUseCarrier": "Err:0x11"}),
    ("nested catalog", "htfs/directory.go", "err = dir.Lift(filepath.Join(path, name))",
     "_ = name\n\t\t_ = dir", "./htfs", {"TestHTFSspecification": "fs_test.go:30: Expected false", "TestLiftedFileSurvivesCatalogRoundTrip": "want a five-byte file"}),
    ("configured client proxy", "artifactprovider/http.go", 'if options.ProxyURL != "" {',
     'if options.ProxyURL != "" && options.Client == nil {', "./artifactprovider",
     {"TestHTTPProxyAndNoProxyRealRequests": "proxy hits=0", "TestHTTPOptionsUseProxyNoProxyAndCustomCAForRealRequests": "proxied request count=0"}),
    ("capacity receipt", "buildcoord/buildcoord.go", "Key: key, Status: c.capacityStatus(request), Generation:",
     "Key: key, Status: PrewarmReady, Generation:", "./buildcoord",
     {"TestPrewarmIsBoundedAndActionsNeutral": "prewarm: []buildcoord.PrewarmItem", "TestPrewarmHonorsPerKeyPriorityOrder": "priority prewarm statuses:"}),
    ("platform selection", "environmentartifact/platform_index.go", "return item.Artifact, nil",
     "return index.Artifacts[0].Artifact, nil", "./environmentartifact",
     {"TestPlatformIndexSelectsFromMultiPlatformBundleWithoutFallback": "want sha256:"}),
    ("review report", "scripts/deadcode_review.py", '                "- Behavior to preserve: " + "; ".join(brief["behavior_to_preserve"]),\n',
     "", "scripts.test_deadcode_review",
     {"test_parallel_experiment_requires_requirement_and_names_ignored_result": "'flattening' not found",
      "test_wizard_reuse_brief_preserves_defaults_input_and_bounds": "'default selection 1' not found", "test_test_only_adapter_consolidation_does_not_claim_production_use": "'exported API compatibility' not found"}),
    ("local build flags", "tasks.py", '    c.run("go build -ldflags -s -o build/ ./cmd/...")',
     '    c.run("go build -o build/ ./cmd/...")', "scripts.test_environment_artifact_tasks",
     {"test_local_binary_matches_release_build_flags": "'go build -ldflags -s -o build/ ./cmd/...' not found", "test_release_candidate_runs_complete_gate_sequence_via_invoke": "Expected: run('go build -ldflags -s -o build/ ./cmd/...')"}),
    ("packaged license", "blobs/assets/man/LICENSE.txt", "TERMS AND CONDITIONS FOR USE", "ALTERED LICENSE TERMS",
     "robot", {"LICENSE in documentation": "does not contain 'TERMS AND CONDITIONS FOR USE'", "Goal: Show rcc license information.": "ALTERED LICENSE TERMS"}),
]


def run_suite(root, suite, run_dir):
    run_dir.mkdir()
    env = dict(os.environ, CGO_ENABLED="0", TMPDIR=str(run_dir),
               ROBOCORP_HOME=str(run_dir / "home"), PYTHONDONTWRITEBYTECODE="1",
               PYTHONPATH=str(root / "scripts"))

    def run(args, **options):
        return subprocess.run(args, cwd=root, env=env, text=True, capture_output=True,
                              timeout=180, **options)

    if suite.startswith("./"):
        result = run(["go", "test", "-count=1", "-json", suite])
        events = [json.loads(line) for line in result.stdout.splitlines()]
        ran = {e["Test"] for e in events if e["Action"] == "run"}
        failed = {e["Test"] for e in events if e["Action"] == "fail" and e.get("Test")}
        diagnostics = {name: "".join(e.get("Output", "") for e in events if e.get("Test") == name)
                       for name in failed}
        crashed = any(e["Action"] == "build-fail" or
                      e.get("Output", "").startswith(("panic:", "fatal error:")) for e in events)
    elif suite == "robot":
        build = run(["go", "build", "-buildvcs=false", "-o", "build/rcc", "./cmd/rcc"])
        if build.returncode:
            raise RuntimeError(build.stderr)
        output = Path(env["TMPDIR"]) / "robot.xml"
        result = run([sys.executable, "-m", "robot", "--log", "NONE", "--report", "NONE",
                      "--output", str(output), "--test", "LICENSE in documentation",
                      "--test", "Goal: Show rcc license information.",
                      "robot_tests/documentation.robot", "robot_tests/fullrun.robot"])
        cases = ElementTree.parse(output).findall(".//test")
        ran = {t.get("name") for t in cases if t.find("status").get("status") in ("FAIL", "PASS")}
        failed = {t.get("name") for t in cases if t.find("status").get("status") == "FAIL"}
        diagnostics = {t.get("name"): t.findtext("status", "") for t in cases}
        crashed = False
    else:
        result = run([sys.executable, "-B", "-m", "unittest", "-v", suite])
        ran = set(re.findall(r"^(test_\w+) \(", result.stderr, re.MULTILINE))
        failed = set(re.findall(r"^FAIL: (test_\w+)", result.stderr, re.MULTILINE))
        diagnostics = {}
        for block in re.split(r"^FAIL: ", result.stderr, flags=re.MULTILINE)[1:]:
            diagnostics[block.split()[0]] = block.partition("AssertionError:")[2]
        crashed = bool(re.search(r"^ERROR:", result.stderr, re.MULTILINE))
    if crashed or not ran or result.returncode != (len(failed) if suite == "robot" else int(bool(failed))):
        raise RuntimeError(result.stdout[-2500:] + result.stderr[-2500:])
    return ran, {name: diagnostics[name] for name in failed}


def replay(root, scratch):
    clean = {}
    survived = []
    for index, (label, path, old, new, suite, detectors) in enumerate(CASES):
        run_dir = scratch / str(index)
        if suite not in clean:
            clean[suite], failures = run_suite(root, suite, scratch / f"clean-{index}")
            if failures:
                raise RuntimeError(f"Unmodified {suite} failed: {sorted(failures)}")
        target = root / path
        original = target.read_bytes()
        if original.count(old.encode()) != 1:
            raise ValueError(f"{label}: expected one matching source location in {path}")
        try:
            target.write_bytes(original.replace(old.encode(), new.encode()))
            ran, failures = run_suite(root, suite, run_dir)
        finally:
            target.write_bytes(original)
        if ran != clean[suite]:
            raise RuntimeError(f"{label}: control and faulty suites ran different tests")
        for name, diagnostic in failures.items():
            if name not in detectors or detectors[name] not in diagnostic:
                raise RuntimeError(f"{label}: unexpected failure in {name}: {diagnostic[:1500]}")
        if not failures:
            survived.append(label)
        print(f"{label}: {', '.join(sorted(failures)) or 'SURVIVED'}", flush=True)
    return int(bool(survived))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("revision", nargs="?", default="HEAD", help="commit whose tests and RCC source to exercise")
    args = parser.parse_args()
    sha = subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options",
                                   args.revision + "^{commit}"], text=True).strip()
    with tempfile.TemporaryDirectory(prefix="rcc-test-signals-") as tmp:
        scratch = Path(tmp)
        root = scratch / "rcc"
        subprocess.run(["git", "worktree", "add", "--detach", str(root), sha], check=True)
        try:
            subprocess.run(["rcc", "run", "-r", "developer/toolkit.yaml", "--dev", "-t", "assets"],
                           cwd=root, check=True)
            return replay(root, scratch)
        finally:
            subprocess.run(["git", "worktree", "remove", "--force", str(root)], check=True)


if __name__ == "__main__":
    sys.exit(main())
