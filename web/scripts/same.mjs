// Fails when two files differ, then removes the first (a temporary file).
// Used to check that src/api/schema.gen.ts matches ../api/openapi.yaml.
import { readFileSync, rmSync } from "node:fs";

const [fresh, committed] = process.argv.slice(2);
const same = readFileSync(fresh, "utf8") === readFileSync(committed, "utf8");
rmSync(fresh);
if (!same) {
  console.error(`${committed} is out of date with api/openapi.yaml. Run: pnpm run gen:api`);
  process.exit(1);
}
