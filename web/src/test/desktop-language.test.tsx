import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { PreferencesProvider, initializePreferences, usePreferences } from "../lib/preferences";
import { DesktopGate } from "../desktop/Setup";
import { desktop, type SetupStatus } from "../desktop/bridge";
import { agreement } from "./desktop-agreement-fixture";

const status: SetupStatus = {
  complete: false, version: "0.9.2", bundle_id: "com.xahacktech.stackharbor",
  installed_path: "/Applications/StackHarbor.app", cli_path: "~/.local/bin/stackharbor",
  skill_path: "~/.agents/skills/stackharbor", path_blocks_written: false,
  path_targets: { bash: "~/.profile", zsh: "~/.zprofile" }, path_target_error: null,
  agreement: { version: agreement.version, hash: agreement.hash, accepted: false },
  autostart: { enabled: false, status: "off" }, background: { status: "enabled" }, conflicts: [], issues: [],
};
function LanguageSwitch() {
  const { setLanguage } = usePreferences();
  return <><button onClick={() => setLanguage("en")}>English</button><button onClick={() => setLanguage("zh-CN")}>中文</button></>;
}
beforeEach(() => {
  localStorage.clear();
  window.__STACKHARBOR_DESKTOP__ = { namespace: "test" };
  vi.spyOn(desktop, "status").mockResolvedValue(status);
  vi.spyOn(desktop, "agreement").mockResolvedValue(agreement);
});
afterEach(() => { localStorage.clear(); delete window.__STACKHARBOR_DESKTOP__; });

it.each([
  { languages: ["zh-TW", "en-US"], language: "en-US", expected: "zh-CN", link: "安装协议", label: "完整安装协议", text: agreement.text_zh_cn },
  { languages: ["en-GB", "zh-CN"], language: "zh-CN", expected: "en", link: "installation agreement", label: "Full installation agreement", text: agreement.text },
  { languages: [], language: "zh-CN", expected: "zh-CN", link: "安装协议", label: "完整安装协议", text: agreement.text_zh_cn },
])("uses the first system language on first paint and in the real agreement dialog: $languages", async ({ languages, language, expected, link, label, text }) => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(languages);
  vi.spyOn(navigator, "language", "get").mockReturnValue(language);
  initializePreferences();
  expect(document.documentElement.lang).toBe(expected);
  render(<PreferencesProvider><DesktopGate>Console</DesktopGate></PreferencesProvider>);
  await userEvent.click(await screen.findByRole("button", { name: link }));
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByLabelText(label).textContent).toBe(text);
  expect(dialog.querySelectorAll("pre")).toHaveLength(1);
  expect(dialog.querySelector("details")).toBeNull();
  expect(document.documentElement.lang).toBe(expected);
  expect(localStorage.getItem("stackharbor.language")).toBeNull();
});

it("honors the selected interface language over the system language and preserves it after reopening", async () => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["zh-CN"]);
  localStorage.setItem("stackharbor.language", "en");
  initializePreferences();
  expect(document.documentElement.lang).toBe("en");
  const view = render(<PreferencesProvider><LanguageSwitch /><DesktopGate>Console</DesktopGate></PreferencesProvider>);
  await userEvent.click(await screen.findByRole("button", { name: "installation agreement" }));
  expect(screen.getByLabelText("Full installation agreement").textContent).toBe(agreement.text);
  await userEvent.click(screen.getByRole("button", { name: "Close" }));
  await userEvent.click(screen.getByRole("button", { name: "中文" }));
  expect(localStorage.getItem("stackharbor.language")).toBe("zh-CN");
  view.unmount();
  render(<PreferencesProvider><DesktopGate>Console</DesktopGate></PreferencesProvider>);
  await userEvent.click(await screen.findByRole("button", { name: "安装协议" }));
  expect(screen.getByLabelText("完整安装协议").textContent).toBe(agreement.text_zh_cn);
  expect(document.documentElement.lang).toBe("zh-CN");
});

it("uses the current system language for invalid stored preferences", () => {
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["zh-CN"]);
  localStorage.setItem("stackharbor.language", "invalid");
  initializePreferences();
  expect(document.documentElement.lang).toBe("zh-CN");
});
