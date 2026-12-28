// Whippet Official Site — Interactive Workbench & Modern Web Navigation

// Conditionally load popover polyfill only when native support is missing
if (!Object.hasOwn(HTMLElement.prototype, 'popover')) {
  import('https://unpkg.com/@oddbird/popover-polyfill@latest/dist/popover.min.js').catch(() => {});
}

/* ==========================================================================
   1. Responsive Popover Navbar (ResizeObserver-driven is-wide)
   ========================================================================== */
function initNavbar() {
  const header = document.getElementById('site-header');
  const inner = header?.querySelector('.header-inner');
  const menu = document.getElementById('site-menu');
  if (!header || !inner || !menu) return;

  let lastHeaderWidth = 0;

  function syncLayout(force = false) {
    const currentWidth = header.clientWidth;
    const isCurrentlyWide = header.classList.contains('is-wide');
    if (!force && !isCurrentlyWide && currentWidth <= lastHeaderWidth) {
      lastHeaderWidth = currentWidth;
      return;
    }
    lastHeaderWidth = currentWidth;

    const wasOpen = menu.matches(':popover-open');
    header.classList.add('is-measuring');
    header.classList.add('is-wide');
    menu.removeAttribute('popover');

    const fitsInline = inner.scrollWidth <= inner.clientWidth + 1;
    if (!fitsInline) {
      header.classList.remove('is-wide');
      menu.setAttribute('popover', 'auto');
      if (wasOpen && typeof menu.showPopover === 'function') {
        try {
          menu.showPopover();
        } catch {
          // Ignore if already open or unsupported
        }
      }
    }

    requestAnimationFrame(() => {
      header.classList.remove('is-measuring');
    });
  }

  const ro = new ResizeObserver(() => syncLayout(false));
  ro.observe(header);
  ro.observe(menu);
  syncLayout(true);

  // Close mobile popover when clicking an anchor link
  menu.addEventListener('click', (event) => {
    const link = event.target.closest('a[href^="#"]');
    if (!link) return;
    if (!header.classList.contains('is-wide') && typeof menu.hidePopover === 'function') {
      try {
        menu.hidePopover();
      } catch {
        // Ignore
      }
    }
  });

  // Update aria-current="page" as sections scroll into view
  const navLinks = [...menu.querySelectorAll('a[href^="#"]')];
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

/* ==========================================================================
   2. Embedded Whippet Workbench Interactive State
   ========================================================================== */
function createInitialCases() {
  return [
    {
      id: 'checkout',
      name: '會員結帳與折扣碼驗證',
      stateText: '驗證已通過，待簽收發佈',
      statusKind: 'active',
      statusLabel: '草稿 rev 3 · 待簽收',
      filterFlags: { running: false, failed: false, unread: true },
      unread: true,
      published: false,
      version: null,
      rev: 3,
      time: '12/29 05:38',
      tags: ['checkout', 'coupon'],
      trailSegs: ['done', 'done', 'done', 'active'],
      runChip: { kind: 'ok', text: '驗證通過' },
      userPrompt:
        '請驗證已登入會員將商品加入購物車後，輸入折扣碼 WELCOME10 可以折抵 100 元，結帳總金額顯示為 NT$ 900。',
      userTime: '05:34:12',
      assistantTime: '05:38:04',
      assistantNote:
        '已依工作區已確認的購物車與結帳路由完成腳本更新，並於受管 Worker 通過真實驗證（run_01JGF9K2W8）。請核對下方差異與驗證報告，確認無誤後即可簽收發佈。',
      stations: [
        { title: '改稿與自試', desc: '更新折扣碼套用與金額斷言', state: 'done', time: '05:35:09' },
        { title: '受管瀏覽器驗證', desc: 'run_01JGF9K2W8 · 1 passed (3.4s)', state: 'done', time: '05:36:41' },
        { title: '驗收摘要與標籤', desc: '已產出變更說明與 2 個標籤', state: 'done', time: '05:38:04' },
        { title: '人工確認發佈', desc: '等待 QA 核對證據後簽收', state: 'active', time: '待確認' },
      ],
      diffStats: { add: 14, del: 3 },
      diffLines: [
        { num: 16, sign: ' ', type: '', text: "await page.goto('/cart');" },
        { num: 17, sign: ' ', type: '', text: "await page.getByLabel('折扣碼').fill('WELCOME10');" },
        { num: 18, sign: '-', type: 'del', text: "await page.click('.apply-btn');" },
        { num: 18, sign: '+', type: 'add', text: "await page.getByRole('button', { name: '套用' }).click();" },
        { num: 19, sign: '+', type: 'add', text: "await expect(page.getByTestId('discount')).toHaveText('-NT$ 100');" },
        { num: 20, sign: '+', type: 'add', text: "await expect(page.getByTestId('total')).toHaveText('NT$ 900');" },
      ],
      validation: {
        statusKind: 'success',
        statusText: 'succeeded',
        runId: 'run_01JGF9K2W8',
        duration: '3.4s',
        summary: '3 個斷言全數通過 · HTML 報告已保存 · 無 console 錯誤',
        error: null,
      },
      script: `import { test, expect } from '@playwright/test';

test('會員結帳與折扣碼驗證', async ({ page }) => {
  await page.goto('/cart');
  await page.getByLabel('折扣碼').fill('WELCOME10');
  await page.getByRole('button', { name: '套用' }).click();
  await expect(page.getByTestId('discount')).toHaveText('-NT$ 100');
  await expect(page.getByTestId('total')).toHaveText('NT$ 900');
});`,
      liveInfo: {
        channel: 'WebRTC（JPEG 備援就緒）',
        url: 'https://shop.example.internal/cart',
        note: '最後驗證畫面快照：已顯示折扣 -NT$ 100 與總計 NT$ 900。',
      },
      overview: {
        desc: '驗證登入會員於購物車輸入有效折扣碼 WELCOME10 後，折扣與應付總額計算正確。',
        runs: [
          { id: 'run_01JGF9K2W8', kind: '驗證 Run', status: 'success', label: '通過', time: '2026/12/29 05:36', duration: '3.4s' },
          { id: 'run_01JGF8X0P1', kind: '驗證 Run', status: 'danger', label: '失敗', time: '2026/12/29 05:31', duration: '4.1s' },
        ],
      },
      extraTurns: [],
    },
    {
      id: 'fixture-ok',
      name: '固定頁面：成功範例',
      stateText: '已發佈 v2 · 正式執行通過',
      statusKind: 'success',
      statusLabel: '已發佈 v2',
      filterFlags: { running: false, failed: false, unread: false },
      unread: false,
      published: true,
      version: 'v2',
      rev: 2,
      time: '12/28 19:12',
      tags: ['smoke', 'local-fixture'],
      trailSegs: ['done', 'done', 'done', 'done'],
      runChip: { kind: 'ok', text: '已發佈 v2' },
      userPrompt: '建立本機 HTML 固定頁面的基礎煙霧測試，確認標題與確認按鈕狀態正常。',
      userTime: '19:08:20',
      assistantTime: '19:11:45',
      assistantNote:
        '此案例已完成發佈（v2）。正式版本採不可變快照保存，遠端 Worker 可於模型離線時直接重跑並保存 Playwright HTML 報告。',
      stations: [
        { title: '改稿與自試', desc: '使用 page.setContent 載入本機 HTML', state: 'done', time: '19:09:10' },
        { title: '受管瀏覽器驗證', desc: 'run_01JGD4A9M2 · 1 passed (1.1s)', state: 'done', time: '19:10:02' },
        { title: '驗收摘要與標籤', desc: '已產出說明與 smoke 標籤', state: 'done', time: '19:11:45' },
        { title: '人工確認發佈', desc: 'QA User 已簽收發佈 v2', state: 'done', time: '19:12:08' },
      ],
      diffStats: { add: 8, del: 0 },
      diffLines: [
        { num: 4, sign: '+', type: 'add', text: "await page.setContent('<h1>Whippet Ready</h1><button>確認</button>');" },
        { num: 5, sign: '+', type: 'add', text: "await expect(page.getByRole('heading')).toHaveText('Whippet Ready');" },
        { num: 6, sign: '+', type: 'add', text: "await expect(page.getByRole('button', { name: '確認' })).toBeEnabled();" },
      ],
      validation: {
        statusKind: 'success',
        statusText: 'succeeded',
        runId: 'run_01JGD4A9M2',
        duration: '1.1s',
        summary: '2 個斷言全數通過 · 離線 Worker 獨立驗證完成',
        error: null,
      },
      script: `import { test, expect } from '@playwright/test';

test('固定頁面：成功範例', async ({ page }) => {
  await page.setContent('<h1>Whippet Ready</h1><button>確認</button>');
  await expect(page.getByRole('heading')).toHaveText('Whippet Ready');
  await expect(page.getByRole('button', { name: '確認' })).toBeEnabled();
});`,
      liveInfo: {
        channel: 'WebRTC（已結束）',
        url: 'about:blank (local fixture)',
        note: '最近一次正式執行於 2026/12/28 19:12:08 通過。',
      },
      overview: {
        desc: '隨本機 Compose 種子載入的固定頁面成功範例，用於確認 Worker 與報告保存鏈路正常。',
        runs: [
          { id: 'run_01JGD5B1K0', kind: '正式執行 v2', status: 'success', label: '通過', time: '2026/12/28 19:12', duration: '1.1s' },
          { id: 'run_01JGD4A9M2', kind: '驗證 Run', status: 'success', label: '通過', time: '2026/12/28 19:10', duration: '1.1s' },
        ],
      },
      extraTurns: [],
    },
    {
      id: 'fixture-fail',
      name: '固定頁面：斷言失敗範例',
      stateText: '正式執行未通過 · 保留 trace',
      statusKind: 'danger',
      statusLabel: '未通過 · 保留證據',
      filterFlags: { running: false, failed: true, unread: false },
      unread: false,
      published: true,
      version: 'v1',
      rev: 1,
      time: '12/28 18:45',
      tags: ['negative-check', 'local-fixture'],
      trailSegs: ['done', 'done', 'failed', ''],
      runChip: { kind: 'warm', text: '正式執行未通過' },
      userPrompt: '保留一筆刻意觸發斷言失敗的範例，用來驗證失敗狀態、錯誤訊息、trace 與截圖保存是否完整。',
      userTime: '18:41:05',
      assistantTime: '18:45:19',
      assistantNote:
        '此範例刻意預期不同文字以觸發 failed。Whippet 遵守「不得改預期換取通過」規則，原樣回報斷言差異並保留 trace 與失敗截圖供人工判讀。',
      stations: [
        { title: '改稿與自試', desc: '載入本機固定頁面範例', state: 'done', time: '18:42:00' },
        { title: '受管瀏覽器驗證', desc: '確認斷言差異可重現', state: 'done', time: '18:43:14' },
        { title: '正式執行結果', desc: 'run_01JGC9F4R7 · failed (trace 已保存)', state: 'failed', time: '18:45:19' },
        { title: '等待人工決定', desc: '可檢視報告或建立新草稿修復', state: '', time: '—' },
      ],
      diffStats: { add: 5, del: 0 },
      diffLines: [
        { num: 4, sign: '+', type: 'add', text: "await page.setContent('<p data-testid=\"status\">維護中</p>');" },
        { num: 5, sign: '+', type: 'add', text: "await expect(page.getByTestId('status')).toHaveText('正常服務');" },
      ],
      validation: {
        statusKind: 'danger',
        statusText: 'failed',
        runId: 'run_01JGC9F4R7',
        duration: '5.2s',
        summary: '斷言不符 · 已保留 trace.zip 與 failure.png',
        error: 'Expected string: "正常服務"\nReceived string: "維護中"',
      },
      script: `import { test, expect } from '@playwright/test';

test('固定頁面：斷言失敗範例', async ({ page }) => {
  await page.setContent('<p data-testid="status">維護中</p>');
  await expect(page.getByTestId('status')).toHaveText('正常服務');
});`,
      liveInfo: {
        channel: '失敗截圖與 Trace 已封存',
        url: 'about:blank (local fixture)',
        note: '斷言超時後已自動擷取失敗瞬間截圖與 Playwright trace。',
      },
      overview: {
        desc: '刻意產生 failed 狀態的範例案例，用來驗證錯誤回報、trace 與截圖封存流程。',
        runs: [
          { id: 'run_01JGC9F4R7', kind: '正式執行 v1', status: 'danger', label: '失敗', time: '2026/12/28 18:45', duration: '5.2s' },
        ],
      },
      extraTurns: [],
    },
  ];
}

function escapeHtml(text) {
  return String(text)
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

function showNotice(title, body) {
  const host = document.getElementById('background-notices');
  if (!host) return;
  const notice = document.createElement('div');
  notice.className = 'background-notice';
  notice.innerHTML = `
    <svg class="icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="m4.5 10.5 3.5 3.5 7.5-8" />
    </svg>
    <div>
      <strong>${escapeHtml(title)}</strong>
      <p>${escapeHtml(body)}</p>
    </div>
  `;
  host.appendChild(notice);
  setTimeout(() => {
    notice.remove();
  }, 3600);
}

function initWorkbench() {
  const shell = document.getElementById('demo-shell');
  const testListEl = document.getElementById('demo-test-list');
  const railEmptyEl = document.getElementById('demo-rail-empty');
  const railActivityEl = document.getElementById('demo-rail-activity');
  const searchInput = document.getElementById('demo-search');
  const filterBtns = [...document.querySelectorAll('.rail-states button')];
  const railToggleBtn = document.getElementById('demo-rail-toggle');
  const drawerTriggerBtn = document.getElementById('demo-drawer-trigger');
  const railCloseBtn = document.getElementById('demo-rail-close');
  const railBackdrop = document.getElementById('demo-rail-backdrop');
  const resetBtn = document.getElementById('demo-reset-btn');

  const caseTitleEl = document.getElementById('demo-case-title');
  const caseBadgesEl = document.getElementById('demo-case-badges');
  const urlChipEl = document.getElementById('demo-url-chip');
  const headerActionBtn = document.getElementById('demo-header-action');
  const runChipEl = document.getElementById('demo-run-chip');
  const revLabelEl = document.getElementById('demo-rev-label');
  const modeDotEl = document.getElementById('demo-mode-dot');
  const turnsEl = document.getElementById('demo-turns');
  const chatScrollEl = document.getElementById('demo-chat-scroll');

  const publishContentEl = document.getElementById('demo-publish-content');
  const scriptContentEl = document.getElementById('demo-script-content');
  const liveContentEl = document.getElementById('demo-live-content');
  const overviewContentEl = document.getElementById('demo-overview-content');

  const composerForm = document.getElementById('demo-composer-form');
  const composerInput = document.getElementById('demo-composer-input');

  if (!shell || !testListEl || !turnsEl) return;

  let cases = createInitialCases();
  let selectedId = 'checkout';
  let activeFilter = 'all';
  let searchQuery = '';
  let activeMode = 'edit';
  let activeSideTab = 'publish';
  let publishConfirmed = false;

  const getCurrentCase = () => cases.find((c) => c.id === selectedId) || cases[0];

  function closeMobileRail() {
    shell.classList.remove('rail-open');
    if (railBackdrop) railBackdrop.hidden = true;
  }

  function openMobileRail() {
    shell.classList.add('rail-open');
    if (railBackdrop) railBackdrop.hidden = false;
  }

  function renderRail() {
    const q = searchQuery.trim().toLowerCase();
    const filtered = cases.filter((c) => {
      if (activeFilter === 'running' && !c.filterFlags.running) return false;
      if (activeFilter === 'failed' && !c.filterFlags.failed) return false;
      if (activeFilter === 'unread' && !c.unread) return false;
      if (q && !c.name.toLowerCase().includes(q) && !c.tags.some((t) => t.toLowerCase().includes(q))) {
        return false;
      }
      return true;
    });

    testListEl.innerHTML = filtered
      .map((c) => {
        const isSelected = c.id === selectedId;
        const segs = c.trailSegs
          .map((s) => `<span class="seg${s ? ` ${s}` : ''}"></span>`)
          .join('');
        const bell = c.unread
          ? `<span class="case-result-bell" title="有未讀結果" aria-label="有未讀結果">
               <svg class="icon" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 14V9a5 5 0 0 1 10 0v5l1.5 1.5h-13zM8.5 17.5h3" /></svg>
             </span>`
          : '';
        return `
          <li>
            <button type="button" class="test-item${isSelected ? ' selected' : ''}" data-case-id="${c.id}"${isSelected ? ' aria-current="true"' : ''}>
              <span class="test-name">
                <span>${escapeHtml(c.name)}</span>
                ${bell}
              </span>
              <span class="test-state${c.filterFlags.failed ? ' bad' : ''}">${escapeHtml(c.stateText)}</span>
              <span class="test-meta">
                <span class="mini-trail" aria-hidden="true">${segs}</span>
                <time>${escapeHtml(c.time)}</time>
              </span>
            </button>
          </li>
        `;
      })
      .join('');

    if (railEmptyEl) railEmptyEl.hidden = filtered.length > 0;

    const unreadCount = cases.filter((c) => c.unread).length;
    if (railActivityEl) {
      railActivityEl.innerHTML = unreadCount
        ? `<span class="rail-new-results">${unreadCount} 筆待簽收結果</span>`
        : `<span class="muted" style="color: var(--rail-muted)">所有案例皆已檢視</span>`;
    }
  }

  function renderMain() {
    const c = getCurrentCase();
    caseTitleEl.textContent = c.name;
    urlChipEl.textContent = `?workspace=shop&test=${c.id}`;
    revLabelEl.textContent = c.version ? `${c.version} · rev ${c.rev}` : `rev ${c.rev}`;
    runChipEl.className = `chip ${c.runChip.kind}`;
    runChipEl.textContent = c.runChip.text;

    caseBadgesEl.innerHTML = [
      `<span class="status-badge ${c.statusKind}"><span class="status-dot"></span>${escapeHtml(c.statusLabel)}</span>`,
      ...c.tags.map((t) => `<span class="chip tag-chip">${escapeHtml(t)}</span>`),
    ].join('');

    modeDotEl.className = `tab-dot ${c.filterFlags.failed ? 'bad' : c.published ? 'ok' : 'warm'}`;

    if (!c.published) {
      headerActionBtn.textContent = '前往簽收發佈';
    } else {
      headerActionBtn.textContent = `執行正式版本 ${c.version}`;
    }

    // Render chat turns + triplicate slips
    const stationsHtml = c.stations
      .map(
        (st, idx) => `
          <li class="station ${st.state}">
            <span class="node" aria-hidden="true">${st.state === 'done' ? '✓' : st.state === 'failed' ? '!' : idx + 1}</span>
            <div class="station-main">
              <strong>${escapeHtml(st.title)}</strong>
              <small>${escapeHtml(st.desc)}</small>
            </div>
            <span class="station-time">${escapeHtml(st.time)}</span>
          </li>
        `,
      )
      .join('');

    const diffHtml = c.diffLines
      .map(
        (line) =>
          `<span class="diff-line${line.type ? ` ${line.type}` : ''}"><i>${line.num}</i><b>${escapeHtml(line.sign)}</b>${escapeHtml(line.text)}</span>`,
      )
      .join('');

    const extraHtml = c.extraTurns
      .map((turn) => {
        if (turn.role === 'user') {
          return `
            <li class="turn user">
              <div class="bubble">${escapeHtml(turn.text)}</div>
              <time class="turn-time">${escapeHtml(turn.time)}</time>
            </li>
          `;
        }
        return `
          <li class="turn assistant">
            <img src="./assets/brand/mark.svg" alt="" width="30" height="30" class="avatar" />
            <div class="turn-body">
              <div class="turn-name"><strong>Whippet AI</strong><time>${escapeHtml(turn.time)}</time></div>
              <p class="message-content">${escapeHtml(turn.text)}</p>
            </div>
          </li>
        `;
      })
      .join('');

    const trailStatusClass = c.filterFlags.failed ? 'failed' : c.published ? 'waiting' : 'running';
    const trailStatusText = c.filterFlags.failed ? '正式執行失敗' : c.published ? '已完成發佈' : '待人工簽收';

    turnsEl.innerHTML = `
      <li class="turn user">
        <div class="bubble">${escapeHtml(c.userPrompt)}</div>
        <time class="turn-time">${escapeHtml(c.userTime)}</time>
      </li>
      <li class="turn assistant">
        <img src="./assets/brand/mark.svg" alt="" width="30" height="30" class="avatar" />
        <div class="turn-body">
          <div class="turn-name">
            <strong>Whippet AI</strong>
            <time>${escapeHtml(c.assistantTime)}</time>
          </div>
          <p class="message-content">${escapeHtml(c.assistantNote)}</p>

          <!-- 黃色追蹤單 -->
          <section class="artifact trail-card" aria-label="進度追蹤單">
            <div class="artifact-head">
              <strong>進度追蹤單</strong>
              <span class="trail-pill ${trailStatusClass}">${trailStatusText}</span>
            </div>
            <ol class="trail-stations">${stationsHtml}</ol>
          </section>

          <!-- 藍色腳本變更單 -->
          <section class="artifact script-change" aria-label="腳本變更單">
            <div class="artifact-head">
              <strong>腳本變更</strong>
              <span class="artifact-meta">
                <span class="add">+${c.diffStats.add}</span>
                <span class="del">−${c.diffStats.del}</span>
              </span>
            </div>
            <pre class="diff">${diffHtml}</pre>
          </section>

          <!-- 粉色驗證單 -->
          <section class="artifact validation" aria-label="驗證結果單">
            <div class="artifact-head">
              <strong>驗證結果</strong>
              <span class="status-badge ${c.validation.statusKind}">
                <span class="status-dot"></span>${escapeHtml(c.validation.statusText)}
              </span>
            </div>
            <div class="artifact-body">
              <div class="muted mono">${escapeHtml(c.validation.runId)} · ${escapeHtml(c.validation.duration)}</div>
              <div>${escapeHtml(c.validation.summary)}</div>
              ${
                c.validation.error
                  ? `<pre class="code-view" style="color: var(--bad); background: var(--bad-bg); border-color: #f2c4c0;">${escapeHtml(c.validation.error)}</pre>`
                  : ''
              }
            </div>
          </section>
        </div>
      </li>
      ${extraHtml}
    `;

    // Render Inspector: Publish panel
    if (!c.published) {
      publishContentEl.innerHTML = `
        <div class="publish-panel">
          <strong>發佈資格核對（rev ${c.rev}）</strong>
          <ul class="conditions">
            <li class="ok"><span class="node">✓</span>最新修訂驗證 Run 成功（${escapeHtml(c.validation.runId)}）</li>
            <li class="ok"><span class="node">✓</span>腳本雜湊、網站範圍與逾時設定相符</li>
            <li class="ok"><span class="node">✓</span>Playwright HTML 報告已保存可讀</li>
            <li class="ok"><span class="node">✓</span>AI 驗收摘要與本次驗證一致</li>
            <li class="${publishConfirmed ? 'ok' : ''}"><span class="node">${publishConfirmed ? '✓' : '5'}</span>QA 人工核對並明確確認</li>
          </ul>
          <label class="checkbox-label">
            <input type="checkbox" id="demo-publish-check" ${publishConfirmed ? 'checked' : ''} />
            <span>我已檢視驗證報告與驗收摘要，確認發佈為不可變版本 v1。</span>
          </label>
          <button type="button" class="button primary" id="demo-publish-submit" ${publishConfirmed ? '' : 'disabled'}>
            確認發佈 v1
          </button>
        </div>
      `;

      const check = document.getElementById('demo-publish-check');
      const submit = document.getElementById('demo-publish-submit');
      check?.addEventListener('change', () => {
        publishConfirmed = check.checked;
        renderMain();
      });
      submit?.addEventListener('click', () => {
        c.published = true;
        c.version = 'v1';
        c.unread = false;
        c.statusKind = 'success';
        c.statusLabel = '已發佈 v1';
        c.stateText = '已發佈 v1 · QA User 已簽收';
        c.runChip = { kind: 'ok', text: '已發佈 v1' };
        c.trailSegs = ['done', 'done', 'done', 'done'];
        c.stations[3] = {
          title: '人工確認發佈',
          desc: 'QA User 已簽收發佈不可變版本 v1',
          state: 'done',
          time: '05:42:18',
        };
        c.overview.runs.unshift({
          id: 'run_01JGF9P7Q3',
          kind: '發佈快照 v1',
          status: 'success',
          label: '已簽收',
          time: '2026/12/29 05:42',
          duration: '—',
        });
        publishConfirmed = false;
        renderRail();
        renderMain();
        showNotice('已完成簽收發佈', `「${c.name}」已發佈為不可變版本 v1，可由遠端 Worker 獨立執行。`);
      });
    } else {
      publishContentEl.innerHTML = `
        <div class="publish-panel">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
            <strong>目前正式版本 ${escapeHtml(c.version)}</strong>
            <span class="status-badge ${c.statusKind}"><span class="status-dot"></span>${escapeHtml(c.statusLabel)}</span>
          </div>
          <p class="muted">已發佈版本為不可變快照，遠端 Worker 可於無模型連線狀態下直接執行並產出報告。</p>
          <dl class="meta-list">
            <div><dt>最新驗證 Run</dt><dd class="mono">${escapeHtml(c.validation.runId)}</dd></div>
            <div><dt>執行耗時</dt><dd class="mono">${escapeHtml(c.validation.duration)}</dd></div>
            <div><dt>簽收人</dt><dd>QA User (qa)</dd></div>
          </dl>
        </div>
      `;
    }

    // Render Inspector: Script panel
    scriptContentEl.innerHTML = `
      <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
        <strong>Playwright Spec</strong>
        <span class="chip neutral mono">rev ${c.rev}</span>
      </div>
      <pre class="code-view">${escapeHtml(c.script)}</pre>
      <details>
        <summary style="color:var(--blue);font-weight:600;font-size:0.8rem;cursor:pointer;">工程師進階入口：手動修改腳本</summary>
        <p class="muted" style="margin-top:8px;">手動編輯預設收合，避免干擾 QA 對話主流程；任何手動修改都會使舊驗證失效並要求重跑驗證。</p>
      </details>
    `;

    // Render Inspector: Live view panel
    liveContentEl.innerHTML = `
      <div class="live-media" aria-label="唯讀即時監看預覽">
        <div class="live-screen-bar">
          <span class="mono">${escapeHtml(c.liveInfo.url)}</span>
          <span class="chip ok">唯讀</span>
        </div>
        <div class="live-screen-body">
          <strong>${escapeHtml(c.liveInfo.channel)}</strong>
          <span>${escapeHtml(c.liveInfo.note)}</span>
        </div>
      </div>
      <dl class="meta-list">
        <div><dt>Run ID</dt><dd class="mono">${escapeHtml(c.validation.runId)}</dd></div>
        <div><dt>執行節點</dt><dd class="mono">manager-local · worker</dd></div>
        <div><dt>監看權限</dt><dd>唯讀（不可遠端操作）</dd></div>
      </dl>
    `;

    // Render Overview Mode
    const runRows = c.overview.runs
      .map(
        (r) => `
          <tr>
            <td><strong>${escapeHtml(r.kind)}</strong><br><span class="muted mono">${escapeHtml(r.id)}</span></td>
            <td><span class="status-badge ${r.status}"><span class="status-dot"></span>${escapeHtml(r.label)}</span></td>
            <td class="mono">${escapeHtml(r.time)}</td>
            <td class="mono">${escapeHtml(r.duration)}</td>
          </tr>
        `,
      )
      .join('');

    overviewContentEl.innerHTML = `
      <div class="overview-stack">
        <section class="overview-card">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;">
            <h4>測試說明與驗收摘要</h4>
            <span class="chip neutral mono">${c.version ? `正式版本 ${escapeHtml(c.version)}` : `草稿 rev ${c.rev}`}</span>
          </div>
          <p class="muted" style="font-size:0.88rem;color:var(--ink);">${escapeHtml(c.overview.desc)}</p>
        </section>

        <section class="overview-card" style="padding:0;overflow:hidden;">
          <div class="panel-box-head">
            <h4>執行歷史紀錄</h4>
            <span class="muted">Server 保存之真實 Run</span>
          </div>
          <div class="table-scroll">
            <table class="spec-table">
              <thead>
                <tr>
                  <th scope="col">類型 / Run ID</th>
                  <th scope="col">狀態</th>
                  <th scope="col">時間</th>
                  <th scope="col">耗時</th>
                </tr>
              </thead>
              <tbody>${runRows}</tbody>
            </table>
          </div>
        </section>
      </div>

      <div class="overview-stack">
        <section class="overview-card">
          <h4>標籤</h4>
          <div class="test-chips">
            ${c.tags.map((t) => `<span class="chip tag-chip">${escapeHtml(t)}</span>`).join('')}
          </div>
        </section>
        <section class="overview-card">
          <h4>版本與安全邊界</h4>
          <dl class="meta-list">
            <div><dt>允許來源</dt><dd class="mono">shop.example.internal</dd></div>
            <div><dt>機密欄位</dt><dd>已隔離（不進模型）</dd></div>
            <div><dt>離線重跑</dt><dd>${c.published ? '可用' : '發佈後啟用'}</dd></div>
          </dl>
        </section>
      </div>
    `;
  }

  function setMode(mode) {
    activeMode = mode;
    const modeTabs = [...document.querySelectorAll('.mode-tabs [role="tab"]')];
    modeTabs.forEach((tab) => {
      const selected = tab.dataset.mode === mode;
      tab.setAttribute('aria-selected', String(selected));
      tab.toggleAttribute('focusgroupstart', selected);
    });
    const editPanel = document.getElementById('mode-panel-edit');
    const overviewPanel = document.getElementById('mode-panel-overview');
    if (editPanel && overviewPanel) {
      if (mode === 'edit') {
        editPanel.hidden = false;
        overviewPanel.hidden = 'until-found';
      } else {
        editPanel.hidden = 'until-found';
        overviewPanel.hidden = false;
      }
    }
  }

  function setSideTab(tabName) {
    activeSideTab = tabName;
    const sideTabs = [...document.querySelectorAll('.side-tabs [role="tab"]')];
    sideTabs.forEach((tab) => {
      const selected = tab.dataset.sideTab === tabName;
      tab.setAttribute('aria-selected', String(selected));
      tab.toggleAttribute('focusgroupstart', selected);
    });
    ['publish', 'script', 'live'].forEach((name) => {
      const panel = document.getElementById(`side-panel-${name}`);
      if (!panel) return;
      panel.hidden = name === tabName ? false : 'until-found';
    });
  }

  // Event bindings
  testListEl.addEventListener('click', (event) => {
    const btn = event.target.closest('.test-item');
    if (!btn) return;
    selectedId = btn.dataset.caseId;
    publishConfirmed = false;
    renderRail();
    renderMain();
    closeMobileRail();
  });

  filterBtns.forEach((btn) => {
    btn.addEventListener('click', () => {
      activeFilter = btn.dataset.filter;
      filterBtns.forEach((b) => b.setAttribute('aria-pressed', String(b === btn)));
      renderRail();
    });
  });

  searchInput?.addEventListener('input', () => {
    searchQuery = searchInput.value;
    renderRail();
  });

  // ⌘K / Ctrl+K focuses workbench search (same shortcut as Whippet)
  document.addEventListener('keydown', (event) => {
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
      event.preventDefault();
      if (window.innerWidth <= 960) {
        openMobileRail();
      } else {
        shell.dataset.rail = 'expanded';
        railToggleBtn?.setAttribute('aria-expanded', 'true');
      }
      searchInput?.focus();
    }
    if (event.key === 'Escape' && shell.classList.contains('rail-open')) {
      closeMobileRail();
      drawerTriggerBtn?.focus();
    }
  });

  railToggleBtn?.addEventListener('click', () => {
    const collapsed = shell.dataset.rail === 'collapsed';
    shell.dataset.rail = collapsed ? 'expanded' : 'collapsed';
    railToggleBtn.setAttribute('aria-expanded', String(collapsed));
  });

  drawerTriggerBtn?.addEventListener('click', openMobileRail);
  railCloseBtn?.addEventListener('click', closeMobileRail);
  railBackdrop?.addEventListener('click', closeMobileRail);

  resetBtn?.addEventListener('click', () => {
    cases = createInitialCases();
    selectedId = 'checkout';
    activeFilter = 'all';
    searchQuery = '';
    publishConfirmed = false;
    if (searchInput) searchInput.value = '';
    filterBtns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.filter === 'all')));
    setMode('edit');
    setSideTab('publish');
    renderRail();
    renderMain();
    showNotice('已重設展示狀態', '工作台已還原為初始範例，可重新體驗簽收發佈流程。');
  });

  // Tablist clicks & keyboard arrows (fallback when focusgroup isn't native)
  function wireTablist(selector, onSelect, attrName) {
    const tabs = [...document.querySelectorAll(selector)];
    tabs.forEach((tab, index) => {
      tab.addEventListener('click', () => onSelect(tab.dataset[attrName]));
      tab.addEventListener('keydown', (event) => {
        if (event.key !== 'ArrowRight' && event.key !== 'ArrowLeft') return;
        event.preventDefault();
        const next = tabs[(index + (event.key === 'ArrowRight' ? 1 : -1) + tabs.length) % tabs.length];
        next.focus();
        onSelect(next.dataset[attrName]);
      });
    });
  }

  wireTablist('.mode-tabs [role="tab"]', setMode, 'mode');
  wireTablist('.side-tabs [role="tab"]', setSideTab, 'sideTab');

  // Sync hidden="until-found" find-in-page matches
  document.getElementById('mode-panel-overview')?.addEventListener('beforematch', () => setMode('overview'));
  document.getElementById('mode-panel-edit')?.addEventListener('beforematch', () => setMode('edit'));
  document.getElementById('side-panel-script')?.addEventListener('beforematch', () => setSideTab('script'));
  document.getElementById('side-panel-live')?.addEventListener('beforematch', () => setSideTab('live'));

  headerActionBtn?.addEventListener('click', () => {
    const c = getCurrentCase();
    if (!c.published) {
      setMode('edit');
      setSideTab('publish');
      document.getElementById('demo-publish-check')?.focus();
    } else {
      showNotice(`已排程正式執行 ${c.version}`, `遠端 Worker 正在隔離執行「${c.name}」（示範模式）。`);
    }
  });

  // Starter prompt buttons
  document.querySelectorAll('.demo-starter-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      if (!composerInput) return;
      composerInput.value = btn.dataset.prompt || '';
      composerInput.focus();
    });
  });

  // Demo composer submission
  function submitComposer() {
    const text = composerInput?.value.trim();
    if (!text) return;
    const c = getCurrentCase();
    const now = new Date();
    const ts = `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}:${String(now.getSeconds()).padStart(2, '0')}`;
    c.extraTurns.push({ role: 'user', text, time: ts });
    c.extraTurns.push({
      role: 'assistant',
      text: `已收到需求：「${text}」。在實際部署的 Whippet 中，Server 會先檢核此訊息是否與測試有關，再由工作區指派的 Agent 產生新修訂草稿並送交 Worker 執行真實驗證（舊驗證會自動標記失效）。`,
      time: ts,
    });
    composerInput.value = '';
    setMode('edit');
    renderMain();
    chatScrollEl?.scrollTo({ top: chatScrollEl.scrollHeight, behavior: 'smooth' });
  }

  composerForm?.addEventListener('submit', (event) => {
    event.preventDefault();
    submitComposer();
  });

  composerInput?.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
      event.preventDefault();
      submitComposer();
    }
  });

  renderRail();
  renderMain();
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
      const original = btn.textContent;
      try {
        await navigator.clipboard.writeText(target.textContent.trim());
        btn.textContent = '已複製';
        if (statusEl) statusEl.textContent = '已複製啟動指令到剪貼簿';
      } catch {
        btn.textContent = '請手動選取複製';
      }
      setTimeout(() => {
        btn.textContent = original;
      }, 2000);
    });
  });
}

initNavbar();
initWorkbench();
initCopyButtons();
