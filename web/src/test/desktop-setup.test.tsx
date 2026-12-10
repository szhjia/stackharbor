import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { App } from "../App";
import { api } from "../api/client";
import { desktop, type SetupStatus } from "../desktop/bridge";
import { DesktopGate, DesktopSettings, SetupPanel, SetupPreview } from "../desktop/Setup";

import { agreement, canonicalAgreementHash } from "./desktop-agreement-fixture";

const pathTargets = { bash: "/home/user/.profile", zsh: "/home/user/.zprofile" };
const initial: SetupStatus = { complete: false, version: "1", bundle_id: "com.xahacktech.stackharbor", installed_path: "/Applications/StackHarbor.app", cli_path: "/home/user/.local/bin/stackharbor", skill_path: "/home/user/.agents/skills/stackharbor", path_blocks_written: false, path_targets: pathTargets, path_target_error: null, agreement: { version: "1", hash: agreement.hash, accepted: false }, autostart: { enabled: false, status: "off" }, background: { status: "enabled" }, conflicts: [], issues: [] };
const completed: SetupStatus = { ...initial, complete: true, agreement: { ...initial.agreement, accepted: true } };
beforeEach(() => {
  window.__STACKHARBOR_DESKTOP__ = { namespace: "test" };
  vi.spyOn(desktop, "status").mockResolvedValue(initial);
  vi.spyOn(desktop, "agreement").mockResolvedValue(agreement);
});
afterEach(() => { delete window.__STACKHARBOR_DESKTOP__; });
async function acknowledge() {
  for (const name of ["I accept this version of the installation agreement.", /Install the required CLI/, /Install the required skill/]) {
    const checkbox = await screen.findByRole("checkbox", { name });
    if (!(checkbox instanceof HTMLInputElement)) throw new Error("Expected a native checkbox");
    if (!checkbox.checked) await userEvent.click(checkbox);
  }
}

it("keeps the console gated until real setup verifies required integrations", async () => {
  const setup = vi.spyOn(desktop, "setup").mockResolvedValueOnce({ ...initial, issues: ["Skill verification failed"] }).mockResolvedValueOnce(completed);
  render(<DesktopGate><p>Verified console</p></DesktopGate>);
  expect(screen.queryByText("Verified console")).not.toBeInTheDocument();
  await acknowledge();
  expect(screen.queryByLabelText("Full installation agreement")).not.toBeInTheDocument();
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(screen.queryByText(agreement.hash)).not.toBeInTheDocument();
  expect(agreement.hash).toBe(canonicalAgreementHash);
  expect(screen.getByRole("button", { name: "Install and verify integrations" })).toBeEnabled();
  expect(setup).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "installation agreement" }));
  const dialog = screen.getByRole("dialog", { name: "Installation agreement" });
  expect(within(dialog).getByLabelText("Full installation agreement").textContent).toBe(agreement.text);
  expect(within(dialog).getByText(canonicalAgreementHash)).toBeVisible();
  expect(within(dialog).getByText(pathTargets.bash)).toBeVisible();
  expect(within(dialog).queryByText(agreement.text_zh_cn)).not.toBeInTheDocument();
  await userEvent.click(within(dialog).getByRole("button", { name: "Close" }));
  expect(screen.getByRole("checkbox", { name: /Start StackHarbor at login/ })).not.toBeChecked();
  await acknowledge();
  await userEvent.click(screen.getByRole("button", { name: "Install and verify integrations" }));
  expect(setup).toHaveBeenCalledWith({ acceptAgreement: true, agreementHash: agreement.hash, autoStart: false, migrateConflicts: false, pathTargets });
  expect(await screen.findByText("Skill verification failed")).toBeVisible();
  expect(screen.queryByText("Verified console")).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Install and verify integrations" }));
  expect(await screen.findByText("Verified console")).toBeVisible();
});

