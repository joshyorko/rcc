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

RCC reads Linux library dependencies and search paths from each ELF object's
`PT_DYNAMIC` table. It follows `DT_NEEDED` in order from each executable, with
a separate set of loaded libraries for each process. Two programs can therefore
use different versions of a private library with the same name.

For an import without `DT_RUNPATH`, RCC searches the importer's `DT_RPATH`
and then its loaders' inherited RPATHs, nearest first. Recorded
`LD_LIBRARY_PATH` follows. If the importer has RUNPATH, it uses the recorded
activation paths and then its own RUNPATH for direct imports. An empty
`LD_LIBRARY_PATH` adds no directories. Within a nonempty list, empty entries
depend on the working directory. Activation expands `$ORIGIN` relative to
the executable for all of its dependencies. RUNPATH is never
passed to a child. When a library is already loaded under the requested name,
subsequent imports check that selected copy against their version requirements.

On Linux amd64, glibc may select an optimized library from
`glibc-hwcaps/x86-64-v4`, `x86-64-v3`, or `x86-64-v2` before the base
copy in each directory. RCC checks the base search and every combination of
these levels present in the artifact. Each search follows its own dependencies.
An incompatible selected copy blocks publication even on a builder that cannot
use that optimization. Direct path imports bypass this search.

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
require section metadata to pass publication. The selected provider must
also expose the required GNU version definitions through its ELF sections.
These structural and version checks do not prove that every required symbol is
exported. Unversioned ELF imports do not identify their providing library; their
resolution can also depend on the executable or global loader scope.

Imports without proven internal resolution remain in `os.requiredLibraries`.
Workers check these names against their independently collected host-library
inventory; the list can therefore include both legitimate host prerequisites and
unresolved requirements. It is not a claim that every listed library exists.
Builder-process `LD_LIBRARY_PATH`, relative or empty search directories, unknown
loader tokens, and external search paths are not proof of internal resolution.
For objects without a known static loading chain, RCC checks possible plugin
loads using the inherited search paths of observed `dlopen` callers. A
plugin's declared closure is checked independently. The inventory cannot
infer which already-loaded libraries an application-selected plugin will
reuse without knowing its actual caller. If no
caller is identified, it checks their own search paths and recorded activation.
The inventory is scoped to processes launched from the artifact's own executable
roots and does not cover host executables loading prefix libraries, running
non-executable files explicitly through `ld.so`, dynamic `dlopen` paths from
environment variables, symbol interposition, or arbitrary launch wrappers. Host
library checks remain name-based; they do not certify each host library's symbol
ABI.

Architecture, native-only translation policy, libc family/version, required
shared libraries, CPU features, filesystem capabilities, Python identity, and
relocation version remain fail-closed compatibility checks.
