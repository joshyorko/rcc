---
name: verify-blueprint-inputs
description: Verify RCC blueprint input order and identity when changing robot configuration, holotree arguments or provider merge rules.
---

# Verify blueprint inputs

Keep the first spelling of each resolved local path in robot-first order.
Repeating a provider plan makes RCC reject a valid environment. Dropping a distinct
file can hide a forbidden merge or lose classic dependencies.

## Run the check

Prepare assets with the [development toolkit](../rcc-development/SKILL.md).
From the repository root, run the real Go implementation with Go 1.26.9.

```sh
GOTOOLCHAIN=go1.26.9 CGO_ENABLED=0 go test -count=1 ./htfs -run '^(TestRobotBlueprintsBounded|TestComposeFinalBlueprintWithRobot)$'
```

[TestRobotBlueprintsBounded](../../../htfs/commands_test.go) enumerates every list of zero through three arguments with and without a robot.
It assigns spellings to known files independently of the production path resolver.
The two files have identical bytes. The inputs include a relative path, an absolute
path, a symlink, two spellings of the second file and a missing path.
The check preserves each missing argument for the reader to diagnose.
It covers 518 cases, or 312 when symlink creation fails. Run with `-v` to see exclusions.

`TestComposeFinalBlueprintWithRobot` checks representative provider hashes,
distinct-file rejection and classic merging. Only the input lists are exhaustive.
Assume a stable local directory. This check excludes concurrent replacement,
hard links, case folding, remote reads and environment installation.

## Diagnose a failure

Read the reported robot and argument list in order. Check the fixture paths
on the failing filesystem before changing the expected result.
If the robot selects `conda.yaml` and the caller passes its absolute path,
two entries cause [ComposeFinalBlueprint](../../../htfs/commands.go) to call
[Environment.Merge](../../../conda/condayaml.go) on the same plan.
Reproduce that case with `rcc holotree variables conda.yaml --json` in the robot directory.

To check sensitivity, use a temporary Go overlay to disable duplicate detection
without editing the checkout. Run this in Bash after the passing check.

```bash
(
  set -euo pipefail
  scratch=$(mktemp -d "${TMPDIR:-/tmp}/codex-blueprints-$(date +%F)-XXXXXX")
  trap 'rm -rf "$scratch"' EXIT
  sed 's/if seen\[path\] {/if false \&\& seen[path] {/' htfs/commands.go > "$scratch/broken.go"
  printf '{"Replace":{"htfs/commands.go":"%s/broken.go"}}' "$scratch" > "$scratch/overlay.json"
  if GOTOOLCHAIN=go1.26.9 CGO_ENABLED=0 go test -count=1 -overlay="$scratch/overlay.json" ./htfs -run '^TestRobotBlueprintsBounded$' > "$scratch/log" 2>&1; then
    exit 1
  fi
  grep -F 'args=["a.yaml" "a.yaml"]: got ["a.yaml" "a.yaml"], want ["a.yaml"]' "$scratch/log"
)
```

Repeat the passing check without the overlay. A compiler failure does not count.

## Synchronization

Last checked at `ebfb7596ce67be5a7fa305bc30810bb88ee9c349` on Linux amd64.
Recheck [RobotBlueprints and ComposeFinalBlueprint](../../../htfs/commands.go),
[CondaConfigFile](../../../robot/robot.go), [ReadPackageCondaYaml](../../../conda/packageyaml.go)
and [Environment.Merge](../../../conda/condayaml.go) when their contracts change.
For an intended change, update the fixture identities, bounds and counterexample together.
Advance the commit only after reviewing the bindings and replaying pass, failure and pass.
