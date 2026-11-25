import test from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const installSource = readFileSync(new URL("../src/install.rs", import.meta.url), "utf8");
const chineseSource = readFileSync(new URL("../src/agreement_zh.rs", import.meta.url), "utf8");
function constant(name) {
  const literal = installSource.match(new RegExp(`(?:pub )?const ${name}: &str = ("(?:[^"\\\\]|\\\\.)*");`))?.[1];
  assert.ok(literal, `native constant ${name}`);
  const value = JSON.parse(literal);
  assert.equal(typeof value, "string");
  return value;
}
function template(source, fields) {
  const body = source.match(/r#"([\s\S]*?)"#/)?.[1];
  assert.ok(body, "native agreement template");
  return body.replace(/\{(\w+)\}/g, (_, field) => {
    assert.equal(typeof fields[field], "string", `native field ${field}`);
    return fields[field];
  });
}

test("the actual native Chinese renderer preserves installation metadata while canonical acceptance stays unchanged", () => {
  const names = ["AGREEMENT_VERSION", "PUBLISHER", "TEAM", "AGENT_LABEL", "BUNDLE_ID", "PATH_BLOCK"];
  const fields = Object.fromEntries(names.map(name => [name, constant(name)]));
  const english = template(installSource.slice(installSource.indexOf("pub fn agreement()")), fields);
  assert.equal(createHash("sha256").update(english).digest("hex"), "cdb854b2cd741dbb1ddf4c0414b12b3cabf0a5530492953ce663d98750d74a65");
  assert.equal(fields.AGREEMENT_VERSION, "2026-11-14");
  const expected = template(chineseSource, {
    version: fields.AGREEMENT_VERSION, publisher: fields.PUBLISHER,
    team: fields.TEAM, agent_label: fields.AGENT_LABEL,
    bundle_id: fields.BUNDLE_ID, path_block: fields.PATH_BLOCK,
  });
  const directory = mkdtempSync(join(tmpdir(), "stackharbor-agreement-integration-"));
  try {
    const source = join(directory, "agreement.rs");
    const binary = join(directory, "agreement");
    const modulePath = fileURLToPath(new URL("../src/agreement_zh.rs", import.meta.url));
    const args = names.map(name => JSON.stringify(fields[name])).join(", ");
    writeFileSync(source, `#[path = ${JSON.stringify(modulePath)}] mod localization;\nfn main() { print!("{}", localization::text(${args})); }\n`);
    execFileSync("rustc", ["--edition", "2021", source, "-o", binary], { timeout: 20_000 });
    const actual = execFileSync(binary, { encoding: "utf8", timeout: 5_000 });
    assert.equal(actual, expected);
    assert.ok(actual.includes(fields.PATH_BLOCK));
    assert.ok(actual.includes(fields.PUBLISHER));
    assert.ok(actual.includes("明示或默示保证"));
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});
