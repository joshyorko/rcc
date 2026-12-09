# Environment Artifact v1 compatibility

Environment Artifacts are platform-specific. A worker must match the
manifest's operating system, architecture, RCC catalog platform, and v12
gzip/SHA-256 reader contract before it downloads or materializes content.

The RCC source platform matrix is:

| RCC platform | OS | Architecture | A→B runtime proof |
| --- | --- | --- | --- |
| `linux_amd64` | Linux | amd64 | supported |
| `linux_arm64` | Linux | arm64 | release gated on native A→B CI |
| `darwin_amd64` | macOS | amd64 | supported |
| `darwin_arm64` | macOS | arm64 | supported |
| `windows_amd64` | Windows | amd64 | supported |

`GOOS/GOARCH` equality is not, by itself, an artifact compatibility check.
The manifest also binds the catalog reader, storage encoding, relocation
features, and builder compatibility key into its immutable identity. An
unsupported platform or a platform mismatch is rejected before provider
objects are fetched, with the worker and artifact platform named in the
diagnostic.

Workers that are already opted into a machine-wide shared Holotree can select
the private, `ROBOCORP_HOME`-scoped lifecycle explicitly with
`RCC_HOLOTREE_MODE=private`. The default remains the existing user marker, so
ordinary v12 shared-Holotree behavior is unchanged when the variable is absent.

## Linux compatibility semantics

Linux Environment Artifact requirements do not copy the producer's `uname -r`
into an operating-system minimum. Linux has no single distribution product
version that can describe the user-space ABI across supported distributions,
so `os.minimumVersion` is the stable Linux family identity (`1`). The
user-space compatibility boundary is expressed by the recorded libc family and
minimum version, ELF-discovered required shared libraries, Python identity, and
CPU architecture/features.

`os.kernelMinimum` is the conservative RCC runtime floor, currently Linux
`3.15`. RCC's Linux artifact lifecycle uses `renameat2` with
`RENAME_NOREPLACE` for atomic no-replace publication; those capabilities were
introduced in Linux 3.15. A worker below that floor is rejected. A newer
producer kernel is not itself a requirement, so an artifact built on (for
example) Linux `7.1.8` can be acquired by a supported worker on Linux `5.14`
when its other recorded requirements are satisfied.

Linux library inventory reads each ELF object's `PT_DYNAMIC` table (`DT_NEEDED`,
`DT_RPATH`, and `DT_RUNPATH`) rather than section headers, and searches each
object's own `DT_RPATH` (when it has no `DT_RUNPATH`), recorded activation
`LD_LIBRARY_PATH`, and `DT_RUNPATH` in loader search order. Shared objects that
are not executables (`PT_INTERP`) and have no `DT_RUNPATH` may also search
`DT_RPATH` directories shared by every executable process root in the artifact
(executable `PT_INTERP` binaries that import `dlopen`/`dlmopen` or directly link
an artifact-owned library); when no such root exists, or any root has
`DT_RUNPATH` or no `DT_RPATH`, nothing is inherited. `$ORIGIN` and `${ORIGIN}`
resolve relative to the resolved object path in `DT_NEEDED`, `DT_RPATH`, and
`DT_RUNPATH`. Only case-sensitive paths resolving to regular ELF shared objects
inside the artifact count as internally satisfied; an unrelated matching
basename or a SONAME without a discoverable file does not. Internal symlinks
are supported. Wrong-class or wrong-machine ELF candidates are skipped so a
later native candidate can resolve.
Selected internal objects must match ELF class, byte order, and machine, and
provide non-weak GNU symbol versions requested by the importer. A selected
invalid or incompatible bundled object, or a direct path `DT_NEEDED` entry that
does not resolve inside the artifact, rejects metadata collection rather than
claiming that a host library could repair it.
These structural and version checks do not prove that every required symbol is
exported. Unversioned ELF imports do not identify their providing library; their
resolution can also depend on the executable or global loader scope.

Imports without proven internal resolution remain in `os.requiredLibraries`.
Workers check these names against their independently collected host-library
inventory; the list can therefore include both legitimate host prerequisites and
unresolved requirements. It is not a claim that every listed library exists.
Builder-process `LD_LIBRARY_PATH`, relative or empty search directories, unknown
loader tokens, and external search paths are not proof of internal resolution.
The inventory is scoped to processes launched from the artifact's own executable
roots and does not cover host executables loading prefix libraries, running
non-executable files explicitly through `ld.so`, dynamic `dlopen` paths from
environment variables, symbol interposition, or arbitrary launch wrappers. Host
library checks remain name-based; they do not certify each host library's symbol
ABI.

Architecture, native-only translation policy, libc family/version, required
shared libraries, CPU features, filesystem capabilities, Python identity, and
relocation version remain fail-closed compatibility checks.
