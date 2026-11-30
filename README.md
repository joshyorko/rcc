# RCC: repeatable execution environments

[![Build (caching)](https://github.com/joshyorko/rcc/actions/workflows/rcc.yaml/badge.svg)](https://github.com/joshyorko/rcc/actions/workflows/rcc.yaml)
[![Lint](https://github.com/joshyorko/rcc/actions/workflows/lint.yml/badge.svg)](https://github.com/joshyorko/rcc/actions/workflows/lint.yml)
[![codecov](https://codecov.io/gh/joshyorko/rcc/branch/main/graph/badge.svg)](https://codecov.io/gh/joshyorko/rcc)
[![Release](https://img.shields.io/github/v/release/joshyorko/rcc)](https://github.com/joshyorko/rcc/releases)

RCC (Repeatable, Contained Code) is a single-binary CLI that builds and runs
reusable dependency environments for automation projects. Declare your tasks and
dependencies, then run them without installing Python on the host.

RCC coordinates package providers and caches environments in Holotree so later
runs can reuse them. Environment Artifacts let you distribute those environments
separately from project code. RCC is not a container runtime or an OS sandbox;
tasks run as ordinary host processes.

## Install

On Linux or macOS with Homebrew:

```sh
brew tap joshyorko/tools
brew install --cask rcc
```

For direct downloads, including Windows, choose your platform on the
[official Releases page](https://github.com/joshyorko/rcc/releases/latest).
Follow [download verification](docs/release-process.md#verify-a-release-download)
before replacing an installed executable. Release asset digests and the
[Homebrew cask](https://github.com/joshyorko/homebrew-tools/blob/main/Casks/rcc.rb)
are the sources for checksums; this README does not duplicate them.

Running any RCC command initializes `ROBOCORP_HOME`. To try RCC with separate
state and a private Holotree, set these variables before your first command:

```sh
export ROBOCORP_HOME="$HOME/.rcc-quickstart"
export RCC_HOLOTREE_MODE=private
rcc --version
```

## Run your first project

In a new directory, create these three files. The first run needs network access
to download the declared dependencies. No cloud account is required.

`conda.yaml`:

```yaml
channels:
  - conda-forge
dependencies:
  - python=3.12.11
```

`robot.yaml`:

```yaml
tasks:
  Hello:
    shell: python task.py
condaConfigFile: conda.yaml
artifactsDir: output
PATH:
  - .
PYTHONPATH:
  - .
```

`task.py`:

```python
import platform

print(f"Hello from RCC! Python {platform.python_version()}")
```

Run the task:

```sh
rcc run -r robot.yaml -t Hello
```

The task prints `Hello from RCC! Python 3.12.11`. Run the same command again to
reuse the cached environment. This manifest uses the legacy-compatible format;
existing robot projects do not need to adopt a provider plan.

Continue with the [quickstart](docs/quickstart.md) for a local Environment Artifact
walkthrough, or see [explicit provider plans](docs/package-providers.md) for
advanced dependency configuration.

## What RCC manages

- **Dependency environments.** RCC resolves dependencies, constructs environments,
  and restores them for task execution.
- **Cached reuse.** Holotree stores reusable environment content and avoids
  rebuilding unchanged dependencies on each run.
- **Package providers.** Legacy manifests keep their existing interpretation,
  including the implicit uv-native path for Python-only environments. Explicit
  plans select ordered micromamba, Rattler, pip, `uv-runtime`, and uv layers.
  These layers have different roles and restrictions. For example, Rattler
  disables Conda link scripts; use micromamba for packages that need them.
  See [provider configuration and qualification](docs/package-providers.md).
- **Environment distribution.** Publish, acquire, and execute platform-specific
  Environment Artifacts, or transfer signed offline archives. See the
  [artifact guide](docs/providers.md) and [trust requirements](docs/environment-artifact-trust.md).

## Platforms and qualification

The [release assets](https://github.com/joshyorko/rcc/releases/latest) publish
executables for these targets:

| Operating system | Architecture | RCC executable |
| --- | --- | --- |
| Linux | x86_64 | `rcc-linux64` |
| Linux | ARM64 | `rcc-linuxarm64` |
| macOS | Intel x86_64 | `rcc-macos64` |
| macOS | Apple Silicon ARM64 | `rcc-macosarm64` |
| Windows | x86_64 | `rcc-windows64.exe` |

A published binary does not qualify every provider combination or native library.
Environment Artifacts are platform-specific. Check the
[compatibility requirements](docs/environment-artifact-compatibility.md),
[provider limitations](docs/package-providers.md#qualification-boundaries), and
[artifact qualification evidence](docs/benchmarks/provider-artifact-qualification.md).
Release preparation requires [native runtime receipts](docs/release-process.md)
for each target.

RCC-managed dependencies still rely on compatible host OS libraries, ABI, and
native loaders. Use a container or OS sandbox when you need filesystem, network,
or process isolation.

## Security and operations

Remote artifact execution uses separate artifact-signing and metadata trust
roots, with retained rollback state. Transport authentication does not replace
those checks. Follow the [remote trust setup](docs/providers.md#signed-artifacts-for-remote-clients)
before distributing environments to workers.

Release checksums do not establish a vendor-signing guarantee. Read the
[binary signing limits](docs/release-process.md#signing-limits).
Artifact object inventories are [not installed-package SBOMs](docs/environment-artifact-trust.md#rcc-object-inventory-and-package-sbom).
Telemetry is disabled by default.

## Documentation and contributing

- [Documentation hub](docs/README.md), [configuration recipes](docs/recipes.md),
  and built-in CLI help (`rcc --help`).
- [Holotree architecture](docs/holotree.md) and [troubleshooting](docs/troubleshooting.md).
- [Release verification and publication](docs/release-process.md) and [changelog](docs/changelog.md).
- [Contributing](CONTRIBUTING.md) and [build instructions](docs/BUILD.md).

Run `rcc docs --help` to browse manuals embedded in the binary.

## Acknowledgements and license

RCC was originally created by the Robocorp team and released as open source
under the Apache 2.0 license. Historical open-source lineage through the last
upstream revision is preserved in [`admariner/rcc`](https://github.com/admariner/rcc).
This fork, [`joshyorko/rcc`](https://github.com/joshyorko/rcc), is the active,
independently maintained open-source continuation.

Licensed under the [Apache License 2.0](LICENSE).
