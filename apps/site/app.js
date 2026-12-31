// Whippet Official Site — Bilingual (EN default / zh-TW), Zero-CDN Navigation & Interactive Workbench

const LOCALE_KEY = 'whippet.site.locale';

const I18N = {
  en: {
    'meta.title': 'Whippet · Self-hosted Playwright testing',
    'meta.description': 'Describe a user flow, review the browser report and publish a reusable Playwright test.',
    'a11y.skip': 'Skip to main content',
    'nav.brandAria': 'Whippet Home',
    'nav.menuAria': 'Toggle navigation menu',
    'nav.primaryAria': 'Primary navigation',
    'nav.localeAria': 'Language switcher',
    'nav.menu': 'Menu',
    'nav.coreValue': 'Core Value',
    'nav.workbench': 'UI Preview',
    'nav.workflow': 'Workflow',
    'nav.quickstart': 'Quick Start',
    'nav.demo': 'Live Demo',
    'hero.title': 'Turn user flows into reusable Playwright tests',
    'hero.lead': 'Before a release, QA can describe a checkout scenario in chat, including what should happen at each step. Whippet drafts the script and runs it in a browser so the team can review the report before signing off.',
    'hero.ctaDemo': 'Try Live Demo',
    'hero.ctaPreview': 'Preview the UI',
    'hero.artAlt': 'Whippet with a test checklist',
    'cv.title': 'Testing a checkout discount',
    'cv.s1Title': 'Set the expected total',
    'cv.s1Desc': '“In the cart, enter WELCOME10 and click Apply. Check that the NT$100 discount brings the total from NT$1,000 to NT$900.”',
    'cv.s2Title': 'Check the result',
    'cv.s2Desc': 'The original script checked only the total. Review the updated script and its run report to check both the discount and the final total.',
    'cv.s3Title': 'Rerun before the next release',
    'cv.s3Desc': 'Once published, the test runs on a Worker without AI. The team can compare each new run against the same expected results.',
    'wb.title': 'Explore Whippet',
    'wb.intro': 'In the test editor, expand “View script changes” to see the checks added for WELCOME10. The demo uses synthetic data in Traditional Chinese.',
    'wb.features': 'Preview features',
    'wb.editor': 'Test editor',
    'wb.workspace': 'Workspace',
    'wb.catalog': 'Shared steps',
    'wb.openDemo': 'Full Demo',
    'wf.title': 'How Whippet works',
    'wf.slips.title': 'Following the three slips',
    'wf.slips.desc': 'Yellow tracks drafting, verification, summary and publication. Blue shows script changes. Pink shows the run result for sign-off.',
    'pr.title': 'Publication requirements',
    'pr.desc': 'Editing a script invalidates the old result. A reviewer must sign off on the latest passing run, its report and the acceptance summary.',
    'ar.title': 'Self-hosted architecture',
    'ar.desc': 'The server stores versions and run records in PostgreSQL. The manager starts isolated workers to run Playwright and generate reports.',
    'qs.title': 'Quick start with Docker Compose',
    'qs.cmdTitle': 'Start Whippet locally',
    'qs.copyBtn': 'Copy command',
    'qs.copiedBtn': 'Copied',
    'qs.copyFailBtn': 'Select to copy',
    'qs.copyAria': 'Copied startup command to clipboard',
    'qs.stepsTitle': 'Run a sample test',
    'qs.st1Desc': 'Open http://localhost:18080 and sign in as QA User.',
    'qs.st2Desc': 'Run the passing fixture (固定頁面：成功範例) and open its Playwright report.',
    'qs.linkDeploy': 'Deployment Guide',
    'footer.linksAria': 'Project links',
    'footer.spec': 'SPEC',
    'footer.design': 'DESIGN.md',
    'footer.product': 'Principles',
  },
  'zh-TW': {
    'meta.title': 'Whippet · 自架 Playwright 測試工作台',
    'meta.description': '用白話描述操作流程，核對瀏覽器報告後，發佈可重跑的 Playwright 測試。',
    'a11y.skip': '跳至主要內容',
    'nav.brandAria': 'Whippet 首頁',
    'nav.menuAria': '開啟主導覽',
    'nav.primaryAria': '主導覽',
    'nav.localeAria': '語言切換',
    'nav.menu': '選單',
    'nav.coreValue': '核心價值',
    'nav.workbench': '介面預覽',
    'nav.workflow': '三聯單流程',
    'nav.quickstart': '快速開始',
    'nav.demo': '線上展示',
    'hero.title': '把操作流程變成可重跑的 Playwright 測試',
    'hero.lead': '改版前，QA 可以在對話中描述結帳步驟和預期結果。Whippet 會草擬腳本並在瀏覽器實測，讓 QA 核對執行報告後再決定是否簽收。',
    'hero.ctaDemo': '試用線上展示',
    'hero.ctaPreview': '預覽介面',
    'hero.artAlt': '惠比特犬與測試清單',
    'cv.title': '以結帳折扣為例',
    'cv.s1Title': '說明預期金額',
    'cv.s1Desc': '「在購物車輸入 WELCOME10，按下『套用』，確認折抵 100 元，總額從 1,000 元降到 900 元。」',
    'cv.s2Title': '核對實測結果',
    'cv.s2Desc': '原本的腳本只檢查總額。對照新版腳本和同一版的執行報告，確認折抵金額和結帳總額都符合預期。',
    'cv.s3Title': '下次改版前重跑',
    'cv.s3Desc': '簽收並發佈後，Worker 就能依照相同的預期結果執行測試，無須再呼叫 AI。',
    'wb.title': '探索 Whippet',
    'wb.intro': '在測試編輯器的對話中展開「查看腳本差異」，找出新版腳本如何檢查 WELCOME10 的折抵金額。展示使用合成資料，介面為繁體中文。',
    'wb.features': '預覽功能',
    'wb.editor': '測試編輯器',
    'wb.workspace': '工作區',
    'wb.catalog': '共用步驟庫',
    'wb.openDemo': '完整展示',
    'wf.title': 'Whippet 如何運作',
    'wf.slips.title': '如何看三聯單',
    'wf.slips.desc': '黃單追蹤改稿、驗證、摘要與發佈進度。藍單列出腳本差異，粉紅單顯示驗證結果，供簽收時核對。',
    'pr.title': '發佈條件',
    'pr.desc': '修改腳本後，舊驗證結果即失效。最新版本須實測通過，並由人員核對報告與驗收摘要後簽收。',
    'ar.title': '自架架構',
    'ar.desc': 'Server 將版本與執行紀錄存入 PostgreSQL。Manager 啟動隔離的 Worker 執行 Playwright 並產出報告。',
    'qs.title': '用 Docker Compose 快速開始',
    'qs.cmdTitle': '啟動本機環境',
    'qs.copyBtn': '複製指令',
    'qs.copiedBtn': '已複製',
    'qs.copyFailBtn': '請手動複製',
    'qs.copyAria': '已複製啟動指令到剪貼簿',
    'qs.stepsTitle': '執行範例測試',
    'qs.st1Desc': '開啟 http://localhost:18080，以 QA User 登入。',
    'qs.st2Desc': '執行「固定頁面：成功範例」，查看 Playwright 報告。',
    'qs.linkDeploy': '正式部署指南',
    'footer.linksAria': '專案文件連結',
    'footer.spec': '產品規格',
    'footer.design': '介面設計',
    'footer.product': '產品原則',
  },
};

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
const previewLocale = () => (document.documentElement.lang === 'en' ? 'en' : 'zh-TW');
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
function initCopyButtons(getLocale) {
  const statusEl = document.getElementById('copy-status');
  document.querySelectorAll('.copy-btn').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const target = document.getElementById(btn.dataset.copyTarget);
      if (!target) return;
      const dict = I18N[getLocale()] || I18N.en;
      try {
        await navigator.clipboard.writeText(target.textContent.trim());
        btn.textContent = dict['qs.copiedBtn'];
        if (statusEl) statusEl.textContent = dict['qs.copyAria'];
      } catch {
        btn.textContent = dict['qs.copyFailBtn'];
      }
      setTimeout(() => {
        const latest = I18N[getLocale()] || I18N.en;
        btn.textContent = latest['qs.copyBtn'];
      }, 2000);
    });
  });
}

