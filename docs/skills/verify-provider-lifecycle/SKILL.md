---
name: verify-provider-lifecycle
description: Verify explicit RCC provider selection, executable admission, ordered layer reuse, ownership, and final environment publication.
---

# Verify provider construction

Run this skill when changing provider schema, native tool resolution, cumulative identities, restore points, or construction before final Holotree recording. Use [verify-materialization](../verify-materialization/SKILL.md) for consuming a built artifact and [verify-build-coordination](../verify-build-coordination/SKILL.md) for fencing distributed builders.

## Doctor and drive

Use the [development toolkit](../rcc-development/SKILL.md) to prepare assets. Compile the bound packages with `go test ./conda ./htfs -run '^$'`. The shared checker verifies the TLC 1.7.4 JAR digest and uses Temurin 25. Supply fresh output directories on a filesystem with available space.

```sh
python3 docs/skills/verify-provider-lifecycle/plan/check.py "$scratch/plan"
python3 docs/skills/verify-provider-lifecycle/tool/check.py "$scratch/tool"
go test -count=1 ./conda ./htfs
go test -race -count=1 ./conda -run '^TestPublishExecutable'
```

Require success, the named invariant violation, then success in **each** checker triplet. Retain the source and configuration hashes with the three logs. Inspect the [ordered plan](plan/evidence/plan-chart.mmd) and [executable publication](tool/README.md) statecharts when a transition changes. Reproduce any new counterexample with the corresponding executable test before classifying it as a product defect.

## Source bindings

| Model operation | Code and runtime check |
| --- | --- |
| Parse explicit input or preserve legacy bytes | `explicitProviderEnvironment` and `providerPlanYaml.validate` in `conda/provider_schema.go`; `Environment.AsYaml` and `AsLayers` in `conda/condayaml.go`. Compare actual legacy blueprints and run guarded package, dev-package and conda input through the released binary, from files and stdin. |
| Identify and restore the deepest compatible prefix | `Environment.ProviderLayerKeys`, `providerResolutionIdentity`, `htfs.RestoreLayersTo` and `providerPlanLayers`. Vary one effective input at a time; check the first affected key and every descendant. A restore error stops the build. |
| Stage a provider and preserve existing ownership | `runProviderLayer`, `snapshotProviderFiles`, `checkProviderCollisions` and `verifyProviderOwnership`. Run `TestProviderOwnership` on Windows as well as Linux for equal-content file replacement. |
| Inspect and admit the executable | `NativeToolPin.Validate`, `ResolveNativeToolPin`, `ResolveLockedUv`, `checkedLockedUV` and the Rattler protocol check in `helper/src/main.rs`. Exercise a pinned executable, a verified cache hit, and digest, version and protocol mismatch. |
| Lock, stage, verify, publish, recover | `verifiedExecutable`, `publishExecutable` and the Unix and Windows implementations of `openExecutableLock` and `acquireExecutableLock`. An interrupted process can leave a temporary file. A retry creates a new temporary file and verifies it before publishing. |
| Record completed work | `providerPlanLayers` records intermediate layers only after installer and ownership checks; `htfs.NewEnvironment` calls `tree.Record(blueprint)` after `conda.LegacyEnvironment` succeeds. Feed a failing layer or post-install action and check final blueprint absence separately from partial-layer visibility. |

## Bounds and native evidence

The plan model explores two ordered layers, all subsets of their cache entries, and seven representative identity relationships. It treats collision-free keys, a trustworthy stored prefix, correct ownership observations, and successful activation as inputs. The legacy token abstracts the released serializer. Byte equality, digest arithmetic and interpreter semantics require executable comparisons. The executable model has two cooperating writers and one observed replacement. Its checks cover bounded safety under the filesystem assumptions in the [tool bindings](tool/README.md). They do not establish liveness or power-loss durability.

Use the real [native mixed-install fixture](../../../helper/tests/native_mixed.py), [enterprise HTTPS fixture](../../../helper/tests/remote_channel.py), and [link-script comparison](../../../helper/tests/link_script_policy.py) for behavior outside these models. Run portable artifact, process and trust gates separately when their source changes. Retain native target, source and binary identities with every receipt. Remove task-owned temporary files after preserving the evidence.

## Synchronization

The source bindings, nine checker triplets, and Linux runtime regressions were verified at `050ee482bc7c454343321c668c7b2dfe1c1fb4f0`. The preceding five-platform receipts are for `2973747d10fd79240ac069c19bb81cae85a21d89`. After changes, replay each affected checker and test. For released-reader or native OS claims, retain the matching binary or hosted native receipt before advancing the anchor.
