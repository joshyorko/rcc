export const title = "Provider admission and executable publication";
export function state(v) {
  return `holders ${JSON.stringify(v.holders)}; temp ${JSON.stringify(v.temp)}; published ${v.published}; admitted ${v.admitted}; link ${v.link}; identity ${v.identity}/${v.seen}`;
}
export function step(action) { return action; }