/* ==========================================================================
   4. Bilingual Switcher (EN default / zh-TW)
   ========================================================================== */
function getInitialLocale() {
  try {
    const saved = localStorage.getItem(LOCALE_KEY);
    if (saved === 'en' || saved === 'zh-TW') return saved;
  } catch {
    // Ignore storage access errors
  }
  return 'en';
}

function applyLocale(locale) {
  const dict = I18N[locale] || I18N.en;
  document.documentElement.lang = locale === 'zh-TW' ? 'zh-Hant-TW' : 'en';
  syncPreviewLocale();
  document.title = dict['meta.title'];

  document.querySelector('meta[property="og:title"]').content = dict['meta.title'];
  document.querySelectorAll('meta[name="description"], meta[property="og:description"]').forEach((el) => {
    el.content = dict['meta.description'];
  });

  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    if (key && Object.hasOwn(dict, key)) {
      el.textContent = dict[key];
    }
  });

  document.querySelectorAll('[data-i18n-aria-label]').forEach((el) => {
    const key = el.getAttribute('data-i18n-aria-label');
    if (key && Object.hasOwn(dict, key)) {
      el.setAttribute('aria-label', dict[key]);
    }
  });

  document.querySelectorAll('[data-i18n-alt]').forEach((el) => {
    const key = el.getAttribute('data-i18n-alt');
    if (key && Object.hasOwn(dict, key)) {
      el.setAttribute('alt', dict[key]);
    }
  });

  document.querySelectorAll('.locale-btn[data-locale]').forEach((btn) => {
    const pressed = btn.getAttribute('data-locale') === locale;
    btn.setAttribute('aria-pressed', String(pressed));
  });

  document.querySelector('.product-preview').title =
    document.querySelector('.feature-tabs [aria-selected="true"]').textContent;
}

let currentLocale = getInitialLocale();
initNavbar();
initPreview();
applyLocale(currentLocale);
initCopyButtons(() => currentLocale);

document.querySelectorAll('.locale-btn[data-locale]').forEach((btn) => {
  btn.addEventListener('click', () => {
    const next = btn.getAttribute('data-locale');
    if (next !== 'en' && next !== 'zh-TW') return;
    currentLocale = next;
    try {
      localStorage.setItem(LOCALE_KEY, next);
    } catch {
      // Ignore storage access errors
    }
    applyLocale(currentLocale);
  });
});
