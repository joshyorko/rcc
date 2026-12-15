# Rattler helper boundaries

The helper uses the `conda/rattler` Git revision pinned in `Cargo.toml` and
`Cargo.lock`; registry dependencies are locked with checksums. Build with the
pinned Rust toolchain and `cargo build --release --locked`. A lockfile and
revision identify inputs, but do not independently attest source provenance or
the resulting binary. Release builds verify the embedded default against its embedded digest. Development builds that load a sidecar require a separately configured helper SHA-256.

Protocol 1 reads local `repodata.json` files for the native subdir and noarch.
The solver explicitly uses strict channel priority. It requires SHA-256 on
every package record, checks that archive paths resolve inside the channel,
disables link scripts and denies external symlinks. Packages requiring link
scripts may therefore be unusable. Package metadata and local channel contents
must themselves come from a trusted source; hashes in that metadata do not
authenticate it.

Protocol 1 can query exclusively HTTPS channels when `network.allow_https` is
true. The gateway enables sharded repodata and recursive dependency queries.
The HTTP client disables ambient proxies and redirects, uses rustls, and can add
certificates from `network.ca_bundle_pem`. Selected archives must have SHA-256
and belong to their originating HTTPS channel. RCC resolves the profile proxy
and bypass rules for that origin. A username and password in the configured
HTTPS channel alias select Basic authentication. RCC passes credentials on the
helper's stdin and removes them from the channel URL. The helper attaches the
header only to requests inside the configured channel paths. Mixed local and
remote channels and custom revocation settings remain unsupported. Metadata
remains trusted input. The Linux synthetic fixture verifies proxy CONNECT,
authenticated metadata and payload requests, and rejects an untrusted CA.

Upstream references: [pinned solver](https://github.com/conda/rattler/blob/fa471774d9975a65febae10d8405637f89d2ba85/crates/rattler_solve/src/lib.rs),
[Rattler book networking](https://github.com/prefix-dev/rattler-book/blob/main/book/src/deep-dive-networking.md),
and [installation](https://github.com/prefix-dev/rattler-book/blob/main/book/src/ch07-install.md).
The book illustrates a separate application, not this helper's capabilities.

## Opt-in Conda dependency locks

Use a single guarded Rattler layer. For example, put the following in
`conda.yaml` beside a `robot.yaml` that selects it in `environmentConfigs`.

```yaml
dependencies: rcc-provider-plan-v1
rcc:
  schema-version: 1
  layers:
    - provider: rattler
      channels: [conda-forge]
      packages: [python=3.12.11]
```

```yaml
tasks:
  Probe:
    shell: python -c "import sqlite3, _ssl"
environmentConfigs: [conda.yaml]
artifactsDir: output
```

```sh
rcc env lock -e robot.yaml --target linux-64,linux-aarch64,osx-64,osx-arm64,win-64 -o rcc.lock.json
rcc env lock -e robot.yaml -o rcc.lock.json --check
rcc run -r robot.yaml -t Probe --locked rcc.lock.json
rcc env publish --robot robot.yaml --provider local --json --locked rcc.lock.json
```

Generation replaces the whole file atomically. Repeat with the complete target
list to update. The default is linux-64. Review the diff and protect the lock
like source code. Check validates the native selection without solving,
installing or downloading remote archives. A first HTTPS install still needs
the exact archives. For an offline local channel, use `channels: [local]` and
point each private home's `channel` at the same immutable absolute directory
with `channeldata.json`, subdirectories and packages. Generation also needs
repodata. The local paths are part of the records and are visible in the lock.
Do not use paths or endpoint URLs containing sensitive information.

RCC also accepts the guarded layer in `package.yaml` with a top-level
`name: example`. Use `env lock -e package.yaml` and `env publish --environment
package.yaml` for this RCC input. Downstream Actions runners do not select the
new flag automatically. Post-install, mixed layers, uv-runtime, pip,
micromamba, unmanaged spaces and remote Holotree restore are unsupported.
Omitting the flag preserves ordinary unlocked behavior even beside a lockfile.

### Selection and trust

Only Linux x86_64 replay is enabled. All five resolution targets use fixed
virtual packages, independent of the generating machine. Linux assumes kernel
4.18, glibc 2.17 and Unix 0. macOS assumes 11 and Unix 0. Windows assumes
version 10. Archspec version 1 uses x86_64, aarch64 for Linux ARM, and
arm64 for Apple Silicon. Native replay also checks the graph against the
detected host. A change to the policy, helper or selected target needs a new
lock or compatible toolchain. No cache deletion or global epoch is required.

The helper's `dependency-lock` subcommand accepts protocol 2 for resolve,
check and install. Legacy calls retain protocol 1. An older CLI cannot honor
`--locked`, and an old helper cannot accept the subcommand. Treat either error
as fatal. The 4 MiB canonical JSON envelope binds normalized intent and the
generating provider policy to a separate Rattler v7 document and SHA-256 per
target. The selected digest changes the layer policy and blueprint. Unrelated
target updates do not change that key. Digests detect inconsistency, not
malicious replacement of the lock and its digests. Verify provenance separately.

The solver runs only during generation. Replay checks binary record closure,
virtual requirements, constraints, channels and hashes. Local packages are
hashed before reuse. Installation compares the resulting prefix records before
success. The stored inputs cannot guarantee reproducible outputs or authenticate
repository metadata. The artifact retains its own digest and trust requirements.

On Linux x86_64 with a C compiler, run `python3 tests/dependency_lock.py
target/debug/rcc-rattler-helper /absolute/new/fixture` from `helper` for the
offline five-target fixture. Its native executable uses the build host's libc.
