# Playwright's Linux Node runtime packaging repair

This is an unpublished upstream contribution for issue
[#313](https://github.com/joshyorko/rcc/issues/313). It repairs the real
Playwright 1.65.2 Linux x86_64 wheel used by Robocorp Browser 2.4.0.
It changes package contents, not RCC's runtime or public configuration.

`repair_linux_wheel.py` verifies the input wheel's digest, the Conda libgcc
archive digest and the extracted libatomic digest. It copies that runtime and
its GCC license texts into `playwright/driver/lib/`, sets Node's relative
search path to `$ORIGIN/lib`, and rebuilds the wheel with complete RECORD hashes.
The qualified driver requires glibc 2.28; the script corrects both filename and
WHEEL metadata to that platform. It refuses a different architecture, an input
without the expected native dependency, or an unexpected existing search path.

`setup.patch` wires the repair into upstream's wheel assembly. Copy the helper
to upstream `scripts/repair_linux_wheel.py` and apply the patch with
`git apply --unidiff-zero setup.patch`.
The verified patch base is Playwright Python commit
`dac790d8533c819a6fba44438999c4e067aea32d`.
The helper pins the qualified Node binary and compiler-runtime bytes. A later
Node roll needs fresh ABI qualification, rather than silently retaining this tag.
The upstream build must stage the verified native-runtime package and license
texts, supply `PLAYWRIGHT_GCC_RUNTIME_PACKAGE` and
`PLAYWRIGHT_GCC_RUNTIME_LICENSES`, and provide patchelf on the build PATH.
These are package-builder inputs, not environment-manifest fields or settings
application users must supply. No upstream issue, PR, or package was published.
Only the Linux x86_64 branch is changed; other build targets need native
qualification before extending this patch.

An upstream release must use a new package version; do not replace the published
1.65.2 wheel in place. The same-version rebuild here is a private test artifact.
New package versions and normal resolution/lock updates preserve RCC's existing
identity and cache rules. No existing Holotree environment is patched in place.

## Rebuild the private wheel

Use a task-local Python environment containing `wheel` and `patchelf`.
Download the published wheel and acquire a Conda-forge compiler-runtime archive
through the usual trusted package source. Use an extracted, checksum-verified
cache directory containing `info/repodata_record.json` and `info/paths.json`.
No arbitrary workstation library is selected.

```sh
python repair_linux_wheel.py \
  --wheel "$TASK/playwright-1.65.2-py3-none-manylinux1_x86_64.whl" \
  --wheel-sha256 58932d35f56767ab7ebcdd3d4a733bfb3e62a1a5bc43c08e28b9fa9b3e61cf33 \
  --runtime-package "$CONDA_CACHE/libgcc-16.2.0-ha9f2e26_7" \
  --licenses "$TASK/licenses" --patchelf "$TOOLS/bin/patchelf" \
  --output "$TASK/fixed" --scratch-parent "$TASK"
```

The qualified libgcc archive digest is
`e031634c3a928f9594eba868bc46ef5230d6571a364a0c63215b06c4563bfcea`;
the libatomic bytes have digest
`12225c5780d6a97b3b7fd559f29a1d6afc5480a9981ce5e3bbf4219587286aa3`.
Include the package's `GPL-3.0-only WITH GCC-exception-3.1` redistribution terms:
[COPYING3](https://github.com/gcc-mirror/gcc/blob/master/COPYING3) and
[COPYING.RUNTIME](https://github.com/gcc-mirror/gcc/blob/master/COPYING.RUNTIME).
Upstream adoption must retain those notices and review its distribution policy.
That review includes any corresponding-source obligations before public
redistribution; this task produces a private test wheel only.

## Real application acceptance

Use disk-backed task scratch with at least 10 GiB free for the full matrix;
check the actual scratch filesystem, since `/tmp` can be a small RAM filesystem.

Prepare a local wheel directory containing the unmodified PyPI dependencies of
Robocorp Browser 2.4.0, including Playwright 1.65.2, and the separate repaired
wheel. The ordinary manifest declares only Conda Python and Robocorp Browser;
the local index determines which Playwright package is available.

```sh
python3 scripts/qualify_playwright_resolution.py \
  --rcc "$TASK/rcc" --cache "$CONDA_CACHE" \
  --wheels "$TASK/browser-wheels" \
  --fixed-wheel "$TASK/fixed/playwright-1.65.2-py3-none-manylinux_2_28_x86_64.whl" \
  --scratch-parent "$TASK" \
  --image mcr.microsoft.com/playwright/python@sha256:cbd0a36dc6f6b8e8bb23703cf6cbe19ebe29e5a1ba43271a11a6c8e53c8b65d0
```

The Docker image supplies documented browser OS prerequisites and its matching
browser downloads. Each run has networking disabled. System libatomic is removed
only inside disposable containers. The test checks the install hook, a real
Chromium page through Robocorp Browser, the live Node process's loaded-library
map, warm cache reuse, and signed offline Artifact restore with both micromamba
and Rattler. Logs stay under the task directory until reviewed and cleaned up.
Linux ARM64, Windows and macOS are not covered by this ELF repair.
Runtime acceptance uses Ubuntu 24.04 x86_64. The glibc 2.28 minimum comes from
symbol inspection; a glibc 2.28 host was not separately exercised.

As in the repository's existing mixed-provider test, the local Python channel
omits the injected pip dependency. Conda owns the interpreter and uv owns all
Python distributions. This isolates an unrelated Conda/PyPI package-ownership
conflict; it does not change the native-library contents or use a loader override.

Run `test_repair_linux_wheel.py` with the same build inputs (omit `--output`) to
check byte-for-byte reproducibility, wheel metadata, and rejection of corrupted
wheel/runtime inputs. `setup.patch` was also exercised through upstream's actual
wheel-assembly method with the released driver staged locally. A complete Node
source rebuild is not required for this packaging repair and was not performed.

The offline helper regressions run with
`python3 -m unittest discover -s scripts -p test_native_qualification.py -v`.
Set `RCC_NATIVE_TEST_IMAGE` to an existing local Linux image for live timeout
cleanup coverage, and `RCC_PLAYWRIGHT_UPSTREAM_SETUP` to the pinned upstream
`setup.py` for patch application, syntax and method-scope coverage. These optional
tests never download inputs; the offline cases also run in CI.

## Upstream contracts

- [Node's documented Linux runtime prerequisites](https://github.com/nodejs/node/blob/main/BUILDING.md)
- [Playwright wheel assembly](https://github.com/microsoft/playwright-python/blob/main/setup.py)
- [Robocorp Browser dependencies](https://github.com/robocorp/robocorp/blob/master/browser/pyproject.toml)
- [auditwheel platform policies](https://github.com/pypa/auditwheel/tree/main/src/auditwheel/policy)

Auditwheel's default repair does not bundle libatomic under policies that allow
it as a system library. Retagging alone therefore does not fix this host-absent
failure. The explicit package-owned runtime is intentional.
