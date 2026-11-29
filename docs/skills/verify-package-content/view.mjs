export const title = "From package content to a restored file";
export function state(v) {
  const phase = {cache:"Cache entry", staged:"Prefix staged", stored:"Catalog recorded", copied:"Private copy", verified:"Copy verified", visible:"File published", rejected:"Rejected"}[v.phase];
  if (v.phase === "rejected") return phase;
  if (v.phase === "stored" && v.library !== v.catalog) return "Stored data differs from catalog";
  return phase + (v.phase === "copied" && v.part !== v.catalog ? " differs from catalog" : v.cache === "expected" ? " with expected content" : " with other content");
}
export const step = (action) => ({Stage:"check package input",Record:"record staged content",StorageFault:"stored bytes change",Copy:"copy stored bytes",Verify:"compare copy with catalog",Publish:"publish private copy",Done:"finish"})[action];
