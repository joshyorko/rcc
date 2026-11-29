---
name: verify-package-content
description: Check the boundary between an approved package’s file contents and the bytes a Holotree catalog records and restores. Use for package cache admission, recording, or regular-file Drop verification changes.
---

# Verify package content

An environment needs two independent checks. The provider must stage the bytes authorized for the package. Drop must restore the bytes recorded in the trusted catalog. A catalog can faithfully describe a file that was already wrong when recorded.

## Replay

From a prepared RCC checkout, supply Java 11+ in JAVA or on PATH and the official TLA+ v1.7.4 jar in TLA2TOOLS. With the supported Go toolchain and generated embed assets available, run from the repository root:

```sh
results=$(mktemp -d "${TMPDIR:-/tmp}/codex-rcc-package-content-XXXXXXXX")
python3 docs/skills/verify-package-content/check.py "$PWD" "$results/check"
```

Read the logs under the results directory before removing it. The runner verifies the jar hash and uses a Go overlay. Production sources stay intact. Read each configuration with the pstack /statechart skill, including the restored checked configuration. The view is view.mjs. Retained chart reports name every rule checked and steps hidden by label coalescing.

## What the checker establishes

One regular file, one catalog, two content equivalence classes and one private restore destination. The checked reference assumes the package check covers exactly the bytes copied to staging. TLC explores either initial content class, storage corruption before Drop takes its private copy, rejection and successful publication. The unchecked abstraction can violate PackageIntegrity while CatalogIntegrity holds. CheckOrigin is a reference-policy switch. It is not a switch in RCC.

The model treats Record as a completed recording and Publish as visibility of one regular file after rename. It assumes immutable staged bytes while recording, a trusted catalog, exclusive access to the temporary destination and distinguishable hashes. It omits concurrent cache writers, durability, catalog-level readiness, authenticated manifest provenance, relocation and symlink handling, compression details, native OS exceptions and availability after a crash. Existing lifecycle and materialization skills cover separate scopes. Full validation against co-writable local metadata alone cannot establish package-origin authenticity.

## Source bindings

The regular-file Drop and worker tests were replayed against main at `22f64b93130ed54c2280f790d6ee5e178c0533f2`. The provider-stage binding is historical and specific to RCC cd1d31bb579ca7e0fda5b70924df10cdd24dd6f2 and upstream conda/rattler fa471774d9975a65febae10d8405637f89d2ba85.

- **Stage** corresponds to the successful installer path in helper/src/main.rs using PackageCache::new and the installer’s link options. In crates/rattler_cache/src/package_cache/mod.rs, PackageCache::new selects ValidationMode::default(). In crates/rattler_cache/src/validation.rs, validate_package_directory_lazily distinguishes Skip and Full. In crates/rattler/src/install/link.rs the normal copy path can retain the manifest digest. This source binding describes a policy boundary. The end-to-end acceptance of a modified, present cache file has not been verified.
- **Record** corresponds to htfs/library.go, (*hololib).Record, and htfs/functions.go, LiftFile. The reference treats the input as a single coherent staged value and abstracts the tree walk.
- **StorageFault** represents an external storage error. It has no RCC call site.
- **Copy / Verify / Publish** bind to htfs/functions.go, DropFile. The sink and digester receive the same stream. Digest mismatch precedes relocation, close and rename. Permission and timestamp updates follow rename. This model’s visibility boundary is narrower than successful task execution.
- **Real-code drive** uses the actual DropFile worker and a disposable test library. It checks healthy bytes, detection of storage damage and preservation of the previous destination. A scratch overlay that refuses even a healthy file must fail the healthy case; the restored source must pass both. This exercises the Drop half only. The model's package-origin counterexample is not a reproduced native helper vulnerability.

On changes to these symbols, inspect the new code and rerun the checker, overlay controls, and relevant provider qualification before advancing the source binding. Investigate a disagreement before editing the property. Use /maintain-formal-verification-skill to resynchronize this skill.

## Worker isolation and relocation

Run the same checker after changing regular-file restore or proposing a clone path. Read the WorkerRestore configurations with /statechart and worker-view.mjs. Fixed and restored assume a successful clone provides independent mutable file identity. Unavailable clone support selects regular copy. The shared-inode control fails Fallback at selection and Isolation after a worker operation. The wrong-target control fails IntendedTarget at relocation. Inspect the [worker report](evidence/fixed.md), [shared-inode control](evidence/shared.md) and [relocation control](evidence/misdirected.md).

The model has two worker names, one storage name and one foreign name. It chooses one request, one capability result, one relocation and one subsequent operation by either worker. The names map to object identities. Writes, mode changes and file-scoped locks affect the object. Unlink and bytecode creation affect a worker directory entry. In the shared control all names alias one object. This is an abstract reference policy with one observable effect per run. Native lock APIs, concurrent schedules, writable directory aliases, mount semantics and hostile path replacement need separate qualification.

On main, htfs/functions.go DropFile opens a separate part, hashes the bytes being written, applies File.Rewrite offsets to that part, closes it and renames it into place. Root.Rewrite supplies the target through RestoreDirectory. The worker overlay supplies two equal-width target prefixes directly and checks both restored strings, distinct files, and the peer and library contents after one worker writes, changes mode and unlinks. A scratch overlay that skips the rewrite must fail on the first target. This exercises two sequential calls and a memory-backed library. The clone branch, foreign links, cross-process locking and actual robot bytecode writes remain native qualification items. RestoreDirectory may skip existing matches. A test of DropFile alone covers only files selected for a drop.

Use [authenticated metadata](../verify-authenticated-metadata/SKILL.md) for trusted identity and distribution, [lifecycle](../verify-execution-lifecycle/SKILL.md) for admission, [materialization](../verify-materialization/SKILL.md) for readiness and retry, [build coordination](../verify-build-coordination/SKILL.md) for cross-process publication, [lease reclamation](../verify-lease-reclamation/SKILL.md) for removal, and [provider recovery](../verify-provider-recovery/SKILL.md) for journal replay. A regular-file rename precedes mode/time completion and environment readiness. Recovery must revalidate through the appropriate owner before reuse.

Use the [native qualification plan](qualification.md) before changing storage semantics. Recheck the provider source and qualify its admission policy on the integrated revision after merge/rebase before extending the main binding. The original package model, configurations and view came from the checksum-verified handoff with manifest SHA-256 `efc33790447847e98d0de2c02591516faaf4eb43de9a410edb98f35fdb69b7fc`.
