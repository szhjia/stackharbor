import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import type { DesktopAgreement } from "../desktop/bridge";

// Exercise the current native agreement inputs rather than a shortened test copy.
const directory = dirname(fileURLToPath(import.meta.url));
const nativeSource = readFileSync(resolve(directory, "../../../desktop/src/install.rs"), "utf8");
const chineseSource = readFileSync(resolve(directory, "../../../desktop/src/agreement_zh.rs"), "utf8");
function constant(name: string): string {
  const value = nativeSource.match(new RegExp(`(?:pub )?const ${name}: &str = ("(?:[^"\\\\]|\\\\.)*");`))?.[1];
  if (!value) throw new Error(`Missing native agreement constant: ${name}`);
  const parsed: unknown = JSON.parse(value);
  if (typeof parsed !== "string") throw new Error(`Invalid native agreement constant: ${name}`);
  return parsed;
}
function renderTemplate(source: string, fields: Record<string, string>): string {
  const template = source.match(/r#"([\s\S]*?)"#/)?.[1];
  if (!template) throw new Error("Missing native agreement template");
  return template.replace(/\{(\w+)\}/g, (_, name: string) => {
    const value = fields[name];
    if (value === undefined) throw new Error(`Unknown native agreement field: ${name}`);
    return value;
  });
}
const nativeAgreementFields = Object.fromEntries(["AGREEMENT_VERSION", "PUBLISHER", "TEAM", "AGENT_LABEL", "BUNDLE_ID", "PATH_BLOCK"].map(name => [name, constant(name)]));
const text = renderTemplate(nativeSource.slice(nativeSource.indexOf("pub fn agreement()")), nativeAgreementFields);
export const canonicalAgreementHash = "cdb854b2cd741dbb1ddf4c0414b12b3cabf0a5530492953ce663d98750d74a65";
export const agreement: DesktopAgreement = {
  version: constant("AGREEMENT_VERSION"),
  publisher: constant("PUBLISHER"),
  text,
  hash: createHash("sha256").update(text).digest("hex"),
  text_zh_cn: renderTemplate(chineseSource, {
    version: constant("AGREEMENT_VERSION"), publisher: constant("PUBLISHER"),
    team: constant("TEAM"), agent_label: constant("AGENT_LABEL"),
    bundle_id: constant("BUNDLE_ID"), path_block: constant("PATH_BLOCK"),
  }),
};
