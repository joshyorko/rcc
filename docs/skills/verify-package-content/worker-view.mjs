export const title = "Restore into a worker's private environment";
export function state(v) {
  if (v.phase === "requested") return "Environment requested";
  const storage = {clone: "independent clone", copy: "regular copy", "shared inode": "shared inode"}[v.method];
  if (v.phase === "prepared") return "Prepared " + storage;
  const destination = v.target === v.owner ? "intended prefix" : "other worker's prefix";
  if (v.phase === "ready") return storage + " names " + destination;
  return (Object.keys(v.inodes).every(n => n === v.observer || (v.objects[v.inodes[n]] === "clean" && v.entries[n] === "clean")) ? "Private effect" : "Effect crosses worker boundary") + " on " + storage + " with " + destination;
}
export const step = action => ({Prepare:"choose storage on this volume",Relocate:"apply prefix",Observe:"perform worker operation",Done:"finish"})[action];