it("shows actual approval, disabled background and ownership conflicts with an explicit migration choice", async () => {
  vi.mocked(desktop.status).mockResolvedValue({ ...initial, background: { status: "requiresApproval" }, conflicts: [{ path: initial.cli_path, reason: "User-owned executable" }] });
  const setup = vi.spyOn(desktop, "setup").mockResolvedValue(initial);
  render(<DesktopGate>Console</DesktopGate>);
  expect(await screen.findByText("Approval required")).toBeVisible();
  expect(screen.getByText(/Allow StackHarbor in System Settings/)).toBeVisible();
  expect(screen.getByText(/User-owned executable/)).toBeVisible();
  const migration = await screen.findByRole("checkbox", { name: /Back up and migrate/ });
  expect(migration).not.toBeChecked();
  await acknowledge();
  await userEvent.click(migration);
  await userEvent.click(screen.getByRole("button", { name: "Install and verify integrations" }));
  expect(setup).toHaveBeenCalledWith(expect.objectContaining({ migrateConflicts: true, pathTargets, autoStart: false }));
});

it("does not claim successful installation after a lost native response and allows status inspection", async () => {
  const setup = vi.spyOn(desktop, "setup").mockRejectedValue(new Error("Native connection lost"));
  render(<DesktopGate>Console</DesktopGate>);
  await acknowledge();
  await userEvent.click(screen.getByRole("button", { name: "Install and verify integrations" }));
  expect(await screen.findByText(/Native connection lost/)).toBeVisible();
  expect(screen.getByRole("button", { name: "Install and verify integrations" })).toBeDisabled();
  expect(screen.queryByText("Console")).not.toBeInTheDocument();
  expect(setup).toHaveBeenCalledTimes(1);
  vi.mocked(desktop.status).mockResolvedValue(completed);
  await userEvent.click(screen.getByRole("button", { name: "Check actual status" }));
  expect(await screen.findByText("Console")).toBeVisible();
});

it("shows a failed status refresh and retains the unknown mutation guard", async () => {
  vi.spyOn(desktop, "setup").mockRejectedValue(new Error("Setup reply lost"));
  render(<DesktopGate>Console</DesktopGate>);
  await acknowledge();
  await userEvent.click(screen.getByRole("button", { name: "Install and verify integrations" }));
  await screen.findByText(/Setup reply lost/);
  vi.mocked(desktop.status).mockRejectedValue(new Error("Engine status unreachable"));
  await userEvent.click(screen.getByRole("button", { name: "Check actual status" }));
  expect(await screen.findByText("Status could not be refreshed")).toBeVisible();
  expect(screen.getByText("Engine status unreachable")).toBeVisible();
  expect(screen.getByRole("button", { name: "Install and verify integrations" })).toBeDisabled();
});

it("never opens native setup or system commands in an ordinary browser", () => {
  delete window.__STACKHARBOR_DESKTOP__;
  render(<DesktopGate><p>Browser console</p><DesktopSettings /></DesktopGate>);
  expect(screen.getByText("Browser console")).toBeVisible();
  const integrations = screen.getByRole("region", { name: "Desktop integrations" });
  expect(within(integrations).getByText(/CLI and agent skill installation.*background engine permissions/)).toBeVisible();
  expect(within(integrations).queryByRole("button")).not.toBeInTheDocument();
  expect(desktop.status).not.toHaveBeenCalled();
});

