# Experimental package providers

Both environment formats require the scalar downgrade guard below. RCC v18.19.12 rejects this scalar before solving. Existing manifests retain their legacy decoder and blueprint representation.

```yaml
dependencies: rcc-provider-plan-v1
rcc:
  schema-version: 1
  layers:
    - provider: rattler
      channels: [local]
      packages: [python=3.12.15, pip=25.0.1, zlib=1.3.2]
    - provider: pip
      packages: [requests==2.32.5]
```

For native or polyglot dependencies, start with micromamba 2.10.0 or Rattler. Subsequent pip or uv layers target the staged interpreter. Pip defaults to 25.0.1 and uv to 0.9.26 in explicit plans. A UV tool lock selects a verified executable independently of the UV package visible to tasks. RCC checks existing file ownership before recording a PyPI layer. RCC takes cumulative snapshots before subsequent layers and runs post-install last. The artifact builder and v12 reader retain their existing names.

The Rattler helper implements protocol 1. It supports the RCC local channel and HTTPS channels through RCC’s configured alias. Remote use fails closed unless RCC has normal certificate verification enabled, revocation and legacy renegotiation overrides disabled, no `micromambarc` configuration, and an HTTPS channel alias; redirects are not followed. RCC preserves its existing corporate `NO_PROXY` matching when selecting the proxy. An explicit CA bundle is passed to the helper. For a development sidecar, build the Rust helper with the pinned toolchain and Cargo.lock, place it next to the candidate RCC and compile RCC with the linker variable `github.com/joshyorko/rcc/conda.rattlerHelperSHA256` set to that helper's SHA-256. An ordinary build has no digest. Installation verifies a private executable copy before use. The helper requires SHA-256 package records and disables hard links, copy-on-write links and link scripts; RCC reports this during installation. Choose micromamba for packages that require Conda link scripts. The [Linux link-script comparison](benchmarks/provider-link-script-policy.md) shows how equal installed records can produce different files. Rattler uses its shell activation implementation and installed prefix records. Native candidate CI embeds the locked helper, micromamba 2.10.0 and UV 0.9.26. Release preparation requires all five target payloads.

Keep `ROBOCORP_HOME/rattler-cache` writable only by the builder and trusted administrators. Each fresh helper process requests full validation of extracted packages before reuse. Regular files are checked against the sizes and SHA-256 digests supplied by package metadata. Legacy entries without a digest have only the recorded size or existence check. For symlinks, upstream checks the entry type, and the installer separately denies external symlinks. The local metadata is part of the trusted cache. Full validation cannot authenticate changes to both metadata and payload or protect the interval between checking and copying against an unauthorized writer. Use separate builder homes across trust boundaries and distribute verified RCC environments to workers. RCC requests owner-only permissions when creating this directory on Unix. Check existing permissions and inherited ACLs when provisioning a builder.

Renovate discovers official micromamba and UV release versions as one dependency-dashboard review group. Approval only allows update PR creation; automerge remains disabled. Version discovery does not update micromamba archive digests, UV per-platform archive hashes, generated embedded payloads, or the Rattler git revision/Cargo.lock. Those values are coupled to integrity checks and helper qualification, so update them manually as a reviewed, coordinated change; Renovate discovery is not a safe hash or lock updater.

The equivalent Actions shorthand keeps the dependency mapping inside the guarded section. RCC supports the syntax directly. Actions' current package compiler and executable admission require downstream changes before use.

```yaml
dependencies: rcc-provider-plan-v1
rcc:
  schema-version: 1
  package-managers: {conda: rattler, pypi: pip}
  channels: [local]
  dependencies:
    conda-forge: [python=3.12.15, pip=25.0.1, zlib=1.3.2]
    pypi: [requests==2.32.5]
```

## UV-managed Python

For a Python/PyPI-only environment, use the existing implicit UV-native manifest or start an explicit plan with a `uv-runtime` layer. The latter uses embedded UV by default and takes one exact Python package such as `python=3.12.11`. Pin a different UV tool portably with an exact `version: 0.13.13` on the `uv-runtime` or `uv` layer. In shorthand, set `rcc.uv-version: 0.13.13`; it applies to every UV provider in that plan and requires at least one. An unversioned `uv` layer inherits its `uv-runtime` owner's version and lock. The managed Python version and any task dependency on UV have separate pins.

Version-only pins resolve and verify the release for the current platform at build time, then retain the lock, archive and executable in the private tool cache. This keeps one manifest portable across Linux amd64/arm64, macOS amd64/arm64 and Windows amd64 without adding the provider executable to the task environment. A matching staged UV executable remains usable for a Conda-owned plan.

For a reviewed single-platform lock, use `rcc holotree uv-lock --version latest --output uv-lock.json`; an exact version can replace `latest`. Copy the resulting JSON object into the layer’s `tool-lock` field. Such a lock remains target-specific, and an explicit layer version must agree with its own lock.

Lock creation checks the official release tag and SHA-256 metadata over verified TLS and downloads the archive using the configured UV release mirror. A build with a populated verified tool cache can reuse that lock offline. Legacy version-only bootstrap retains the verified archive in the private UV cache. On warm reuse RCC checks the executable against that archive and probes its version. Keep the archive with the cache when provisioning an offline home. Retain previous locks for rollback. For UV 0.6.1, RCC ships the five historical archive checksums and can bootstrap directly from the archive mirror. Other versions require authenticated metadata when creating a lock. Set RCC_ENDPOINT_UV_METADATA to an approved HTTPS mirror of the release metadata API. Organizations that block the metadata endpoint can prepare explicit locks and distribute the verified tool cache ahead of time.

## Qualification boundaries

Provider activation is available to later provider layers and post-install commands,
then captured again after post-install so newly created hooks reach tasks and subprocesses.
Recorded prefix paths in activation values are rebased when an Artifact is acquired into
another home. RCC continues to control its own interpreter and executable search paths.

Conda package names alone do not establish ownership of a Python distribution. Ownership
checks use installed Python metadata while protecting all preexisting prefix files;
a native-only Conda package may share a name with a PyPI distribution when their files
and distribution metadata do not overlap.

Linux amd64 local-channel builds ran Python 3.12.15 and zlib 1.3.2, imported the test wheel through pip and uv, and executed OpenSSL 3.6.5. A separate consumer home with only RCC acquired and executed an exported artifact under permissive-local trust. The intermediate artifact digest was `sha256:d40a2d17e91e1614ee83ae33a8f79d0dfdc67c7667866ac1ac7c95954f8ed776`. Strict trust rejected the unsigned archive. The run used offline flags without network isolation.

On Linux, the synthetic HTTPS channel served metadata and archives through a CONNECT proxy with Basic authentication. Missing credentials and an untrusted CA both failed. Cross-platform runtime parity and complete signed artifact and performance qualification remain open. See [Actions admission](benchmarks/actions-provider-admission.md) and the [shard traffic receipt](benchmarks/sharded-local.json).


## Operator-selected native tools

An explicit micromamba or Rattler layer accepts `native-tool-pin` containing `version`, `target` (for example `linux_amd64`) and a lowercase `sha256` of the executable. Rattler additionally requires `protocol: "1"`. Operators preseed the approved binary under `ROBOCORP_HOME/provider-tools/TOOL/VERSION/TARGET/SHA256/` with its native name or provide the exact source through `RCC_MICROMAMBA_SOURCE` or `RCC_RATTLER_SOURCE`. RCC verifies the content and executes exact version and protocol probes. An operator-selected binary outside the native qualification matrix carries no RCC compatibility guarantee. External Rattler assets must implement RCC’s helper interface. There is no separate helper distribution service.
