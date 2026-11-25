// Run with the web dev server: node src/test/desktop-agreement.browser.mjs [output-directory]
import { chromium, expect } from '@playwright/test';
import { mkdir, writeFile } from 'node:fs/promises';

const baseURL = process.env.DESKTOP_AGREEMENT_URL || 'http://127.0.0.1:5177';
const out = process.argv[2] || '/tmp/stackharbor-agreement-layout';
await mkdir(out, { recursive: true });
const browser = await chromium.launch({ channel: 'chrome', headless: true });
const results = [];
try {
  for (const language of ['zh-CN', 'en']) {
    for (const fontSize of ['sm', 'md', 'lg']) {
      for (const viewport of [{ width: 720, height: 480 }, { width: 1180, height: 800 }]) {
        const page = await browser.newPage({ viewport });
        try {
          await page.addInitScript(({ language, fontSize }) => {
            localStorage.setItem('stackharbor.language', language);
            localStorage.setItem('stackharbor.font-size', fontSize);
          }, { language, fontSize });
          await page.goto(`${baseURL}/desktop/setup-preview`);
          const trigger = page.getByRole('button', { name: language === 'en' ? 'installation agreement' : '安装协议', exact: true });
          await trigger.click();
          const dialog = page.getByRole('dialog');
          const close = dialog.getByRole('button', { name: language === 'en' ? 'Close' : '关闭', exact: true });
          await page.screenshot({ path: `${out}/${language}-${fontSize}-${viewport.width}x${viewport.height}.png`, animations: 'disabled' });
          const bounds = await dialog.boundingBox();
          const button = await close.boundingBox();
          results.push({ language, fontSize, viewport, dialog: bounds, close: button });
          expect(bounds.y).toBeGreaterThanOrEqual(0);
          expect(bounds.y + bounds.height).toBeLessThanOrEqual(viewport.height);
          expect(button.y).toBeGreaterThanOrEqual(bounds.y);
          expect(button.y + button.height, 'Close button must fit inside the dialog').toBeLessThanOrEqual(bounds.y + bounds.height);
          await expect(close).toBeInViewport({ ratio: 1 });
          const body = dialog.locator('pre');
          if (viewport.height === 480) {
            // The agreement remains readable by scrolling, while the footer stays visible.
            expect(await body.evaluate(e => e.clientHeight)).toBeGreaterThan(0);
            expect(await body.evaluate(e => e.scrollHeight > e.clientHeight)).toBe(true);
            await body.evaluate(e => { e.scrollTop = e.scrollHeight; });
            expect(await body.evaluate(e => e.scrollTop)).toBeGreaterThan(0);
            await expect(close).toBeInViewport({ ratio: 1 });
          }
          await close.click();
          await expect(dialog).not.toBeVisible();
          await expect(trigger).toBeFocused();
        } finally {
          await page.close();
        }
      }
    }
  }
  console.log(`Passed ${results.length} agreement layouts (both languages, all font sizes, minimum and default windows).`);
} finally {
  await writeFile(`${out}/geometry.json`, JSON.stringify(results, null, 2));
  await browser.close();
}
