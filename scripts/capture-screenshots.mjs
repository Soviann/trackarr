#!/usr/bin/env node
/**
 * Capture mobile (412x916) and desktop (1440x900) English WebP screenshots
 * against a running Trackarr instance (e.g. a seeded demo database).
 *
 * Usage:
 *   BASE_URL=http://localhost:8080 node scripts/capture-screenshots.mjs
 *
 * Optional env vars:
 *   BASE_URL        Target Trackarr URL (default: http://localhost:8080)
 *   TITLE_ID        Example title ID for /title/:id (default: auto-detected from library)
 *   PLAYWRIGHT_PATH Override playwright module path
 *   WEBP_QUALITY    WebP quality 0..1 (default: 0.85)
 */

import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const playwrightPath = process.env.PLAYWRIGHT_PATH || 'playwright';
const { chromium } = require(playwrightPath);

const BASE_URL = (process.env.BASE_URL || 'http://localhost:8080').replace(/\/+$/, '');
const WEBP_QUALITY = Number(process.env.WEBP_QUALITY || '0.85');
const OUT_ROOT = path.resolve('docs/assets/screenshots');

const MOBILE_VIEWPORT = { width: 412, height: 916 };
const DESKTOP_VIEWPORT = { width: 1440, height: 900 };

const MOBILE_SHOTS = [
  { file: 'mobile/01-library.webp', path: '/' },
  { file: 'mobile/02-continue-watching.webp', path: '/continue-watching' },
  { file: 'mobile/03-title-detail.webp', path: '__TITLE__' },
  { file: 'mobile/04-search.webp', path: '/search' },
  { file: 'mobile/05-calendar.webp', path: '/calendar' },
  { file: 'mobile/06-stats.webp', path: '/stats' },
  { file: 'mobile/07-admin.webp', path: '/admin' },
  { file: 'mobile/08-wrapped.webp', path: '/wrapped' },
  { file: 'mobile/09-add.webp', path: '/add' },
  { file: 'mobile/10-diagnostics.webp', path: '/admin/diagnostics' },
];

const DESKTOP_SHOTS = [
  { file: 'desktop/01-library.webp', path: '/' },
  { file: 'desktop/02-title-detail.webp', path: '__TITLE__' },
  { file: 'desktop/03-calendar.webp', path: '/calendar' },
  { file: 'desktop/04-admin-diagnostics.webp', path: '/admin/diagnostics' },
];

async function forceEnglishAndDark(page) {
  await page.addInitScript(() => {
    try {
      localStorage.setItem('trackarr_lang', 'en');
      localStorage.setItem('i18nextLng', 'en');
    } catch {}
  });
}

async function saveWebP(page, outFile) {
  const pngBuf = await page.screenshot({ type: 'png', animations: 'disabled' });
  const webpB64 = await page.evaluate(
    async ({ dataUrl, quality }) => {
      const img = new Image();
      img.src = dataUrl;
      await img.decode();
      const canvas = document.createElement('canvas');
      canvas.width = img.naturalWidth;
      canvas.height = img.naturalHeight;
      canvas.getContext('2d').drawImage(img, 0, 0);
      return canvas.toDataURL('image/webp', quality).split(',')[1];
    },
    { dataUrl: `data:image/png;base64,${pngBuf.toString('base64')}`, quality: WEBP_QUALITY },
  );
  const fullPath = path.join(OUT_ROOT, outFile);
  fs.mkdirSync(path.dirname(fullPath), { recursive: true });
  fs.writeFileSync(fullPath, Buffer.from(webpB64, 'base64'));
  console.log(`Saved ${outFile} (${Math.round((webpB64.length * 0.75) / 1024)} KB)`);
}

async function resolveTitlePath(page) {
  if (process.env.TITLE_ID) return `/title/${process.env.TITLE_ID}`;
  await page.goto(`${BASE_URL}/`, { waitUntil: 'networkidle' });
  const href = await page.locator('a[href^="/title/"]').first().getAttribute('href');
  return href || '/title/1';
}

async function captureSet(browser, contextOpts, shots, titlePath) {
  const ctx = await browser.newContext({
    ...contextOpts,
    locale: 'en-US',
    colorScheme: 'dark',
  });
  const page = await ctx.newPage();
  await forceEnglishAndDark(page);
  for (const shot of shots) {
    const target = shot.path === '__TITLE__' ? titlePath : shot.path;
    const url = `${BASE_URL}${target}`;
    await page.goto(url, { waitUntil: 'networkidle' });
    await page.waitForTimeout(500);
    await saveWebP(page, shot.file);
  }
  await ctx.close();
}

async function main() {
  const browser = await chromium.launch();
  try {
    const probeCtx = await browser.newContext({ viewport: MOBILE_VIEWPORT, locale: 'en-US', colorScheme: 'dark' });
    const probePage = await probeCtx.newPage();
    await forceEnglishAndDark(probePage);
    const titlePath = await resolveTitlePath(probePage);
    await probeCtx.close();

    await captureSet(browser, { viewport: MOBILE_VIEWPORT, deviceScaleFactor: 2, isMobile: true, hasTouch: true }, MOBILE_SHOTS, titlePath);
    await captureSet(browser, { viewport: DESKTOP_VIEWPORT, deviceScaleFactor: 1.5 }, DESKTOP_SHOTS, titlePath);
  } finally {
    await browser.close();
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
