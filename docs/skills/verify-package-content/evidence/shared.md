# WorkerRestore

TLC reached 52 states and 88 steps. The chart draws 8 states and 7 arrows.
The chart does not draw 40 steps that stay in one chart state.

## Fallback breaks
The shortest path has 1 step:
0. Environment requested
1. choose storage on this volume: Prepared shared inode

## Isolation breaks
The shortest path has 3 steps:
0. Environment requested
1. choose storage on this volume: Prepared shared inode
2. apply prefix: shared inode names intended prefix
3. perform worker operation: Effect crosses worker boundary on shared inode with intended prefix

## Rules that hold
IntendedTarget, NoDeadlock
