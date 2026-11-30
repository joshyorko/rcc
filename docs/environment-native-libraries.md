# Environment-owned native libraries on Linux

Installing a native library does not make every executable search for it.
`PATH` selects executables; the ELF loader resolves their shared libraries.
This also applies when a Conda owner (Rattler or micromamba) supplies libraries
and a later uv/PyPI layer supplies an independently linked executable.

## Explicit search entries

Ordered provider manifests can opt in to RCC-managed search entries:

```yaml
dependencies: rcc-provider-plan-v1
rcc:
  schema-version: 1
  linux-native-libraries: [libatomic.so.1]
  layers:
    - provider: rattler
      channels: [conda-forge]
      packages: [python=3.12, libatomic]
    - provider: uv
      packages: [your-consumer==1.0]
```

This illustrates the declaration, not qualification of a particular application
or package version. Legacy manifests and provider plans without this declaration
retain their existing loader environment. The shorthand `package-managers`
form accepts the same field under `rcc`.

The declaration is a list of exact ELF SONAMEs, not package names or paths.
RCC requires each name at `prefix/lib/<SONAME>`. An internal symlink to a
versioned regular ELF shared object is allowed; its SONAME must equal the
requested name. Missing files, escaping symlinks, duplicate/invalid names and
system ABI names such as `libc.so.6` are rejected. RCC does not resolve or
install missing transitive dependencies automatically: declare the additional
search entries the consumer needs. The list does not guarantee ABI compatibility.

After all provider layers complete and before post-install, RCC creates a
reserved `rcc_native_libraries` directory containing only relative links for
these names, and `rcc_native_libraries.json` containing the declaration.
Package collisions with either reserved path are rejected. RCC verifies the
runtime policy against `identity.yaml`, checks the exact directory membership,
links, containment and SONAMEs at execution, and derives an absolute search
path from the current prefix. Execution does not write to the environment.
Prefixes containing `:`, `;`, `$`, CR or LF are rejected because the loader
would parse or expand them differently from a literal filesystem path.

At the user execution boundary, RCC replaces `LD_LIBRARY_PATH` with this one
selective directory. It removes all inherited, injected or saved-activation
variables beginning with `LD_`, and `GLIBC_TUNABLES`. This deliberately removes
preload/audit/debug overrides as well as inherited library search paths;
empty entries and the caller's working directory are not appended. Other
environment variables retain their existing behavior. The RCC process itself
and provider-tool execution are not modified. This policy cannot undo loader
injection that happened before RCC started.

The policy applies to post-install commands, later `rcc run` tasks and their
subprocesses, exported `holotree variables`, and acquired Artifact `env exec`.
A task may subsequently change its own environment or delegate to another
program: RCC does not sandbox it. Provider installation and activation-capture
tools do not receive this search policy. Activation hooks are separate from
native-library discovery; ordinary activation is not a promise to add
`prefix/lib` to the loader search path.

## Limits and compatibility

This contract restricts **RCC-added search entries**, not all library resolution.
ELF RPATH/RUNPATH, absolute DT_NEEDED entries, `dlopen` paths, already loaded
objects and the system loader's normal rules remain effective. In particular,
an allowed DSO's own RUNPATH may find an undeclared transitive dependency.
The regression suite retains a working counterexample. On glibc, loading a
DSO through a selective symlink also makes its `$ORIGIN` the selective
directory. A DSO whose relative RUNPATH expects its original `lib` directory
can therefore fail under this opt-in. Qualify the complete library set; the
initial supported case uses declared direct/transitive SONAMEs without DSO
search metadata. Existing origin-dependent DSO layouts are not generally
supported by this mechanism. Do not treat this
mechanism as a complete dynamic-loader allowlist or a security sandbox.

Consumer-packaged relative RUNPATH remains a valid alternative. Each shared
object must account for its own direct dependencies; an executable's RUNPATH
does not automatically apply to dependencies of its dependencies. RCC does not
patch or rebuild third-party executables. Legitimate OS dependencies, including
the dynamic loader and libc, remain required. Secure-execution/setuid behavior,
other operating systems, other loader implementations and incompatible
architectures/ABIs are not qualified by the Linux glibc fixture.

The declaration participates in canonical blueprints and every cumulative
provider restore key, and survives freeze/serialization. Existing environments
without it cannot be reused as opted-in successes. The generated links and
policy contain no builder prefix, so Holotree restore and Artifact relocation
recompute the runtime search directory without mutating frozen files.

Opted-in Artifacts require `linux-native-library-search-v1`. Older readers reject
that feature rather than admitting an Artifact and silently ignoring its
execution policy. Default Artifacts retain their existing empty feature list.
The candidate also rejects a manifest whose execution features differ from its
blueprint. Reverting to older RCC requires a manifest without the opt-in and a
new build; do not edit a frozen environment to remove the feature marker.

## Diagnosis and replay

Inspect ELF metadata with `readelf -d <executable>` and `readelf -d <library>`;
distinguish NEEDED, SONAME, RPATH and RUNPATH. Record actual loaded paths with
a synthetic consumer using `dladdr`, or trace the loader in a disposable child.
A package inventory proves presence, not resolution. A host-present success
does not qualify environment-owned resolution.

Run the native unit regressions with a Linux C compiler available:

```sh
CGO_ENABLED=0 go test ./conda -run '^TestNativeLibraryPolicy' -count=1 -v
```

The compiler is a fixture builder, not a Go CGO dependency. The fixture has
unique direct/transitive SONAMEs and an executable deliberately lacking
RPATH/RUNPATH. It covers missing dependencies, internal/external aliases,
selective membership, inherited overrides, policy identity and relocation.

For the offline provider/CLI comparison, prepare verified cached Conda archives
for Python 3.12.15, uv 0.9.26 and their dependencies, and run:

```sh
python3 scripts/qualify_native_libraries.py \
  --baseline /absolute/path/to/released-rcc \
  --candidate /absolute/path/to/candidate-rcc \
  --cache /absolute/path/to/verified-conda-package-cache \
  --scratch /absolute/path/to/task-scratch/qualification --artifact
```

The script creates a local native Conda package and a wheel containing the
native consumer. It uses private RCC homes, records ELF metadata, package
hashes, actual resolution and cold/warm timings, compares Rattler/micromamba,
and includes a disposable host-present control. It never changes host libraries.
The equivalent Robot acceptance suite is `robot_tests/native_libraries.robot`;
set `RCC_NATIVE_LIBRARY_CANDIDATE`, `RCC_NATIVE_LIBRARY_BASELINE`,
`RCC_NATIVE_LIBRARY_CACHE` and `RCC_NATIVE_LIBRARY_SCRATCH` explicitly. The
scratch filesystem must have at least 20 GiB free. The suite captures process
streams to files to avoid Robot Framework 6.1.1 pipe backpressure.

The caller owns and removes the scratch directory after retaining required
receipts. No external application manifests, logs or data are fixture inputs.
