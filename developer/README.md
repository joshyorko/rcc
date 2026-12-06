# Developer setup helper

To give idea, what is needed to develop rcc. This is bootstrapping rcc
development with older version of rcc. So, you really need older rcc
installed somewhere available in PATH.

This developer toolkit uses both `tasks:` and `devTasks:` to enable tools.
Pay attention for `--dev` flag usage.

## One task to test the thing with robot

```
rcc run -r developer/toolkit.yaml -t robot
```

Then see `tmp/output/log.html` for possible failure details.

## Some developer tasks

### Environment artifact gates

Use the existing contained tasks `artifactFocused`, `artifactRace`,
`artifactVertical`, `artifactRobot`, `goVet`, `binaryInventory`, `selfHost`, and
`releaseCandidate` for artifact and release-hardening checks. `goVet` accepts
only the exact known legacy finding set and fails on new diagnostics. The Robot
acceptance gate and the race/real-vertical/self-host/release-candidate gates
are Linux-only; run them on Linux. `artifactFocused` has no task-level platform
guard. Standard, Python, and extended templates require no special
artifact authoring model.

Use the installed/released RCC → `developer/toolkit.yaml` → candidate
build/test path for normal development and promotion, then validate
`build/rcc` in a fresh `ROBOCORP_HOME` through `developer/toolkit.yaml` and
build/test it again. Direct `go` or `inv` commands are tight diagnostic/TDD
fallbacks, not the primary promotion gates when a toolkit task exists.

### Unit tests

```
rcc run -r developer/toolkit.yaml --dev -t unitTests
```

You can also run tests running `invoke` directly from your CLI, or run `go test` - when running unit tests
outside of `invoke` however, make sure `GOARCH` env variable is set to `amd64`, as some tests may rely on it.

### Replay the test purge on Linux amd64

Run the fault checks from the checkout containing the replay tool. Pass a commit to test its source and its tests together. With no argument, the task checks `HEAD`.

```sh
rcc run -r developer/toolkit.yaml --dev -t verifyTestSignals -- HEAD
```

The task prepares assets in a temporary Git worktree, checks each unmodified suite, then changes one behavior at a time. A detected fault must fail the expected assertion. The task prints `SURVIVED` when a suite accepts a fault and exits nonzero if any survive. Source edits, builds and Robot outputs stay in the temporary checkout or its scratch directory. Localhost HTTP and the normal RCC and Go caches are required.

To compare the original suite, first purge, and repaired tests, run the command with `c090b346`, `c642cec9`, and `4fa087b5` respectively. The probes cover the listed faults only. For the separate bounded readiness check, use the [materialization model and Go drives](../docs/skills/verify-materialization/SKILL.md#drive).

### Building the thing for local OS

```
rcc run -r developer/toolkit.yaml --dev -t local
```

### Building the thing (all OSes)

```
rcc run -r developer/toolkit.yaml --dev -t build
```

### Update documentation TOC

```
rcc run -r developer/toolkit.yaml --dev -t toc
```

### Show tools

```
rcc run -r developer/toolkit.yaml --dev -t tools
```

### Format and lint Go code

```
rcc run -r developer/toolkit.yaml --dev -t format
rcc run -r developer/toolkit.yaml --dev -t lint
rcc run -r developer/toolkit.yaml --dev -t lintAll
rcc run -r developer/toolkit.yaml --dev -t lintFix
```

`lint` and `lintFix` operate on changed code. `lintFix` applies only fixes
supported by golangci-lint, so review its diff before committing. `lintAll`
reports the repository-wide backlog and exits nonzero while findings remain.

## Dependencies

Needed dependencies are visible at `developer/setup.yaml` file.
