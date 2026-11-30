# Native dependencies across package providers

An installed executable and an installed shared library are not sufficient to
establish runtime linkage. RCC composes package providers into a prefix; it does
not rewrite arbitrary native binaries or promise ABI compatibility between
independently published packages.

For a wheel executable installed into `bin/` that intentionally consumes a
compatible Conda library in `lib/`, the Linux packaging fix is a relative ELF
`RUNPATH` of `$ORIGIN/../lib`. Set it when linking the **wheel's executable**,
for example with the compiler argument `-Wl,--enable-new-dtags,-rpath,$ORIGIN/../lib`
(quote the argument in a shell). Do not apply this path to every binary:
extension modules and private wheel libraries have different relative layouts.
Dependencies of shared libraries need their own correct search metadata;
`RUNPATH` is not transitive. The producer must qualify its actual ABI and layout.

This is a proposed upstream packaging change, not an RCC runtime change or a
claim that an unidentified third-party wheel has been repaired. Issue
[#313](https://github.com/joshyorko/rcc/issues/313) supplies no distributable
application wheel or exact affected package version. The regression below
qualifies the stated defect class with synthetic packages. Applying it to the
original application still requires identifying and rebuilding its package.

[Conda's shared-library contract](https://docs.conda.io/projects/conda-build/en/latest/resources/use-shared-libraries.html)
uses relative search metadata and advises against environment-wide loader-path
overrides. The [wheel installation contract](https://packaging.python.org/en/latest/specifications/binary-distribution-format/)
spreads `.data/scripts/` into the interpreter's scripts directory; it does not
require repair of ELF linkage. A generic RCC loader-path override would change
library selection for unrelated subprocesses and cannot establish ABI safety.

## Reproduce and qualify

Run on a Linux development host with GCC, readelf, Docker, Python 3.10+, an
assembled RCC release, and verified cached Conda archives. Use an existing glibc
container image compatible with the compiler's minimum glibc requirement; pin
its image digest for repeatable qualification. Check disk capacity first.

```sh
python3 scripts/qualify_native_resolution.py \
  --rcc /absolute/path/to/released/rcc \
  --cache /absolute/path/to/verified/pkgs \
  --image postgres:16.16-bookworm \
  --scratch-parent /absolute/path/to/task-scratch \
  --artifact
```

The regression makes a local Conda package containing a unique SONAME and a
platform-tagged wheel containing its consumer executable. Only the executable's
link flags change between broken and repaired packages. It runs both
micromamba → uv and Rattler → uv using the ordinary provider-plan schema.
No external application, library filename declaration, host library copy, or
new schema field is needed. Conda seed archives are size/digest verified by the
existing local-channel helper; package installation uses local inputs.

Disposable read-only, network-disabled containers test the installed executable
with and without a library mounted at a system lookup location. `dladdr` reports
the actual selected object, not merely successful startup. The broken package
must fail without the host copy and select the host copy when present. The fixed
package must select the managed library in both controls. No workstation system
library is installed, removed, or hidden.

The fixed package must also pass post-install, RCC task → Python subprocess
execution, warm no-build Holotree reuse, and Holotree integrity checks. With
`--artifact`, the existing signed Artifact qualification additionally checks
wrong-authority rejection, offline restore to a different home, execution of the
native consumer from that restored prefix, and warm materialization reuse.
The regression creates and deletes its environments beneath `--scratch-parent`.

## Diagnostics and platform prerequisites

On Linux, inspect the failing executable with `readelf -d` for `NEEDED` and
`RUNPATH`, and inspect the provider-owned library's SONAME, architecture and
exported symbol versions. Use `LD_DEBUG=libs` for a trusted failing subprocess to
see lookup attempts. A library-not-found error differs from a symbol-version or
wrong-architecture error; changing a search path cannot fix the latter. Report
the executable's package/version, resolved library path, architecture, and loader
error to its producer. Avoid including credentials or private repository URLs.

Ordinary OS/architecture and minimum libc prerequisites still apply. For
standalone manylinux wheels, the producer should instead bundle/repair permitted
dependencies with its wheel tooling or document allowed system prerequisites;
do not assume a Conda prefix exists. For an intentionally composed distribution,
the producer must document compatible native providers/ABIs.

Manifests remain platform independent. macOS producers must use the appropriate
Mach-O install names and `@loader_path`/`@rpath`; Windows producers must use
supported DLL search and packaging mechanisms. The ELF fix is not portable to
those systems. This regression supports Linux x86_64/aarch64 inputs, but a run on
one architecture does not qualify another. Windows, macOS, and any unexecuted
Linux architecture remain untested; there is no claim of a universal native
dependency resolver or automatic ABI validation.
