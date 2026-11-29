# WorkerRestore

TLC reached 96 states and 172 steps. The chart draws 11 states and 10 arrows.
The chart does not draw 80 steps that stay in one chart state.

## IntendedTarget breaks
The shortest path has 2 steps:
0. Environment requested
1. choose storage on this volume: Prepared regular copy
2. apply prefix: regular copy names other worker's prefix

## Rules that hold
Isolation, Fallback, NoDeadlock
