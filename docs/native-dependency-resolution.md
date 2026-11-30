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

The concrete reproducer recovered from the history of
[#313](https://github.com/joshyorko/rcc/issues/313) is Robocorp Browser with
Playwright's bundled Node. Playwright 1.64.1 bundles Node 24.22.1; 1.65.2 bundles
Node 26.13.1, which adds a `libatomic.so.1` dependency without a relative search
path. The compiler runtime installed with Conda Python supplies that library,
but its presence in the prefix does not make it discoverable by Node.

The [proposed upstream packaging repair](../contrib/playwright-python/README.md)
ships a verified package-sourced libatomic beside Node, with its redistribution
licenses and a relative search path. It builds a corrected private wheel, not a
runtime mutation of an existing RCC environment. Ordinary manifests continue to
declare `robocorp-browser` and its browser-install hook; consumers do not need
Node overrides, loader variables, library filenames, or Playwright version pins.
The real application regression is `scripts/qualify_playwright_resolution.py`;
the independent synthetic cross-provider regression below remains useful.

Node documents libatomic as a Linux system prerequisite from Node 25 onward.
Recent manylinux policies also permit it as a system library, so its absence is
not by itself proof of a manylinux violation. Bundling it is the proposed
producer-owned solution for the self-contained driver. Separately, inspection
of the published x86_64 wheel's symbols requires a glibc 2.28 platform tag,
instead of its advertised manylinux1 tag. The repair corrects the wheel filename,
WHEEL metadata and RECORD, and leaves Windows/macOS wheels unchanged.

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
