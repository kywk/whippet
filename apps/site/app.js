// Whippet Official Site — Language Packs (EN default), Zero-CDN Navigation & Interactive Workbench

import { createI18n } from './dogstack-i18n.js';

// build.mjs writes the manifest and one language pack per locale.
const manifest = JSON.parse(document.getElementById('locales').textContent);
const LOCALE_KEY = 'whippet.site.locale';
const supported = (tag) => manifest.locales.some((locale) => locale.tag === tag);

function savedLocale() {
  try {
    const saved = localStorage.getItem(LOCALE_KEY);
    if (supported(saved)) return saved;
  } catch {
    // Ignore storage access errors
  }
  return manifest.default;
}

// The homepage keeps its own choice and default, separate from the product's theme.js.
let chosen = savedLocale();
window.dogstackLocale = {
  get value() { return chosen; },
  set(tag) {
    chosen = tag;
    try {
      localStorage.setItem(LOCALE_KEY, tag);
    } catch {
      // Ignore storage access errors
    }
  },
};

const i18n = createI18n({
  manifest,
  async load(tag) {
    const response = await fetch(`./locales/${tag}.json`, { cache: 'no-cache' });
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    return response.json();
  },
});

/* ==========================================================================
   1. Responsive Navigation Drawer (Zero-CDN, Click + Outside + Escape)
   ========================================================================== */
function initNavbar() {
  const header = document.getElementById('site-header');
  const toggleBtn = document.getElementById('nav-toggle');
  const menu = header?.querySelector('.frame-bar');
  if (!header || !toggleBtn || !menu) return;

  function setMenuOpen(open, restoreFocus = false) {
    menu.classList.toggle('is-open', open);
    toggleBtn.setAttribute('aria-expanded', String(open));
    if (open) {
      menu.querySelector('.frame-links a').focus({ preventScroll: true });
    } else if (restoreFocus) {
      toggleBtn.focus();
    }
  }

  toggleBtn.addEventListener('click', () => {
    const next = toggleBtn.getAttribute('aria-expanded') !== 'true';
    setMenuOpen(next, false);
  });

  menu.addEventListener('click', (event) => {
    const link = event.target.closest('a[href^="#"]');
    if (link) {
      setMenuOpen(false, false);
    }
  });

  document.addEventListener('click', (event) => {
    if (toggleBtn.getAttribute('aria-expanded') === 'true' && !header.contains(event.target)) {
      setMenuOpen(false, false);
    }
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && toggleBtn.getAttribute('aria-expanded') === 'true') {
      event.preventDefault();
      setMenuOpen(false, true);
    }
  });

  window.addEventListener('resize', () => {
    if (window.innerWidth >= 1280 && toggleBtn.getAttribute('aria-expanded') === 'true') {
      setMenuOpen(false, false);
    }
  });

  // Update aria-current="page" as sections scroll into view
  const navLinks = [...menu.querySelectorAll('.site-nav a[href^="#"]')];
  const sections = navLinks
    .map((a) => document.querySelector(a.getAttribute('href')))
    .filter(Boolean);

  if (sections.length && 'IntersectionObserver' in window) {
    const observer = new IntersectionObserver(
      (entries) => {
        const visible = entries
          .filter((e) => e.isIntersecting)
          .sort((a, b) => b.intersectionRatio - a.intersectionRatio)[0];
        if (!visible) return;
        const id = `#${visible.target.id}`;
        navLinks.forEach((a) => {
          if (a.getAttribute('href') === id) {
            a.setAttribute('aria-current', 'page');
          } else {
            a.removeAttribute('aria-current');
          }
        });
      },
      { rootMargin: '-25% 0px -60% 0px', threshold: [0.1, 0.4] },
    );
    sections.forEach((sec) => observer.observe(sec));
  }
}

// The embedded Demo follows the page language without reloading.
const previewLocale = () => i18n.locale;
let previewLoaded = false;

function syncPreviewLocale() {
  const frame = document.querySelector('.product-preview');
  const demo = frame.contentWindow?.dogstackLocale;
  if (demo) demo.set(previewLocale());
  else if (!previewLoaded) {
    const src = frame.getAttribute('src').replace(/([?&]lang=)[^&]*/, `$1${previewLocale()}`);
    if (src !== frame.getAttribute('src')) frame.setAttribute('src', src);
  }
}