it("opens native integrations from the console settings route", async () => {
  const setupStatus = {...completed, autostart: {enabled: false, status: "requiresApproval"}};
  vi.mocked(desktop.status).mockResolvedValue(setupStatus);
  vi.spyOn(api, "inventory").mockImplementation(() => new Promise(() => {}));
  vi.spyOn(api, "workspaces").mockResolvedValue({workspaces: []});
  render(<QueryClientProvider client={new QueryClient()}><App /></QueryClientProvider>);
  await userEvent.click(await screen.findByRole("link", {name: "Settings"}));
  const integrations = await screen.findByRole("region", {name: "Desktop integrations"});
  const appearance = screen.getByRole("combobox", {name: "Appearance"});
  expect(appearance.compareDocumentPosition(integrations) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(within(integrations).getByText(completed.cli_path)).toBeVisible();
  expect(within(integrations).getByText(completed.skill_path)).toBeVisible();
  expect(within(integrations).getByText("Approval required")).toBeVisible();
  expect(within(integrations).getByRole("button", {name: "Repair integrations"})).toBeEnabled();
});

it("shows paths restored by the startup check in desktop settings", async () => {
  const restored = "/home/user/.claude/skills/stackharbor";
  vi.mocked(desktop.status).mockResolvedValue({ ...completed, restored_paths: [restored] });
  render(<DesktopGate><DesktopSettings /></DesktopGate>);
  expect(await screen.findByText("Restored desktop integrations")).toBeVisible();
  expect(screen.getByText(restored)).toBeVisible();
  expect(screen.getByRole("heading", { name: "Desktop integrations" })).toBeVisible();
});

it("offers explicit preview states without installing or simulating success", async () => {
  delete window.__STACKHARBOR_DESKTOP__;
  const setup = vi.spyOn(desktop, "setup");
  render(<MemoryRouter initialEntries={["/desktop/setup-preview?state=disabled"]}><SetupPreview /></MemoryRouter>);
  expect(await screen.findByText("Browser preview")).toBeVisible();
  expect(screen.getByText("Background engine unavailable")).toBeVisible();
  await acknowledge();
  expect(screen.getByRole("button", { name: "Install and verify integrations" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Check actual status" })).toBeDisabled();
  expect(desktop.status).not.toHaveBeenCalled();
  expect(desktop.agreement).not.toHaveBeenCalled();
  expect(setup).not.toHaveBeenCalled();
});

it("leaves the explicit preview route when browser history restores a console route", async () => {
  delete window.__STACKHARBOR_DESKTOP__;
  history.replaceState(null, "", "/desktop/setup-preview");
  vi.spyOn(api, "bootstrap").mockResolvedValue({ csrf: "test", expires_at: "later" });
  vi.spyOn(api, "inventory").mockImplementation(() => new Promise(() => {}));
  render(<QueryClientProvider client={new QueryClient()}><App /></QueryClientProvider>);
  expect(await screen.findByText("Browser preview")).toBeVisible();
  act(() => { history.pushState(null, "", "/settings"); window.dispatchEvent(new PopStateEvent("popstate")); });
  expect(await screen.findByRole("combobox", { name: "Appearance" })).toBeVisible();
  expect(screen.queryByText("Browser preview")).not.toBeInTheDocument();
});

it("requires explicit uninstall confirmation and displays a running-project refusal without stopping anything", async () => {
  vi.mocked(desktop.status).mockResolvedValue(completed);
  const uninstall = vi.spyOn(desktop, "uninstall").mockRejectedValue(new Error("Stop running projects explicitly first"));
  const autostart = vi.spyOn(desktop, "autostart").mockResolvedValue({ ...completed, autostart: { enabled: true, status: "enabled" } });
  render(<DesktopGate><DesktopSettings /></DesktopGate>);
  await userEvent.click(await screen.findByRole("button", { name: "Enable login startup" }));
  expect(autostart).toHaveBeenCalledWith(true);
  expect(await screen.findByRole("button", { name: "Disable login startup" })).toBeVisible();
  await userEvent.click(screen.getByRole("button", { name: "Uninstall integrations…" }));
  const dialog = screen.getByRole("dialog", { name: "Remove StackHarbor integrations?" });
  expect(uninstall).not.toHaveBeenCalled();
  expect(within(dialog).getByText(/does not stop projects/)).toBeVisible();
  await userEvent.click(within(dialog).getByRole("button", { name: "Remove owned integrations" }));
  await waitFor(() => expect(uninstall).toHaveBeenCalledTimes(1));
  expect(await screen.findByText(/Stop running projects explicitly first/)).toBeVisible();
  expect(screen.getByRole("dialog", { name: "Remove StackHarbor integrations?" })).toBeVisible();
});

it("starts with editable required choices and PATH selected while preserving actual login status", async () => {
  const setup = vi.spyOn(desktop, "setup").mockResolvedValue(completed);
  render(<SetupPanel status={{ ...initial, autostart: { enabled: true, status: "enabled" }, conflicts: [{ path: initial.cli_path, reason: "Unowned" }] }} onComplete={() => {}} onRefresh={() => {}} />);
  const required = await Promise.all(
    ["I accept this version of the installation agreement.", /Install the required CLI/, /Install the required skill/]
      .map(name => screen.findByRole("checkbox", { name })),
  );
  const install = screen.getByRole("button", { name: "Install and verify integrations" });
  const path = screen.getByRole("checkbox", { name: /Add the reversible managed PATH block/ });
  for (const checkbox of [...required, path]) expect(checkbox).toBeChecked();
  const pathPreview = screen.getByLabelText("PATH files for this installation");
  expect(within(pathPreview).getByText(pathTargets.bash)).toBeVisible();
  expect(within(pathPreview).getByText(pathTargets.zsh)).toBeVisible();
  expect(screen.getByRole("checkbox", { name: /Start StackHarbor at login/ })).toBeChecked();
  expect(screen.getByRole("checkbox", { name: /Back up and migrate/ })).not.toBeChecked();
  for (const checkbox of required) {
    await userEvent.click(checkbox);
    expect(checkbox).not.toBeChecked();
    expect(install).toBeDisabled();
    await userEvent.click(install);
    expect(setup).not.toHaveBeenCalled();
    await userEvent.click(checkbox);
    expect(install).toBeEnabled();
  }
  await userEvent.click(path);
  expect(screen.queryByText(pathTargets.bash)).not.toBeInTheDocument();
  expect(install).toBeEnabled();
  await userEvent.click(install);
  expect(setup).toHaveBeenCalledExactlyOnceWith({ acceptAgreement: true, agreementHash: canonicalAgreementHash, autoStart: true, migrateConflicts: false, pathTargets: null });
});

it("distinguishes a written PATH block from login shell effectiveness", async () => {
  render(<SetupPanel status={{ ...initial, path_blocks_written: true }} onComplete={() => {}} onRefresh={() => {}} />);
  await screen.findByLabelText("PATH files for this installation");
  expect(screen.getByText("Written", { exact: true })).toBeVisible();
  expect(screen.getByText("PATH in a login shell")).toBeVisible();
  const checkCommand = screen.getByText("command -v stackharbor");
  expect(checkCommand).toBeVisible();
  expect(checkCommand.parentElement).toHaveTextContent("Verify in a new login shell with");
});

it("requires a refreshed PATH preview after the native write target changes", async () => {
  const nextTargets = { ...pathTargets, bash: "/home/user/.bash_profile" };
  const message = "Shell PATH files changed. Refresh the setup preview before installing.";
  const setup = vi.spyOn(desktop, "setup").mockRejectedValueOnce(message).mockResolvedValueOnce(completed);
  vi.mocked(desktop.status).mockResolvedValueOnce(initial).mockResolvedValueOnce({ ...initial, path_targets: nextTargets });
  render(<DesktopGate>Console</DesktopGate>);
  const install = await screen.findByRole("button", { name: "Install and verify integrations" });
  await screen.findByText(pathTargets.bash);
  await userEvent.click(install);
  expect(await screen.findByText(new RegExp(message.split(".")[0]))).toBeVisible();
  expect(install).toBeDisabled();
  await userEvent.click(screen.getByRole("button", { name: "Check actual status" }));
  expect(await screen.findByText(nextTargets.bash)).toBeVisible();
  await userEvent.click(install);
  expect(setup).toHaveBeenNthCalledWith(1, expect.objectContaining({ pathTargets }));
  expect(setup).toHaveBeenNthCalledWith(2, expect.objectContaining({ pathTargets: nextTargets }));
});

it("allows installing the required integrations after clearing an unavailable PATH option", async () => {
  const setup = vi.spyOn(desktop, "setup").mockResolvedValue(completed);
  render(<SetupPanel status={{ ...initial, path_targets: null, path_target_error: "Unsafe shell profile: /home/user/.bash_login" }} onComplete={() => {}} onRefresh={() => {}} />);
  const path = await screen.findByRole("checkbox", { name: /Add the reversible managed PATH block/ });
  expect(path).toBeChecked();
  expect(screen.getByText("Unsafe shell profile: /home/user/.bash_login")).toBeVisible();
  const install = screen.getByRole("button", { name: "Install and verify integrations" });
  expect(install).toBeDisabled();
  await userEvent.click(path);
  expect(install).toBeEnabled();
  await userEvent.click(install);
  expect(setup).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ pathTargets: null }));
});

it("opens the public agreement dialog by keyboard, traps focus and returns it without accepting or installing", async () => {
  const user = userEvent.setup();
  const setup = vi.spyOn(desktop, "setup");
  render(<DesktopGate>Console</DesktopGate>);
  const checkbox = await screen.findByRole("checkbox", { name: "I accept this version of the installation agreement." });
  await user.click(checkbox);
  const link = screen.getByRole("button", { name: "installation agreement" });
  link.focus();
  await user.keyboard("{Enter}");
  const dialog = screen.getByRole("dialog", { name: "Installation agreement" });
  const body = within(dialog).getByLabelText("Full installation agreement");
  const close = within(dialog).getByRole("button", { name: "Close" });
  await waitFor(() => expect(body).toHaveFocus());
  await user.tab();
  expect(close).toHaveFocus();
  await user.tab();
  expect(body).toHaveFocus();
  await user.tab({ shift: true });
  expect(close).toHaveFocus();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(link).toHaveFocus());
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(checkbox).not.toBeChecked();
  await user.keyboard(" ");
  expect(screen.getByRole("dialog", { name: "Installation agreement" })).toBeVisible();
  await user.click(screen.getByRole("button", { name: "Close" }));
  expect(checkbox).not.toBeChecked();
  expect(setup).not.toHaveBeenCalled();
});

