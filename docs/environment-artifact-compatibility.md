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
`DT_RPATH`, and `DT_RUNPATH`) from file-backed load segments, including adjacent segments or
overlapping segments with consistent file offsets. RCC searches each
object's own `DT_RPATH` (when it has no `DT_RUNPATH`), recorded activation
`LD_LIBRARY_PATH`, and `DT_RUNPATH` in loader search order. For a shared object without `DT_RUNPATH`, RCC checks the ordered
`DT_RPATH` of each executable that can load artifact code. A root with no
inheritable directories contributes an empty search of its own. Other roots
keep their directories and their search order. With no roots, RCC checks the
object without inheritance. An executable counts as a root when it has
`PT_INTERP`, has execute permission, and imports `dlopen`/`dlmopen` or can
link an artifact library directly.

An earlier external or process-dependent directory can shadow a later bundled
library. In that case the library stays on the host requirements list.
`$ORIGIN` and `${ORIGIN}` use the resolved executable path for a program and
the opened filename for a shared object, including a shared-object symlink.
Only case-sensitive paths resolving to regular ELF shared objects
inside the artifact count as internally satisfied; an unrelated matching
basename or a SONAME without a discoverable file does not. Internal symlinks
are supported. Wrong-class or wrong-machine ELF candidates are skipped so a
later native candidate can resolve.
Selected internal objects must match ELF class, byte order, and machine, and
provide non-weak GNU symbol versions requested by the importer. A selected
invalid or incompatible bundled object, or a direct path `DT_NEEDED` entry that
does not resolve inside the artifact, rejects metadata collection rather than
claiming that a host library could repair it.
A sectionless importer can declare GNU version requirements in its dynamic
table. If those requirements name a selected bundled library and RCC cannot
verify its versions, publication fails. A matching library can therefore
require section metadata to pass publication.
These structural and version checks do not prove that every required symbol is
exported. Unversioned ELF imports do not identify their providing library; their
resolution can also depend on the executable or global loader scope.

Imports without proven internal resolution remain in `os.requiredLibraries`.
Workers check these names against their independently collected host-library
inventory; the list can therefore include both legitimate host prerequisites and
unresolved requirements. It is not a claim that every listed library exists.
Builder-process `LD_LIBRARY_PATH`, relative or empty search directories, unknown
loader tokens, and external search paths are not proof of internal resolution.
RCC checks every applicable root conservatively. It does not track which roots
reach a particular library or use intermediate loaders' inherited search paths.
A working bundle can therefore retain a host requirement. An intermediate
library's inherited path can also select a different library before the
executable's path. The current inventory cannot verify that case.
The inventory is scoped to processes launched from the artifact's own executable
roots and does not cover host executables loading prefix libraries, running
non-executable files explicitly through `ld.so`, dynamic `dlopen` paths from
environment variables, symbol interposition, or arbitrary launch wrappers. Host
library checks remain name-based; they do not certify each host library's symbol
ABI.

Architecture, native-only translation policy, libc family/version, required
shared libraries, CPU features, filesystem capabilities, Python identity, and
relocation version remain fail-closed compatibility checks.
