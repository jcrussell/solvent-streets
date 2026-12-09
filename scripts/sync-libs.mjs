// Rewrites internal/export/libs.go's pinned versions and SRI hashes from
// node_modules, after `npm ci` installs what package.json pins (e.g. a
// Dependabot bump). Run from the repo root: node scripts/sync-libs.mjs
import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';

const path = 'internal/export/libs.go';
let src = readFileSync(path, 'utf8');
const version = (pkg) => JSON.parse(readFileSync(`node_modules/${pkg}/package.json`, 'utf8')).version;

for (const [constName, pkg] of [['maplibreVersion', 'maplibre-gl'], ['chartVersion', 'chart.js']]) {
  src = src.replace(new RegExp(`(${constName}\\s*=\\s*)"[^"]*"`), `$1"${version(pkg)}"`);
}
// Each lib entry: Pkg: "<pkg>", ... Dist: "<dist>", ... Integrity: "<hash>".
src = src.replace(/Pkg: "([^"]+)",[^{}]*?Dist: "([^"]+)",[^{}]*?Integrity: "([^"]*)"/gs, (entry, pkg, dist, old) => {
  const sum = createHash('sha384').update(readFileSync(`node_modules/${pkg}/${dist}`)).digest('base64');
  return entry.replace(old, `sha384-${sum}`);
});
writeFileSync(path, src);
console.log(`updated ${path}; run make build && make test`);