it("cancels repair without writing system integrations", async () => {
  vi.mocked(desktop.status).mockResolvedValue(completed);
  const setup = vi.spyOn(desktop, "setup");
  render(<DesktopGate><DesktopSettings /></DesktopGate>);
  await userEvent.click(await screen.findByRole("button", { name: "Repair integrations" }));
  await acknowledge();
  await userEvent.click(screen.getByRole("button", { name: "Cancel repair" }));
  expect(screen.queryByRole("heading", { name: "Repair desktop integrations" })).not.toBeInTheDocument();
  expect(setup).not.toHaveBeenCalled();
});

it("keeps the console accessible and waits for both repair blockers to clear", async () => {
  const conflict = { path: initial.cli_path, reason: "User-owned executable" };
  const pending = { ...completed, complete: false, can_open: true, cli_update_pending: true, upgrade_blocked: true, conflicts: [conflict] };
  vi.mocked(desktop.status).mockResolvedValue(pending);
  const setup = vi.spyOn(desktop, "setup").mockResolvedValue(completed);
  const user = userEvent.setup();
  render(<DesktopGate><DesktopSettings /><button>Workspaces</button></DesktopGate>);
  const trigger = await screen.findByRole("button", { name: "Repair integrations" });
  expect(screen.getByRole("button", { name: "Workspaces" })).toBeVisible();
  expect(screen.queryByText("User-owned executable")).not.toBeInTheDocument();
  await user.click(trigger);
  const dialog = await screen.findByRole("dialog", { name: "Repair desktop integrations" });
  expect(within(dialog).getByText(/User-owned executable/)).toBeVisible();
  expect(within(dialog).getByText("CLI update is waiting for running projects")).toBeVisible();
  const migration = await within(dialog).findByRole("checkbox", { name: /Back up and migrate/ });
  await user.click(migration);
  const install = within(dialog).getByRole("button", { name: "Install and verify integrations" });
  expect(install).toBeDisabled();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(trigger).toHaveFocus());
  expect(setup).not.toHaveBeenCalled();

  vi.mocked(desktop.status).mockResolvedValue({ ...pending, upgrade_blocked: false });
  await user.click(trigger);
  const reopened = await screen.findByRole("dialog", { name: "Repair desktop integrations" });
  const retry = await within(reopened).findByRole("button", { name: "Install and verify integrations" });
  expect(retry).toBeDisabled();
  await user.click(within(reopened).getByRole("checkbox", { name: /Back up and migrate/ }));
  await user.click(retry);
  expect(setup).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ migrateConflicts: true }));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(screen.getByRole("button", { name: "Workspaces" })).toBeVisible();
});

it("refuses an incomplete localized agreement without substituting the other language", async () => {
  const incomplete = { ...agreement };
  Reflect.deleteProperty(incomplete, "text_zh_cn");
  vi.mocked(desktop.agreement).mockResolvedValue(incomplete);
  const setup = vi.spyOn(desktop, "setup");
  render(<DesktopGate>Console</DesktopGate>);
  expect(await screen.findByText(/The complete installation agreement is unavailable/)).toBeVisible();
  expect(screen.queryByRole("button", { name: "installation agreement" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Install and verify integrations" })).toBeDisabled();
  expect(setup).not.toHaveBeenCalled();
  vi.mocked(desktop.agreement).mockResolvedValue(agreement);
  await userEvent.click(screen.getByRole("button", { name: "Load full agreement" }));
  expect(await screen.findByRole("button", { name: "installation agreement" })).toBeVisible();
  expect(screen.getByRole("button", { name: "Install and verify integrations" })).toBeEnabled();
});
