// Run against TestBrowserFixture. All API traffic reaches the production
// gateway/session host; only one accepted response is deliberately dropped.
import {readFile, writeFile, mkdir} from 'node:fs/promises';
import {chromium, expect} from '@playwright/test';
import {pathToFileURL} from 'node:url';

export async function checkLiveControl(page, fixture, out) {
  await mkdir(out, {recursive: true});
  const url = (await readFile(`${fixture}/url`, 'utf8')).trim();
  const base = new URL(url).origin;
  const sid = (await readFile(`${fixture}/session-id`, 'utf8')).trim();
  const ports = JSON.parse(await readFile(`${fixture}/ports.json`, 'utf8'));
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  await page.setViewportSize({width: 1440, height: 1000});
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], {origin: base});
  await page.goto(url);
  const built = await readFile(new URL('../../../internal/web/dist/index.html', import.meta.url), 'utf8');
  const asset = built.match(/src="([^"]+\.js)"/)[1];
  await expect(page.locator('script[type="module"]')).toHaveAttribute('src', asset);
  await expect(page.getByRole('button', {name: 'Refresh', exact: true})).toBeVisible();
  await expect(page.locator('vite-error-overlay')).toHaveCount(0);
  const inventory = () => page.evaluate(async () => (await (await fetch('/api/v1/inventory')).json()).data);
  await expect.poll(async () => (await inventory()).sessions.some(s => s.identity.session_id === sid)).toBe(true);
  const workspace = `${base}/workspaces/${sid}`;
  const cafe = page.getByRole('row').filter({has: page.getByRole('link', {name: 'Cafe API', exact: true})});
  const worker = page.getByRole('row').filter({has: page.getByRole('link', {name: 'Dock worker', exact: true})});
  const review = async action => {
    await cafe.getByRole('button', {name: action, exact: true}).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await expect(page.getByRole('dialog').getByText('cafe/api', {exact: true})).toBeVisible();
  };
  const accept = async (action, session = sid) => {
    const response = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/operations'));
    await page.getByRole('button', {name: `Confirm ${action}`, exact: true}).click();
    const operation = (await (await response).json()).data;
    await expect.poll(() => page.evaluate(async ({session, id}) =>
      (await (await fetch(`/api/v1/sessions/${session}/operations/${id}`)).json()).data?.state, {session, id: operation.id})).toBe('succeeded');
    return operation;
  };
  await expect(cafe.getByText('Ready', {exact: true})).toBeVisible();
  await expect(cafe.getByText('Listening', {exact: true})).toBeVisible();
  await expect(worker.getByText('Externally occupied', {exact: true})).toBeVisible();
  await page.getByRole('searchbox', {name: 'Search applications'}).fill(String(ports.api));
  await expect(cafe.getByText(`:${ports.api}`, {exact: true})).toBeVisible();
  await expect(worker).toHaveCount(0);
  await cafe.getByRole('link', {name: 'Logs for Cafe API'}).click();
  await expect(page.getByRole('region', {name: 'Logs for Cafe API', exact: true})).toBeVisible();
  await expect(cafe).toHaveCount(0);
  await page.getByRole('navigation', {name: 'Breadcrumb'}).getByRole('link', {name: 'Applications'}).click();
  await expect(page.getByRole('searchbox', {name: 'Search applications'})).toHaveValue(String(ports.api));
  await cafe.getByRole('link', {name: 'Cafe API', exact: true}).click();
  await expect(page.getByRole('complementary', {name: 'Cafe API'})).toBeVisible();
  const selectedURL = page.url();
  await review('Restart');
  const accepted = await accept('restart');
  const success = page.locator('[data-sonner-toast][data-type="success"]').filter({hasText: 'Operation succeeded'});
  await expect(success).toHaveCount(1);
  await expect(page).toHaveURL(selectedURL);
  await expect(cafe.getByText('Operation succeeded', {exact: true})).toHaveCount(0);
  await expect(cafe.getByRole('link', {name: 'Inspect operations'})).toHaveCount(0);
  await expect(page.getByRole('complementary', {name: 'Cafe API'})).toBeVisible();
  await success.getByRole('button', {name: 'Inspect operations', exact: true}).click();
  await expect(page).toHaveURL(`${base}/operations?${new URLSearchParams({session: sid, operation: accepted.id, q: accepted.id})}`);
  await page.goBack();
  await page.reload();
  await expect(page).toHaveURL(selectedURL);
  await expect(cafe.getByRole('link', {name: 'Inspect operations'})).toHaveCount(0);
  await expect(success).toHaveCount(0);
  expect(await page.evaluate(id => JSON.parse(sessionStorage.getItem('stackharbor.tracked-operations')).some(op => op.id === id), accepted.id)).toBe(true);
  await page.screenshot({path: `${out}/accepted-after-reload.png`, fullPage: true});
  await review('Stop');
  await accept('stop');
  await expect(cafe.getByText('Configured, free', {exact: true})).toBeVisible();
  await review('Start');
  await accept('start');
  await expect(cafe.getByText('Listening', {exact: true})).toBeVisible();
  await expect(page).toHaveURL(selectedURL);

  await page.goto(base);
  await worker.getByRole('link', {name: 'Dock worker', exact: true}).click();
  const dockSession = new URL(page.url()).searchParams.get('session');
  const reviewPort = async tab => {
    await tab.getByRole('button', {name: `Review port ${ports.external}`, exact: true}).click();
    const dialog = tab.getByRole('dialog');
    await expect(dialog.getByText(new RegExp(`Release external listener on port ${ports.external}.*PID ${ports.externalPID}`))).toBeVisible();
  };
  await reviewPort(page);
  await page.getByRole('dialog').getByRole('button', {name: 'Cancel', exact: true}).click();
  await expect(worker.getByText('Externally occupied', {exact: true})).toBeVisible();
  const stalePlan = await page.context().newPage();
  try {
    await stalePlan.goto(page.url());
    await reviewPort(stalePlan);
    await reviewPort(page);
    await accept('release', dockSession);
    await expect(worker.getByText('Configured, free', {exact: true})).toBeVisible();
    await stalePlan.getByRole('button', {name: 'Confirm release', exact: true}).click();
    await expect(stalePlan.getByRole('dialog').getByText(/Plan changed or expired/)).toBeVisible();
  } finally {
    await stalePlan.close();
  }

  await page.goto(`${workspace}/logs?target=cafe%2Fapi`);
  await expect(page.locator('.log-lines').getByText('fixture ready', {exact: true}).first()).toBeVisible();
  await expect(page.locator('.log-lines img')).toHaveCount(0);
  await expect(page.getByRole('button', {name: 'Pause following', exact: true})).toBeVisible();
  for (let attempt = 0; attempt < 3; attempt++) {
    await page.reload();
    await expect(page.locator('.log-lines').getByText('fixture ready', {exact: true}).first()).toBeVisible();
    await expect(page.getByRole('button', {name: 'Pause following', exact: true})).toBeVisible();
  }
  await page.getByRole('textbox', {name: 'Search logs'}).fill('fixture');
  await page.getByRole('button', {name: 'Copy visible logs', exact: true}).click();
  await expect(page.getByRole('status').filter({hasText: 'Copied'})).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('fixture');
  await page.getByRole('textbox', {name: 'Search logs'}).fill('');
  await page.getByRole('button', {name: 'Pause following', exact: true}).click();
  await writeFile(`${fixture}/append-log`, '1');
  await expect(page.getByRole('button', {name: /new entries · Jump to latest/})).toBeVisible();
  await page.getByRole('button', {name: 'Resume following', exact: true}).click();
  await expect(page.locator('.log-lines').getByText('live acceptance appended output', {exact: true})).toBeVisible();
  await writeFile(`${fixture}/disconnect`, '1');
  await expect.poll(() => readFile(`${fixture}/disconnected`, 'utf8').catch(() => ''), {timeout: 10000}).toBe('1');
  await expect.poll(async () => {
    try { return (await inventory()).sessions.some(s => s.identity.session_id === sid && s.available); }
    catch { return false; }
  }, {timeout: 15000}).toBe(true);
  await writeFile(`${fixture}/append-log`, '2');
  await expect(page.locator('.log-lines').getByText('live acceptance appended output', {exact: true})).toHaveCount(2, {timeout: 15000});
  await page.getByRole('navigation', {name: 'Breadcrumb'}).getByRole('link', {name: 'Applications'}).click();
  await expect(cafe).toBeVisible();

  let dropped;
  let submits = 0;
  await page.route('**/api/v1/sessions/*/operations', async route => {
    if (route.request().method() !== 'POST') return route.continue();
    submits++;
    const response = await route.fetch();
    expect(response.ok()).toBe(true);
    dropped = (await response.json()).data;
    await route.abort('connectionreset');
  });
  await review('Restart');
  await page.getByRole('button', {name: 'Confirm restart', exact: true}).click();
  await expect(page.getByRole('dialog').getByText(/Request outcome unknown/)).toBeVisible();
  await expect(page.getByRole('button', {name: 'Confirm restart', exact: true})).toBeDisabled();
  await page.getByRole('dialog').getByRole('button', {name: 'Inspect operations', exact: true}).click();
  await expect.poll(() => Boolean(dropped?.id)).toBe(true);
  await page.getByRole('textbox', {name: 'Filter operations'}).fill(dropped.id);
  const operationDetails = page.getByRole('table', {name: 'operations'}).locator('td[data-column="results"] button');
  await operationDetails.click();
  await expect(page.getByRole('dialog', {name: 'Operation details'}).getByRole('link', {name: dropped.id, exact: true})).toBeVisible();
  expect(submits).toBe(1);
  await page.unroute('**/api/v1/sessions/*/operations');
  await page.goto(`${base}/operations?session=${sid}&operation=${dropped.id}&q=${dropped.id}`);
  await page.reload();
  await operationDetails.click();
  await expect(page.getByRole('dialog', {name: 'Operation details'}).getByRole('link', {name: dropped.id, exact: true})).toBeVisible();

  await writeFile(`${fixture}/close-primary`, '1');
  await expect.poll(async () => (await inventory()).sessions.some(s => s.identity.session_id === sid), {timeout: 15000}).toBe(false);
  await page.reload();
  await expect(page.getByText('Some operation outcomes are unavailable', {exact: true})).toBeVisible();
  await expect(page.getByText('Missing results do not imply success.', {exact: false})).toBeVisible();
  await page.setViewportSize({width: 390, height: 844});
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({path: `${out}/ended-session-mobile.png`, fullPage: true});
  expect(errors).toEqual([]);
  const result = {accepted: accepted.id, dropped: dropped.id, droppedSubmissions: submits, errors,
    checks: ['real port observation and search', 'standalone logs and start/stop/restart', 'success toast and exact operation action', 'accepted operation reload without replay', 'conflict release scoped to fixture PID', 'changed plan refused', 'logs copy/pause/resume', 'SSE reconnect', 'accepted response loss without retry', 'exact operation bookmark', 'ended session unknown outcome', 'mobile overflow']};
  await writeFile(`${out}/result.json`, JSON.stringify(result, null, 2));
  return result;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const [fixture, out = '/tmp/stackharbor-live-control'] = process.argv.slice(2);
  if (!fixture) throw Error('Pass the TestBrowserFixture directory');
  const browser = await chromium.launch({ channel: process.env.CI ? undefined : 'chrome',headless: true});
  try {
    const context = await browser.newContext({locale:'en-US'});
    const page = await context.newPage();
    try { console.log(await checkLiveControl(page, fixture, out)); }
    catch (error) {
      await mkdir(out, {recursive: true});
      await page.screenshot({path: `${out}/failure.png`, fullPage: true}).catch(() => {});
      await writeFile(`${out}/failure.txt`, `${page.url()}\n${await page.locator('body').innerText()}`);
      throw error;
    }
  } finally { await browser.close(); }
}