function initPreview() {
  const tabs = [...document.querySelectorAll('.feature-tabs [role="tab"]')];
  const panel = document.getElementById('product-panel');
  const frame = panel.querySelector('iframe');
  // A language change while the frame was loading is applied here.
  frame.addEventListener('load', () => { previewLoaded = true; syncPreviewLocale(); });
  const routes = { editor: '&test=test-checkout', workspace: '', catalog: '&view=catalog' };

  function select(active) {
    if (active.getAttribute('aria-selected') === 'true') return;
    for (const tab of tabs) {
      tab.setAttribute('aria-selected', String(tab === active));
      tab.tabIndex = tab === active ? 0 : -1;
    }
    panel.setAttribute('aria-labelledby', active.id);
    frame.title = active.textContent;
    frame.contentWindow.location.replace('./demo/?preview&theme=light&lang=' + previewLocale() + '&workspace=ws-shop' + routes[active.dataset.feature]);
  }

  tabs.forEach((tab, index) => {
    tab.addEventListener('click', () => select(tab));
    tab.addEventListener('keydown', (event) => {
      const keys = {
        ArrowRight: (index + 1) % tabs.length,
        ArrowLeft: (index + tabs.length - 1) % tabs.length,
        Home: 0,
        End: tabs.length - 1,
      };
      if (!Object.hasOwn(keys, event.key)) return;
      event.preventDefault();
      const next = tabs[keys[event.key]];
      next.focus();
      select(next);
    });
  });
}

/* ==========================================================================
   3. Copy Quickstart Command Buttons
   ========================================================================== */
function initCopyButtons() {
  const statusEl = document.getElementById('copy-status');
  document.querySelectorAll('.copy-btn').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const target = document.getElementById(btn.dataset.copyTarget);
      if (!target) return;
      try {
        await navigator.clipboard.writeText(target.textContent.trim());
        btn.textContent = i18n.t('qs.copiedBtn');
        if (statusEl) statusEl.textContent = i18n.t('qs.copyAria');
      } catch {
        btn.textContent = i18n.t('qs.copyFailBtn');
      }
      setTimeout(() => {
        btn.textContent = i18n.t('qs.copyBtn');
      }, 2000);
    });
  });
}

/* ==========================================================================
   4. Language Switcher (languages come from locales/manifest.json)
   ========================================================================== */
function applyLocale() {
  document.documentElement.lang = i18n.locale;
  syncPreviewLocale();
  document.title = i18n.t('meta.title');

  document.querySelector('meta[property="og:title"]').content = i18n.t('meta.title');
  document.querySelectorAll('meta[name="description"], meta[property="og:description"]').forEach((el) => {
    el.content = i18n.t('meta.description');
  });

  document.querySelectorAll('[data-i18n]').forEach((el) => {
    el.textContent = i18n.t(el.dataset.i18n);
  });
  for (const name of ['aria-label', 'alt', 'href']) {
    document.querySelectorAll(`[data-i18n-${name}]`).forEach((el) => {
      el.setAttribute(name, i18n.t(el.getAttribute(`data-i18n-${name}`)));
    });
  }

  document.querySelectorAll('.locale-btn[data-locale]').forEach((btn) => {
    btn.setAttribute('aria-pressed', String(btn.dataset.locale === i18n.locale));
  });

  document.querySelector('.product-preview').title =
    document.querySelector('.feature-tabs [aria-selected="true"]').textContent;
}

// A failed download keeps the current language. Selecting the language again retries.
function showLocaleError(tag) {
  const notice = document.getElementById('locale-error');
  const name = manifest.locales.find((locale) => locale.tag === tag)?.name;
  notice.textContent = name && i18n.has('nav.localeFailed') ? i18n.t('nav.localeFailed', { name }) : '';
  notice.hidden = !notice.textContent;
}

initNavbar();
initPreview();
i18n.onError = () => showLocaleError(chosen);
try {
  await i18n.start();
  applyLocale();
} catch {
  // No pack could be loaded. The page keeps the default language written in index.html.
}
i18n.subscribe(applyLocale);
document.documentElement.removeAttribute('data-locale-pending');
initCopyButtons();

document.querySelectorAll('.locale-btn[data-locale]').forEach((btn) => {
  btn.addEventListener('click', async () => {
    try {
      await i18n.set(btn.dataset.locale);
      showLocaleError();
    } catch {
      showLocaleError(btn.dataset.locale);
    }
  });
});
