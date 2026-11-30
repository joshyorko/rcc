# PackageContent

TLC reached 18 states and 20 steps. The chart draws 15 states and 14 arrows.
The chart does not draw 4 steps that stay in one chart state.

## PackageIntegrity breaks
The shortest path has 5 steps:
0. Cache entry with other content
1. check package input: Prefix staged with other content
2. record staged content: Catalog recorded with other content
3. copy stored bytes: Private copy with other content
4. compare copy with catalog: Copy verified with other content
5. publish private copy: File published with other content

## Rules that hold
CatalogIntegrity, NoDeadlock
