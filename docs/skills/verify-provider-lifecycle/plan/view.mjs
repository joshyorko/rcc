export const title = "Ordered provider construction and publication";
export const state = v => v.phase === "staging" ? ["Staging prefix", `${v.built} layers available`].join(": ") : v.phase;
export const step = action => ({Parse:"read manifest", Legacy:"serialize legacy blueprint", Restore:"restore longest available parent", Install:"install and inspect ownership", Finish:"activate and validate", Fail:"stop on error", Record:"record final blueprint", Stop:"end"})[action];
