// Whippet Official Site — Bilingual (EN default / zh-TW), Zero-CDN Navigation & Interactive Workbench

const LOCALE_KEY = 'whippet.site.locale';

const I18N = {
  en: {
    'meta.title': 'Whippet · Self-Hosted Conversational Playwright Workbench',
    'meta.description':
      'Whippet is a self-hosted conversational Playwright testing workbench. Describe user flows in plain language, track progress across three-part slips, and sign off on real browser run evidence.',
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
    'hero.badge1': 'Self-Hosted',
    'hero.badge2': 'Playwright Testing Workbench',
    'hero.badge3': 'Design v1.2',
    'hero.title': 'Turn plain-language QA goals into verified, immutable Playwright tests',
    'hero.lead':
      'Whippet is a self-hosted test workbench where QA teams describe user flows in natural language, watch work progress through Draft → Verify → Summary → Publish, and sign off only after inspecting real browser run reports. Published versions run offline on remote workers without relying on AI models.',
    'hero.ctaDemo': 'Launch Live Demo',
    'hero.ctaPreview': 'Try UI Preview',
    'hero.ctaQuickstart': 'Quick Start',
    'hero.factsAria': 'Core highlights',
    'hero.f1Label': 'Primary Flow',
    'hero.f1Value': 'Single conversation timeline',
    'hero.f2Label': 'Proof Basis',
    'hero.f2Value': 'Revision-bound real browser runs',
    'hero.f3Label': 'Release Gate',
    'hero.f3Value': 'Human sign-off in one transaction',
    'hero.f4Label': 'Production Runs',
    'hero.f4Value': 'Offline remote worker execution',
    'hero.artAlt': 'Whippet brand illustration: whippet hound and verified browser test checklist',
    'hero.artBadge': 'Real Run Evidence',
    'hero.artCaption':
      'Like tracking a parcel with a triplicate waybill: every edit, browser verification, and report stays linked to its exact revision.',
    'cv.kicker': 'Core Value',
    'cv.title': 'Why end-to-end testing stalls—and how Whippet keeps teams shipping',
    'cv.desc':
      'QA teams know the product best, yet automated browser testing often slows down between fragile scripts, unverified AI suggestions, and security trade-offs.',
    'cv.painTitle': "Today's Pain Points",
    'cv.painBadge': 'What Breaks Teams',
    'cv.p1Title': 'QA blocked on script maintenance',
    'cv.p1Desc':
      'A small button text or layout tweak breaks selectors, forcing QA to file tickets and wait for engineers instead of validating releases.',
    'cv.p2Title': 'AI assistants that guess or weaken assertions',
    'cv.p2Desc':
      'Generic AI chat tools can rewrite expectations to make a failing test look green, or claim success without saving a real browser run.',
    'cv.p3Title': 'Credential leaks & fragile AI dependencies',
    'cv.p3Desc':
      'Pasting test passwords into prompts risks leaks, while suites coupled directly to an LLM stall whenever model endpoints are slow or offline.',
    'cv.solTitle': 'The Whippet Solution',
    'cv.solBadge': 'Evidence-Backed',
    'cv.s1Title': 'Conversational authoring in one calm timeline',
    'cv.s1Desc':
      'QA describes scenarios in plain language while Whippet organizes progress, script diffs, and browser runs right inside the conversation—with background execution that never interrupts navigation.',
    'cv.s2Title': 'Server-verified proof & explicit human sign-off',
    'cv.s2Desc':
      'A "passed" badge always links to a real Playwright run and HTML report bound to that exact draft revision. Any edit invalidates stale results, and only a human reviewer can publish.',
    'cv.s3Title': 'Vault-isolated logins & offline remote workers',
    'cv.s3Desc':
      'Test credentials stay inside dedicated vault fields and never enter prompts or logs. Once published, immutable snapshots run independently on remote workers with zero AI dependency.',
    'wb.kicker': 'UI / UX Preview',
    'wb.title': 'Explore the Whippet workbench',
    'wb.desc':
      "This interactive preview uses Whippet's exact design tokens: deep indigo rail, three-part color-coded slips, and inspector drawer. Switch cases, filter unread items, submit a prompt, or sign off to publish below—or open the full multi-role Live Demo.",
    'wb.legendAria': 'Triplicate slip color legend',
    'wb.legYellow': 'Progress',
    'wb.legBlue': 'Script Diff',
    'wb.legPink': 'Validation',
    'wb.openDemo': 'Open Full Live Demo',
    'wb.railAria': 'Test cases sidebar',
    'wb.railHomeAria': 'Whippet Workspace Home',
    'wb.railCloseAria': 'Close sidebar',
    'wb.searchPlaceholder': 'Search test cases',
    'wb.filterAria': 'Filter cases by status',
    'wb.filterAll': 'All',
    'wb.filterRunning': 'Running',
    'wb.filterFailed': 'Failed',
    'wb.filterUnread': 'Unread',
    'wb.listAria': 'Test cases list',
    'wb.empty': 'No matching test cases.',
    'wb.reset': 'Reset Demo',
    'wb.toggleRailAria': 'Collapse or expand sidebar',
    'wb.openRailAria': 'Open test cases sidebar',
    'wb.workspaceName': 'Storefront QA Workspace',
    'wb.modeAria': 'Test view mode',
    'wb.tabEdit': 'Edit Test',
    'wb.tabOverview': 'Overview',
    'wb.goPublish': 'Review & Publish',
    'wb.chatTitle': 'Conversation Timeline',
    'wb.composerLabel': 'Describe the flow or adjustment to verify',
    'wb.composerPlaceholder': 'Describe a test requirement (e.g., verify invalid promo code shows an error)',
    'wb.sampleBtn': 'Sample: Invalid promo code',
    'wb.samplePrompt':
      'Also verify that entering an invalid promo code SAVE99 shows an "Invalid promo code" error and keeps the total unchanged.',
    'wb.composerHelp': 'Enter to send · Interactive preview',
    'wb.sendAria': 'Send test requirement',
    'wb.inspectorAria': 'Inspector panel',
    'wb.sideTabsAria': 'Inspector tabs',
    'wb.sidePublish': 'Verify & Publish',
    'wb.sideScript': 'Script',
    'wb.sideLive': 'Logs & Live',
    'wf.kicker': 'How Whippet Works',
    'wf.title': 'Parcel tracking × triplicate slips: every artifact in one thread',
    'wf.desc':
      'Instead of scattering code snippets and terminal logs across tools, Whippet organizes progress, script diffs, and run reports into three color-coded slips inside one calm workspace.',
    'wf.s1Title': 'Progress Tracking Slip',
    'wf.s1Badge': '4 Stations',
    'wf.s1Desc':
      'Every request advances through Draft → Verify → Summary → Publish. Work continues in the background as you switch cases, and a yellow unread bell brings you right back when ready.',
    'wf.st1': 'Draft & self-check',
    'wf.st2': 'Managed browser verification',
    'wf.st3': 'Acceptance summary & tags',
    'wf.st4': 'Human sign-off & publish',
    'wf.s2Title': 'Script Change Slip',
    'wf.s2Desc':
      'Collapsible line diffs make every change readable without opening an IDE. Engineers still have a manual script editor tucked neatly in the inspector when fine-tuning is needed.',
    'wf.s3Title': 'Validation & Sign-Off Slip',
    'wf.s3Badge': 'Real Run',
    'wf.s3Desc':
      '"Passed" is backed by a server-saved Playwright HTML report, trace, and screenshot. Modifying the script or workspace settings immediately invalidates stale runs.',
    'wf.m1Label': 'Validation Run',
    'wf.m2Label': 'Revision Binding',
    'wf.m2Value': 'rev 3 · sha256 verified',
    'wf.m3Label': 'Publish Gate',
    'wf.m3Value': 'Human confirmation only',
    'pr.kicker': 'Platform Guardrails',
    'pr.title': 'Six rules enforced across every authoring source',
    'pr.desc':
      'Whether tests are drafted by built-in models, MCP, external agents, or manual edits, the server enforces one consistent set of safety and evidence boundaries.',
    'pr.r1Title': 'People decide when to publish',
    'pr.r1Desc':
      'AI engines, MCP tools, and external agents cannot publish tests. Only an explicit human checkbox sign-off releases a version.',
    'pr.r2Title': 'Only real runs count as proof',
    'pr.r2Desc':
      'Model text or client claims never mark a test green. Every passing status links back to a server-stored run and Playwright report.',
    'pr.r3Title': 'Never weaken expectations',
    'pr.r3Desc':
      'Auto-repair may update locators or waits, never relax assertions. Changing a draft immediately clears prior validation approvals.',
    'pr.r4Title': 'Secrets stay out of prompts',
    'pr.r4Desc':
      'Test accounts use dedicated vault fields and trusted login tools—never appearing in chat history, scripts, logs, or model prompts.',
    'pr.r5Title': 'Read-only live browser view',
    'pr.r5Desc':
      'Watch live execution in real time via WebRTC (with JPEG fallback). Closing the viewer leaves background runs undisturbed.',
    'pr.r6Title': 'Independent offline execution',
    'pr.r6Desc':
      'Published versions are stored as immutable snapshots so remote workers keep running scheduled Playwright suites even when AI is offline.',
    'ar.kicker': 'Architecture & Authoring Sources',
    'ar.title': 'Decoupled control plane and flexible AI sources',
    'ar.desc':
      'Four focused services keep authoring and execution isolated, while workspaces can assign different agent sources for setup and QA drafting.',
    'ar.compTitle': 'Platform Components',
    'ar.compBadge': 'Self-Hosted Docker Compose',
    'ar.thModule': 'Module',
    'ar.thStack': 'Stack',
    'ar.thRole': 'Responsibility',
    'ar.m1Role': 'Conversational workbench, triplicate slips, version history, live viewer, and site admin',
    'ar.m2Role': 'RBAC, editing sessions, transactional publish gates, run state machine, and shared harness',
    'ar.m3Role': 'Managed task dispatch, container lifecycle orchestration, and lease reclamation',
    'ar.m4Role': 'Isolated test execution, HTML reports, traces, screenshots, and live frame streaming',
    'ar.srcTitle': 'Three AI Authoring Sources',
    'ar.srcBadge': 'Shared Harness',
    'ar.s1Title': 'Direct Models',
    'ar.s1Desc': 'Server-managed credentials running inside controlled workers—ideal for fast self-hosted setups.',
    'ar.s2Title': 'External Agent Claims',
    'ar.s2Desc':
      'Connect developer or CI agents to claim tasks under identical tool allowlists, budgets, and site scopes.',
    'ar.s3Title': 'Corgi Gateway (Optional)',
    'ar.s3Desc':
      'Maps each workspace to a governed subproject with enterprise gateway credentials and JWKS verification.',
    'qs.kicker': 'Quick Start',
    'qs.title': 'Try Whippet locally in three simple steps',
    'qs.desc':
      'Want to explore right now? Open the browser Live Demo with synthetic data—or spin up the local Docker Compose stack with seeded sample tests in a few commands.',
    'qs.cmdTitle': '1. Start the local sample stack',
    'qs.copyBtn': 'Copy command',
    'qs.copiedBtn': 'Copied',
    'qs.copyFailBtn': 'Select to copy',
    'qs.copyAria': 'Copied startup command to clipboard',
    'qs.stepsTitle': '2. Sign in & verify seeded cases',
    'qs.st1Title': 'Open the workbench',
    'qs.st1Desc':
      'Visit http://localhost:18080 (or open the zero-setup Live Demo) and pick QA User, Workspace Admin, Site Manager, or Super Admin.',
    'qs.st2Title': 'Run the seeded passing & failing fixtures',
    'qs.st2Desc':
      'Verify Playwright HTML reports, failure traces, and human sign-off publishing end-to-end.',
    'qs.linkDemo': 'Open Live Demo',
    'qs.linkDeploy': 'Deployment Guide',
    'qs.linkDesign': 'DESIGN.md',
    'footer.desc': 'Self-Hosted Conversational Playwright Workbench · See repository docs for details.',
    'footer.linksAria': 'Project links',
    'footer.spec': 'SPEC',
    'footer.design': 'DESIGN.md',
    'footer.product': 'Principles',
    'footer.deploy': 'Deploy',
  },
  'zh-TW': {
    'meta.title': 'Whippet · 自架 Playwright 對話式測試工作台',
    'meta.description':
      'Whippet 是自架的 Playwright 測試工作台。QA 用自然語言對話建立與修改測試，透過三聯單追蹤改稿、驗證、摘要與發佈，核對真實報告後親自簽收。',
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
    'hero.badge1': 'Self-Hosted',
    'hero.badge2': 'Playwright 測試工作台',
    'hero.badge3': 'Design v1.2',
    'hero.title': '對話產出的，是真實可驗證的測試資產',
    'hero.lead':
      'Whippet 是自架的 Playwright 測試工作台。不懂程式的 QA 用自然語言描述驗測情境，看著工作依「改稿 → 驗證 → 摘要 → 發佈」過站，核對 Server 保存的真實報告後親自簽收。已發佈的不可變版本由遠端 Worker 獨立執行，不依賴模型。',
    'hero.ctaDemo': '開啟線上展示',
    'hero.ctaPreview': '體驗介面預覽',
    'hero.ctaQuickstart': '本機快速開始',
    'hero.factsAria': '核心特性',
    'hero.f1Label': '主線互動',
    'hero.f1Value': '單一對話時間軸',
    'hero.f2Label': '驗證依據',
    'hero.f2Value': '綁定修訂的真實 Run',
    'hero.f3Label': '發佈把關',
    'hero.f3Value': 'Server 同交易人工簽收',
    'hero.f4Label': '正式執行',
    'hero.f4Value': 'Worker 離線獨立重跑',
    'hero.artAlt': 'Whippet 品牌插畫：靈緹犬與通過驗證的瀏覽器測試清單',
    'hero.artBadge': '真實 Run 證據',
    'hero.artCaption': '像追蹤一件有託運單的包裹：每一步改稿、驗證與報告都留存可追溯紀錄。',
    'cv.kicker': '核心價值',
    'cv.title': '為什麼端對端測試常卡關？Whippet 如何讓團隊穩定交付',
    'cv.desc':
      'QA 最了解使用者流程，但自動化測試常在脆弱的腳本維護、不可信的 AI 推測與帳號安全之間進退兩難。',
    'cv.painTitle': '目前的痛點',
    'cv.painBadge': '團隊卡關原因',
    'cv.p1Title': 'QA 被腳本維護拖慢進度',
    'cv.p1Desc': '按鈕文案或版面微調就讓定位失效，QA 只能開單等工程師修腳本，無法即時驗證版本。',
    'cv.p2Title': '一般 AI 可能猜測或改寫預期換取通過',
    'cv.p2Desc': '傳統對話工具可能放寬斷言讓測試看起來綠燈，或在沒有真實瀏覽器執行紀錄下宣稱完成。',
    'cv.p3Title': '帳密外洩風險與模型依賴',
    'cv.p3Desc': '將測試帳密貼進對話容易外洩；直接綁定 LLM 的測試在模型離線或超時時也會整批停擺。',
    'cv.solTitle': 'Whippet 的解法',
    'cv.solBadge': '真實證據把關',
    'cv.s1Title': '在單一安靜時間軸用對話完成驗測',
    'cv.s1Desc':
      'QA 用自然語言描述需求，Whippet 在對話中整理進度、腳本差異與驗證報告；AI 在背景執行，切換案例或頁面絕不中斷。',
    'cv.s2Title': 'Server 實證綁定與明確人工簽收',
    'cv.s2Desc':
      '「已通過」一定連結到該修訂版的真實 Playwright Run 與 HTML 報告；任何改動立即使舊驗證失效，且僅限人工核對簽收發佈。',
    'cv.s3Title': '保管庫隔離帳密與離線 Worker 重跑',
    'cv.s3Desc':
      '測試帳密收在專用欄位，絕不進入模型提示與日誌；發佈後成為不可變快照，模型離線時遠端 Worker 仍可獨立重跑。',
    'wb.kicker': 'UI / UX 介面預覽',
    'wb.title': '直接操作 Whippet 工作台',
    'wb.desc':
      '下方工作台沿用 Whippet 實際色票、深靛藍側欄、三聯複寫單與檢視面板。試著切換案例、篩選未讀、補充需求或於右側勾選簽收發佈——或開啟多角色線上展示。',
    'wb.legendAria': '三聯單色標說明',
    'wb.legYellow': '進度追蹤',
    'wb.legBlue': '腳本變更',
    'wb.legPink': '驗證結果',
    'wb.openDemo': '開啟完整線上展示',
    'wb.railAria': '測試案例側欄',
    'wb.railHomeAria': 'Whippet 工作區首頁',
    'wb.railCloseAria': '關閉側欄',
    'wb.searchPlaceholder': '搜尋測試案例',
    'wb.filterAria': '依狀態篩選案例',
    'wb.filterAll': '全部',
    'wb.filterRunning': '進行中',
    'wb.filterFailed': '未通過',
    'wb.filterUnread': '未讀',
    'wb.listAria': '測試案例清單',
    'wb.empty': '沒有符合條件的測試案例。',
    'wb.reset': '重設展示',
    'wb.toggleRailAria': '收合或展開側欄',
    'wb.openRailAria': '開啟案例側欄',
    'wb.workspaceName': '電商前台驗測工作區',
    'wb.modeAria': '測試檢視模式',
    'wb.tabEdit': '調整測試',
    'wb.tabOverview': '概覽',
    'wb.goPublish': '前往簽收發佈',
    'wb.chatTitle': '對話工作區',
    'wb.composerLabel': '描述要驗證的流程或調整項目',
    'wb.composerPlaceholder': '輸入測試需求（例如：補測無效折扣碼時要顯示錯誤訊息）',
    'wb.sampleBtn': '範例：補測無效折扣碼',
    'wb.samplePrompt': '請補測輸入無效折扣碼 SAVE99 時，頁面上要顯示「折扣碼無效」錯誤訊息，且金額不變。',
    'wb.composerHelp': 'Enter 送出 · 互動展示模式',
    'wb.sendAria': '送出測試需求',
    'wb.inspectorAria': '檢視面板',
    'wb.sideTabsAria': '檢視面板頁籤',
    'wb.sidePublish': '驗證與發佈',
    'wb.sideScript': '腳本',
    'wb.sideLive': '紀錄與畫面',
    'wf.kicker': '設計主張',
    'wf.title': '快遞追蹤 × 三聯複寫單：每份產物都在對話主線裡',
    'wf.desc':
      '不同於一般 AI 聊天把程式碼與結果散落在多處，Whippet 將進度、腳本差異與驗證報告收斂成三種色標單據，平放在安靜的白底工作桌上。',
    'wf.s1Title': '進度追蹤單',
    'wf.s1Badge': '4 站過站',
    'wf.s1Desc':
      '工作依序通過「改稿 → 驗證 → 摘要 → 發佈」四個站點。AI 與 Worker 在背景執行，切換頁面不中斷；完成後以側欄黃色未讀鈴鐺帶回結果。',
    'wf.st1': '改稿與自試',
    'wf.st2': '受管瀏覽器驗證',
    'wf.st3': '驗收摘要與標籤',
    'wf.st4': '人工確認簽收',
    'wf.s2Title': '腳本變更單',
    'wf.s2Desc':
      '以可收合的行級差異呈現 Playwright 變更，QA 不必讀程式碼也能掌握影響範圍；工程師需要微調時，手動腳本編輯器收在檢視面板進階入口。',
    'wf.s3Title': '驗證與簽收單',
    'wf.s3Badge': '真實 Run',
    'wf.s3Desc':
      '「已通過」一定對應到 Server 保存的正式驗證 Run、Playwright HTML 報告、trace 與截圖。腳本或工作區設定任一異動，舊驗證立即失效。',
    'wf.m1Label': '驗證 Run',
    'wf.m2Label': '修訂綁定',
    'wf.m2Value': 'rev 3 · sha256 相符',
    'wf.m3Label': '發佈授權',
    'wf.m3Value': '僅限人工明確確認',
    'pr.kicker': 'SPEC.md 核心契約',
    'pr.title': '不可破壞的平台規則',
    'pr.desc':
      '不論透過內建引擎、MCP、外部 Agent 或手動修改，Server 端共用同一組 Harness 與權限邊界，從架構層保證測試資產可信。',
    'pr.r1Title': '發佈由人決定',
    'pr.r1Desc': 'AI、MCP 與外部 Agent 都不能代為發佈。Server 在同一交易中核對所有條件，且必須由使用者明確勾選簽收。',
    'pr.r2Title': '只認真實證據',
    'pr.r2Desc': 'AI 回覆文字、自試結果或客戶端自報皆不算通過。任何通過狀態都能追溯至 Server 保存的真實 Run 與報告。',
    'pr.r3Title': '不得改預期換取通過',
    'pr.r3Desc': '自動修復可調整元素定位與等待條件，絕不弱化斷言或改寫預期值；修訂一有變動，舊驗證與摘要立即失效。',
    'pr.r4Title': '機密不進模型',
    'pr.r4Desc': '測試帳號與密碼只走專用欄位與可信登入工具，不會出現在對話紀錄、腳本、日誌、報告或模型提示中。',
    'pr.r5Title': '唯讀即時畫面',
    'pr.r5Desc': '正式執行或驗證過程中可透過 WebRTC（JPEG 轉送備援）即時監看瀏覽器畫面；關閉監看視窗不影響背景執行。',
    'pr.r6Title': '離線獨立執行',
    'pr.r6Desc': '已發佈版本採不可變快照保存。即使 AI 模型或 Corgi 離線，遠端 Worker 仍可獨立執行 Playwright 測試並產出報告。',
    'ar.kicker': '系統架構與接入方式',
    'ar.title': '控制面與執行面分離，彈性指派 AI 來源',
    'ar.desc':
      'Whippet 由四個核心服務組成，並允許每個 Workspace 為「工作區設定」與「QA 撰稿」分別指派不同的 Agent 來源。',
    'ar.compTitle': '平台元件',
    'ar.compBadge': 'Docker Compose 自架',
    'ar.thModule': '模組',
    'ar.thStack': '技術棧',
    'ar.thRole': '職責',
    'ar.m1Role': '對話工作台、三聯單追蹤、版本歷史、唯讀即時監看與全站管理',
    'ar.m2Role': '權限控管、編輯週期、同交易發佈閘門、Run 狀態機與共用 Harness',
    'ar.m3Role': '派發受管任務、容器生命週期管理與回收確認',
    'ar.m4Role': '隔離執行驗證與正式測試、收集 HTML 報告／trace／截圖與畫面串流',
    'ar.srcTitle': '三種 AI 撰稿來源',
    'ar.srcBadge': '共用同一 Harness',
    'ar.s1Title': '直連模型',
    'ar.s1Desc': '由 Server 保管金鑰並在受管 Worker 內執行，適合快速自架與受控網路環境。',
    'ar.s2Title': '外部 Agent 接單',
    'ar.s2Desc': '外部開發者 Agent 主動連入接單，受相同工具白名單、預算與網站範圍約束。',
    'ar.s3Title': 'Corgi（選用）',
    'ar.s3Desc': '每個 Workspace 對應一個子專案，支援企業級 Gateway 憑證與 JWKS 驗證。',
    'qs.kicker': '快速開始',
    'qs.title': '三步啟動本機範例環境',
    'qs.desc':
      '想立即體驗介面？可直接開啟零設定的合成資料「線上展示」——或用幾行指令在本機啟動含種子範例的 Docker Compose 環境。',
    'qs.cmdTitle': '1. 初始化並啟動本機範例環境',
    'qs.copyBtn': '複製指令',
    'qs.copiedBtn': '已複製',
    'qs.copyFailBtn': '請手動複製',
    'qs.copyAria': '已複製啟動指令到剪貼簿',
    'qs.stepsTitle': '2. 登入並驗證範例案例',
    'qs.st1Title': '開啟工作台',
    'qs.st1Desc': '前往 http://localhost:18080（或直接開啟線上展示），選取 QA User、Workspace Admin、Site Manager 或 Super Admin 登入。',
    'qs.st2Title': '執行種子成功與失敗範例',
    'qs.st2Desc': '確認 Playwright HTML 報告、失敗 trace 保留與人工簽收發佈流程。',
    'qs.linkDemo': '開啟線上展示',
    'qs.linkDeploy': '正式部署指南',
    'qs.linkDesign': '設計規範 DESIGN.md',
    'footer.desc': '自架 Playwright 對話式測試工作台 · 詳見專案文件。',
    'footer.linksAria': '專案文件連結',
    'footer.spec': '產品規格',
    'footer.design': '介面設計',
    'footer.product': '產品原則',
    'footer.deploy': '部署文件',
  },
};

const WB_STRINGS = {
  en: {
    unreadBell: 'Unread result',
    unreadCount: (n) => `${n} pending sign-off`,
    allReviewed: 'All cases reviewed',
    goPublish: 'Review & Publish',
    runPublished: (v) => `Run Published ${v}`,
    trailFailed: 'Formal Run Failed',
    trailPublished: 'Published',
    trailWaiting: 'Awaiting Sign-Off',
    slipProgress: 'Progress Slip',
    slipDiff: 'Script Change',
    slipValidation: 'Validation Result',
    publishChecklistTitle: (rev) => `Publish Readiness (rev ${rev})`,
    cond1: (runId) => `Latest validation run passed (${runId})`,
    cond2: 'Script hash, site scope, and timeout match',
    cond3: 'Playwright HTML report saved and readable',
    cond4: 'AI acceptance summary matches latest run',
    cond5: 'Human QA reviewer checked and signed off',
    publishConfirmLabel: 'I reviewed the validation report and summary, and confirm publishing immutable v1.',
    publishSubmitBtn: 'Confirm & Publish v1',
    publishedVersionTitle: (v) => `Current Published Version ${v}`,
    publishedDesc:
      'Published versions are immutable snapshots. Remote workers can run them independently even when AI models are offline.',
    latestRunLabel: 'Latest Validation Run',
    durationLabel: 'Duration',
    signedByLabel: 'Signed Off By',
    manualSummary: 'Advanced Engineer Entry: Manual Script Editor',
    manualNote:
      'Manual editing is collapsed by default so it stays out of QA conversation flows; any manual edit invalidates prior runs.',
    livePreviewAria: 'Read-only live view preview',
    liveReadOnly: 'Read-Only',
    liveRunId: 'Run ID',
    liveNode: 'Runner Node',
    livePerm: 'Viewer Mode',
    livePermVal: 'Read-only (no remote input)',
    overviewSummaryTitle: 'Test Description & Acceptance Summary',
    overviewFormalTag: (v) => `Published ${v}`,
    overviewDraftTag: (rev) => `Draft rev ${rev}`,
    overviewHistoryTitle: 'Run History',
    overviewHistorySub: 'Real server-stored runs',
    thTypeId: 'Type / Run ID',
    thStatus: 'Status',
    thTime: 'Time',
    thDuration: 'Duration',
    tagsTitle: 'Tags',
    boundsTitle: 'Scope & Security Boundaries',
    allowedOrigin: 'Allowed Origin',
    secretField: 'Test Credentials',
    secretVal: 'Vault-isolated (never sent to AI)',
    offlineRerun: 'Offline Rerun',
    offlineReady: 'Ready',
    offlineAfter: 'Enabled after publish',
    noticePublishedTitle: 'Signed Off & Published',
    noticePublishedBody: (name) => `"${name}" is now published as immutable v1 and ready for offline worker execution.`,
    noticeScheduledTitle: (v) => `Scheduled Formal Run ${v}`,
    noticeScheduledBody: (name) => `Remote worker queued "${name}" in isolated preview mode.`,
    noticeResetTitle: 'Demo State Reset',
    noticeResetBody: 'Workbench restored to initial synthetic examples.',
    replyTemplate: (text) =>
      `Received request: "${text}". In a live Whippet deployment, the server checks relevance first, lets the workspace agent draft a new revision, and dispatches a managed Playwright validation run (clearing stale approvals).`,
    publishedStateText: 'Published v1 · Signed off by QA User',
    publishedStatusLabel: 'Published v1',
    publishedStationDesc: 'QA User signed off immutable v1',
    publishLogKind: 'Publish Snapshot v1',
    publishLogLabel: 'Signed Off',
  },
  'zh-TW': {
    unreadBell: '有未讀結果',
    unreadCount: (n) => `${n} 筆待簽收結果`,
    allReviewed: '所有案例皆已檢視',
    goPublish: '前往簽收發佈',
    runPublished: (v) => `執行正式版本 ${v}`,
    trailFailed: '正式執行失敗',
    trailPublished: '已完成發佈',
    trailWaiting: '待人工簽收',
    slipProgress: '進度追蹤單',
    slipDiff: '腳本變更',
    slipValidation: '驗證結果',
    publishChecklistTitle: (rev) => `發佈資格核對（rev ${rev}）`,
    cond1: (runId) => `最新修訂驗證 Run 成功（${runId}）`,
    cond2: '腳本雜湊、網站範圍與逾時設定相符',
    cond3: 'Playwright HTML 報告已保存可讀',
    cond4: 'AI 驗收摘要與本次驗證一致',
    cond5: 'QA 人工核對並明確確認',
    publishConfirmLabel: '我已檢視驗證報告與驗收摘要，確認發佈為不可變版本 v1。',
    publishSubmitBtn: '確認發佈 v1',
    publishedVersionTitle: (v) => `目前正式版本 ${v}`,
    publishedDesc: '已發佈版本為不可變快照，遠端 Worker 可於無模型連線狀態下直接執行並產出報告。',
    latestRunLabel: '最新驗證 Run',
    durationLabel: '執行耗時',
    signedByLabel: '簽收人',
    manualSummary: '工程師進階入口：手動修改腳本',
    manualNote: '手動編輯預設收合，避免干擾 QA 對話主流程；任何手動修改都會使舊驗證失效並要求重跑驗證。',
    livePreviewAria: '唯讀即時監看預覽',
    liveReadOnly: '唯讀',
    liveRunId: 'Run ID',
    liveNode: '執行節點',
    livePerm: '監看權限',
    livePermVal: '唯讀（不可遠端操作）',
    overviewSummaryTitle: '測試說明與驗收摘要',
    overviewFormalTag: (v) => `正式版本 ${v}`,
    overviewDraftTag: (rev) => `草稿 rev ${rev}`,
    overviewHistoryTitle: '執行歷史紀錄',
    overviewHistorySub: 'Server 保存之真實 Run',
    thTypeId: '類型 / Run ID',
    thStatus: '狀態',
    thTime: '時間',
    thDuration: '耗時',
    tagsTitle: '標籤',
    boundsTitle: '版本與安全邊界',
    allowedOrigin: '允許來源',
    secretField: '機密欄位',
    secretVal: '已隔離（不進模型）',
    offlineRerun: '離線重跑',
    offlineReady: '可用',
    offlineAfter: '發佈後啟用',
    noticePublishedTitle: '已完成簽收發佈',
    noticePublishedBody: (name) => `「${name}」已發佈為不可變版本 v1，可由遠端 Worker 獨立執行。`,
    noticeScheduledTitle: (v) => `已排程正式執行 ${v}`,
    noticeScheduledBody: (name) => `遠端 Worker 正在隔離執行「${name}」（示範模式）。`,
    noticeResetTitle: '已重設展示狀態',
    noticeResetBody: '工作台已還原為初始範例，可重新體驗簽收發佈流程。',
    replyTemplate: (text) =>
      `已收到需求：「${text}」。在實際部署的 Whippet 中，Server 會先檢核此訊息是否與測試有關，再由工作區指派的 Agent 產生新修訂草稿並送交 Worker 執行真實驗證（舊驗證會自動標記失效）。`,
    publishedStateText: '已發佈 v1 · QA User 已簽收',
    publishedStatusLabel: '已發佈 v1',
    publishedStationDesc: 'QA User 已簽收發佈不可變版本 v1',
    publishLogKind: '發佈快照 v1',
    publishLogLabel: '已簽收',
  },
};

function createInitialCases(locale) {
  if (locale === 'zh-TW') {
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
        userPrompt: '請驗證已登入會員將商品加入購物車後，輸入折扣碼 WELCOME10 可以折抵 100 元，結帳總金額顯示為 NT$ 900。',
        userTime: '05:34:12',
        assistantTime: '05:38:04',
        assistantNote: '已依工作區確認的購物車與結帳路由完成腳本更新，並於受管 Worker 通過真實驗證（run_01JGF9K2W8）。請核對下方差異與驗證報告，確認無誤後即可簽收發佈。',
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
        assistantNote: '此案例已完成發佈（v2）。正式版本採不可變快照保存，遠端 Worker 可於模型離線時直接重跑並保存 Playwright HTML 報告。',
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
        assistantNote: '此範例刻意預期不同文字以觸發 failed。Whippet 遵守「不得改預期換取通過」規則，原樣回報斷言差異並保留 trace 與失敗截圖供人工判讀。',
        stations: [
          { title: '改稿與自試', desc: '載入本機固定頁面範例', state: 'done', time: '18:42:00' },
          { title: '受管瀏覽器驗證', desc: '確認斷言差異可重現', state: 'done', time: '18:43:14' },
          { title: '正式執行結果', desc: 'run_01JGC9F4R7 · failed (trace 已保存)', state: 'failed', time: '18:45:19' },
          { title: '等待人工決定', desc: '可檢視報告或建立新草稿修復', state: '', time: '—' },
        ],
        diffStats: { add: 5, del: 0 },
        diffLines: [
          { num: 4, sign: '+', type: 'add', text: 'await page.setContent(\'<p data-testid="status">維護中</p>\');' },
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

  return [
    {
      id: 'checkout',
      name: 'Member Checkout & Promo Code',
      stateText: 'Validated · awaiting sign-off',
      statusKind: 'active',
      statusLabel: 'Draft rev 3 · Sign-off ready',
      filterFlags: { running: false, failed: false, unread: true },
      unread: true,
      published: false,
      version: null,
      rev: 3,
      time: '12/29 05:38',
      tags: ['checkout', 'coupon'],
      trailSegs: ['done', 'done', 'done', 'active'],
      runChip: { kind: 'ok', text: 'Verified' },
      userPrompt:
        'Verify that a signed-in member adding an item to the cart and applying promo code WELCOME10 receives a $100 discount and sees a $900 total.',
      userTime: '05:34:12',
      assistantTime: '05:38:04',
      assistantNote:
        'Updated the Playwright spec against verified storefront routes and passed a managed worker run (run_01JGF9K2W8). Review the diff and HTML report before signing off.',
      stations: [
        { title: 'Draft & Self-Check', desc: 'Updated promo input and total assertion', state: 'done', time: '05:35:09' },
        { title: 'Managed Browser Run', desc: 'run_01JGF9K2W8 · 1 passed (3.4s)', state: 'done', time: '05:36:41' },
        { title: 'Summary & Tags', desc: 'Generated acceptance notes & 2 tags', state: 'done', time: '05:38:04' },
        { title: 'Human Sign-Off', desc: 'Awaiting QA review and confirmation', state: 'active', time: 'Pending' },
      ],
      diffStats: { add: 14, del: 3 },
      diffLines: [
        { num: 16, sign: ' ', type: '', text: "await page.goto('/cart');" },
        { num: 17, sign: ' ', type: '', text: "await page.getByLabel('Promo').fill('WELCOME10');" },
        { num: 18, sign: '-', type: 'del', text: "await page.click('.apply-btn');" },
        { num: 18, sign: '+', type: 'add', text: "await page.getByRole('button', { name: 'Apply' }).click();" },
        { num: 19, sign: '+', type: 'add', text: "await expect(page.getByTestId('discount')).toHaveText('-$100');" },
        { num: 20, sign: '+', type: 'add', text: "await expect(page.getByTestId('total')).toHaveText('$900');" },
      ],
      validation: {
        statusKind: 'success',
        statusText: 'succeeded',
        runId: 'run_01JGF9K2W8',
        duration: '3.4s',
        summary: '3 assertions passed · HTML report saved · 0 console errors',
        error: null,
      },
      script: `import { test, expect } from '@playwright/test';

test('Member Checkout & Promo Code', async ({ page }) => {
  await page.goto('/cart');
  await page.getByLabel('Promo').fill('WELCOME10');
  await page.getByRole('button', { name: 'Apply' }).click();
  await expect(page.getByTestId('discount')).toHaveText('-$100');
  await expect(page.getByTestId('total')).toHaveText('$900');
});`,
      liveInfo: {
        channel: 'WebRTC (JPEG fallback ready)',
        url: 'https://shop.example.internal/cart',
        note: 'Last verified frame: discount -$100 and total $900 rendered.',
      },
      overview: {
        desc: 'Validates that applying promo code WELCOME10 as a signed-in shopper updates the discount and final checkout total.',
        runs: [
          { id: 'run_01JGF9K2W8', kind: 'Validation Run', status: 'success', label: 'Passed', time: '2026/12/29 05:36', duration: '3.4s' },
          { id: 'run_01JGF8X0P1', kind: 'Validation Run', status: 'danger', label: 'Failed', time: '2026/12/29 05:31', duration: '4.1s' },
        ],
      },
      extraTurns: [],
    },
    {
      id: 'fixture-ok',
      name: 'Local Fixture: Passing Smoke',
      stateText: 'Published v2 · Formal run passed',
      statusKind: 'success',
      statusLabel: 'Published v2',
      filterFlags: { running: false, failed: false, unread: false },
      unread: false,
      published: true,
      version: 'v2',
      rev: 2,
      time: '12/28 19:12',
      tags: ['smoke', 'local-fixture'],
      trailSegs: ['done', 'done', 'done', 'done'],
      runChip: { kind: 'ok', text: 'Published v2' },
      userPrompt: 'Create a self-contained HTML fixture smoke check verifying the heading and primary button state.',
      userTime: '19:08:20',
      assistantTime: '19:11:45',
      assistantNote:
        'Published as immutable v2. Remote workers execute this snapshot independently even when AI services are disconnected.',
      stations: [
        { title: 'Draft & Self-Check', desc: 'Loaded local HTML fixture via page.setContent', state: 'done', time: '19:09:10' },
        { title: 'Managed Browser Run', desc: 'run_01JGD4A9M2 · 1 passed (1.1s)', state: 'done', time: '19:10:02' },
        { title: 'Summary & Tags', desc: 'Generated notes & smoke tag', state: 'done', time: '19:11:45' },
        { title: 'Human Sign-Off', desc: 'QA User published v2', state: 'done', time: '19:12:08' },
      ],
      diffStats: { add: 8, del: 0 },
      diffLines: [
        { num: 4, sign: '+', type: 'add', text: "await page.setContent('<h1>Whippet Ready</h1><button>Confirm</button>');" },
        { num: 5, sign: '+', type: 'add', text: "await expect(page.getByRole('heading')).toHaveText('Whippet Ready');" },
        { num: 6, sign: '+', type: 'add', text: "await expect(page.getByRole('button', { name: 'Confirm' })).toBeEnabled();" },
      ],
      validation: {
        statusKind: 'success',
        statusText: 'succeeded',
        runId: 'run_01JGD4A9M2',
        duration: '1.1s',
        summary: '2 assertions passed · Offline worker verified',
        error: null,
      },
      script: `import { test, expect } from '@playwright/test';

test('Local Fixture: Passing Smoke', async ({ page }) => {
  await page.setContent('<h1>Whippet Ready</h1><button>Confirm</button>');
  await expect(page.getByRole('heading')).toHaveText('Whippet Ready');
  await expect(page.getByRole('button', { name: 'Confirm' })).toBeEnabled();
});`,
      liveInfo: {
        channel: 'WebRTC (Completed)',
        url: 'about:blank (local fixture)',
        note: 'Latest formal run passed at 2026/12/28 19:12:08.',
      },
      overview: {
        desc: 'Seeded passing fixture included with local Compose setup to verify worker execution and report storage.',
        runs: [
          { id: 'run_01JGD5B1K0', kind: 'Formal Run v2', status: 'success', label: 'Passed', time: '2026/12/28 19:12', duration: '1.1s' },
          { id: 'run_01JGD4A9M2', kind: 'Validation Run', status: 'success', label: 'Passed', time: '2026/12/28 19:10', duration: '1.1s' },
        ],
      },
      extraTurns: [],
    },
    {
      id: 'fixture-fail',
      name: 'Local Fixture: Failing Assertion',
      stateText: 'Formal run failed · trace saved',
      statusKind: 'danger',
      statusLabel: 'Failed · Trace saved',
      filterFlags: { running: false, failed: true, unread: false },
      unread: false,
      published: true,
      version: 'v1',
      rev: 1,
      time: '12/28 18:45',
      tags: ['negative-check', 'local-fixture'],
      trailSegs: ['done', 'done', 'failed', ''],
      runChip: { kind: 'warm', text: 'Formal Run Failed' },
      userPrompt: 'Keep an intentional failing fixture to verify failure reporting, Playwright traces, and failure screenshots.',
      userTime: '18:41:05',
      assistantTime: '18:45:19',
      assistantNote:
        'This fixture intentionally expects mismatched text to trigger a real failure. Whippet never weakens assertions—reporting the exact diff and preserving trace + screenshot evidence.',
      stations: [
        { title: 'Draft & Self-Check', desc: 'Loaded local status fixture', state: 'done', time: '18:42:00' },
        { title: 'Managed Browser Run', desc: 'Confirmed reproducible assertion mismatch', state: 'done', time: '18:43:14' },
        { title: 'Formal Run Result', desc: 'run_01JGC9F4R7 · failed (trace saved)', state: 'failed', time: '18:45:19' },
        { title: 'Awaiting Triage', desc: 'Inspect trace or start a new draft', state: '', time: '—' },
      ],
      diffStats: { add: 5, del: 0 },
      diffLines: [
        { num: 4, sign: '+', type: 'add', text: 'await page.setContent(\'<p data-testid="status">Maintenance</p>\');' },
        { num: 5, sign: '+', type: 'add', text: "await expect(page.getByTestId('status')).toHaveText('Operational');" },
      ],
      validation: {
        statusKind: 'danger',
        statusText: 'failed',
        runId: 'run_01JGC9F4R7',
        duration: '5.2s',
        summary: 'Assertion mismatch · Saved trace.zip & failure.png',
        error: 'Expected string: "Operational"\nReceived string: "Maintenance"',
      },
      script: `import { test, expect } from '@playwright/test';

test('Local Fixture: Failing Assertion', async ({ page }) => {
  await page.setContent('<p data-testid="status">Maintenance</p>');
  await expect(page.getByTestId('status')).toHaveText('Operational');
});`,
      liveInfo: {
        channel: 'Failure Screenshot & Trace Archived',
        url: 'about:blank (local fixture)',
        note: 'Captured failure screenshot and Playwright trace after assertion timeout.',
      },
      overview: {
        desc: 'Intentional failing fixture validating error reporting, trace capture, and artifact retention.',
        runs: [
          { id: 'run_01JGC9F4R7', kind: 'Formal Run v1', status: 'danger', label: 'Failed', time: '2026/12/28 18:45', duration: '5.2s' },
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

/* ==========================================================================
   1. Responsive Navigation Drawer (Zero-CDN, Click + Outside + Escape)
   ========================================================================== */
function initNavbar() {
  const header = document.getElementById('site-header');
  const toggleBtn = document.getElementById('nav-toggle');
  const menu = document.getElementById('site-menu');
  if (!header || !toggleBtn || !menu) return;

  function setMenuOpen(open, restoreFocus = false) {
    menu.classList.toggle('is-open', open);
    toggleBtn.setAttribute('aria-expanded', String(open));
    if (!open && restoreFocus) {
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
    if (window.innerWidth > 960 && toggleBtn.getAttribute('aria-expanded') === 'true') {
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

/* ==========================================================================
   2. Embedded Whippet Workbench Interactive State (Bilingual)
   ========================================================================== */
function createWorkbench(initialLocale) {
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

  if (!shell || !testListEl || !turnsEl) {
    return { setLocale() {} };
  }

  let locale = initialLocale;
  let cases = createInitialCases(locale);
  let selectedId = 'checkout';
  let activeFilter = 'all';
  let searchQuery = '';
  let publishConfirmed = false;

  const t = () => WB_STRINGS[locale] || WB_STRINGS.en;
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
    const s = t();
    const q = searchQuery.trim().toLowerCase();
    const filtered = cases.filter((c) => {
      if (activeFilter === 'running' && !c.filterFlags.running) return false;
      if (activeFilter === 'failed' && !c.filterFlags.failed) return false;
      if (activeFilter === 'unread' && !c.unread) return false;
      if (q && !c.name.toLowerCase().includes(q) && !c.tags.some((tag) => tag.toLowerCase().includes(q))) {
        return false;
      }
      return true;
    });

    testListEl.innerHTML = filtered
      .map((c) => {
        const isSelected = c.id === selectedId;
        const segs = c.trailSegs.map((seg) => `<span class="seg${seg ? ` ${seg}` : ''}"></span>`).join('');
        const bell = c.unread
          ? `<span class="case-result-bell" title="${escapeHtml(s.unreadBell)}" aria-label="${escapeHtml(s.unreadBell)}">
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
        ? `<span class="rail-new-results">${escapeHtml(s.unreadCount(unreadCount))}</span>`
        : `<span class="muted" style="color: var(--rail-muted)">${escapeHtml(s.allReviewed)}</span>`;
    }
  }

  function markPublished(c, s) {
    c.published = true;
    c.version = 'v1';
    c.unread = false;
    c.statusKind = 'success';
    c.statusLabel = s.publishedStatusLabel;
    c.stateText = s.publishedStateText;
    c.runChip = { kind: 'ok', text: s.publishedStatusLabel };
    c.trailSegs = ['done', 'done', 'done', 'done'];
    c.stations[3] = {
      title: c.stations[3].title,
      desc: s.publishedStationDesc,
      state: 'done',
      time: '05:42:18',
    };
    c.overview.runs.unshift({
      id: 'run_01JGF9P7Q3',
      kind: s.publishLogKind,
      status: 'success',
      label: s.publishLogLabel,
      time: '2026/12/29 05:42',
      duration: '—',
    });
  }

  function renderMain() {
    const s = t();
    const c = getCurrentCase();
    caseTitleEl.textContent = c.name;
    urlChipEl.textContent = `?workspace=shop&test=${c.id}`;
    revLabelEl.textContent = c.version ? `${c.version} · rev ${c.rev}` : `rev ${c.rev}`;
    runChipEl.className = `chip ${c.runChip.kind}`;
    runChipEl.textContent = c.runChip.text;

    caseBadgesEl.innerHTML = [
      `<span class="status-badge ${c.statusKind}"><span class="status-dot"></span>${escapeHtml(c.statusLabel)}</span>`,
      ...c.tags.map((tag) => `<span class="chip tag-chip">${escapeHtml(tag)}</span>`),
    ].join('');

    modeDotEl.className = `tab-dot ${c.filterFlags.failed ? 'bad' : c.published ? 'ok' : 'warm'}`;

    headerActionBtn.textContent = !c.published ? s.goPublish : s.runPublished(c.version);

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
    const trailStatusText = c.filterFlags.failed ? s.trailFailed : c.published ? s.trailPublished : s.trailWaiting;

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

          <section class="artifact trail-card" aria-label="${escapeHtml(s.slipProgress)}">
            <div class="artifact-head">
              <strong>${escapeHtml(s.slipProgress)}</strong>
              <span class="trail-pill ${trailStatusClass}">${escapeHtml(trailStatusText)}</span>
            </div>
            <ol class="trail-stations">${stationsHtml}</ol>
          </section>

          <section class="artifact script-change" aria-label="${escapeHtml(s.slipDiff)}">
            <div class="artifact-head">
              <strong>${escapeHtml(s.slipDiff)}</strong>
              <span class="artifact-meta">
                <span class="add">+${c.diffStats.add}</span>
                <span class="del">−${c.diffStats.del}</span>
              </span>
            </div>
            <pre class="diff">${diffHtml}</pre>
          </section>

          <section class="artifact validation" aria-label="${escapeHtml(s.slipValidation)}">
            <div class="artifact-head">
              <strong>${escapeHtml(s.slipValidation)}</strong>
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

    if (!c.published) {
      publishContentEl.innerHTML = `
        <div class="publish-panel">
          <strong>${escapeHtml(s.publishChecklistTitle(c.rev))}</strong>
          <ul class="conditions">
            <li class="ok"><span class="node">✓</span>${escapeHtml(s.cond1(c.validation.runId))}</li>
            <li class="ok"><span class="node">✓</span>${escapeHtml(s.cond2)}</li>
            <li class="ok"><span class="node">✓</span>${escapeHtml(s.cond3)}</li>
            <li class="ok"><span class="node">✓</span>${escapeHtml(s.cond4)}</li>
            <li class="${publishConfirmed ? 'ok' : ''}"><span class="node">${publishConfirmed ? '✓' : '5'}</span>${escapeHtml(s.cond5)}</li>
          </ul>
          <label class="checkbox-label">
            <input type="checkbox" id="demo-publish-check" ${publishConfirmed ? 'checked' : ''} />
            <span>${escapeHtml(s.publishConfirmLabel)}</span>
          </label>
          <button type="button" class="button primary" id="demo-publish-submit" ${publishConfirmed ? '' : 'disabled'}>
            ${escapeHtml(s.publishSubmitBtn)}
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
        markPublished(c, s);
        publishConfirmed = false;
        renderRail();
        renderMain();
        showNotice(s.noticePublishedTitle, s.noticePublishedBody(c.name));
      });
    } else {
      publishContentEl.innerHTML = `
        <div class="publish-panel">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
            <strong>${escapeHtml(s.publishedVersionTitle(c.version))}</strong>
            <span class="status-badge ${c.statusKind}"><span class="status-dot"></span>${escapeHtml(c.statusLabel)}</span>
          </div>
          <p class="muted">${escapeHtml(s.publishedDesc)}</p>
          <dl class="meta-list">
            <div><dt>${escapeHtml(s.latestRunLabel)}</dt><dd class="mono">${escapeHtml(c.validation.runId)}</dd></div>
            <div><dt>${escapeHtml(s.durationLabel)}</dt><dd class="mono">${escapeHtml(c.validation.duration)}</dd></div>
            <div><dt>${escapeHtml(s.signedByLabel)}</dt><dd>QA User (qa)</dd></div>
          </dl>
        </div>
      `;
    }

    scriptContentEl.innerHTML = `
      <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;">
        <strong>Playwright Spec</strong>
        <span class="chip neutral mono">rev ${c.rev}</span>
      </div>
      <pre class="code-view">${escapeHtml(c.script)}</pre>
      <details>
        <summary style="color:var(--blue);font-weight:600;font-size:0.8rem;cursor:pointer;">${escapeHtml(s.manualSummary)}</summary>
        <p class="muted" style="margin-top:8px;">${escapeHtml(s.manualNote)}</p>
      </details>
    `;

    liveContentEl.innerHTML = `
      <div class="live-media" aria-label="${escapeHtml(s.livePreviewAria)}">
        <div class="live-screen-bar">
          <span class="mono">${escapeHtml(c.liveInfo.url)}</span>
          <span class="chip ok">${escapeHtml(s.liveReadOnly)}</span>
        </div>
        <div class="live-screen-body">
          <strong>${escapeHtml(c.liveInfo.channel)}</strong>
          <span>${escapeHtml(c.liveInfo.note)}</span>
        </div>
      </div>
      <dl class="meta-list">
        <div><dt>${escapeHtml(s.liveRunId)}</dt><dd class="mono">${escapeHtml(c.validation.runId)}</dd></div>
        <div><dt>${escapeHtml(s.liveNode)}</dt><dd class="mono">manager-local · worker</dd></div>
        <div><dt>${escapeHtml(s.livePerm)}</dt><dd>${escapeHtml(s.livePermVal)}</dd></div>
      </dl>
    `;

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
            <h4>${escapeHtml(s.overviewSummaryTitle)}</h4>
            <span class="chip neutral mono">${escapeHtml(c.version ? s.overviewFormalTag(c.version) : s.overviewDraftTag(c.rev))}</span>
          </div>
          <p class="muted" style="font-size:0.88rem;color:var(--ink);">${escapeHtml(c.overview.desc)}</p>
        </section>

        <section class="overview-card" style="padding:0;overflow:hidden;">
          <div class="panel-box-head">
            <h4>${escapeHtml(s.overviewHistoryTitle)}</h4>
            <span class="muted">${escapeHtml(s.overviewHistorySub)}</span>
          </div>
          <div class="table-scroll">
            <table class="spec-table">
              <thead>
                <tr>
                  <th scope="col">${escapeHtml(s.thTypeId)}</th>
                  <th scope="col">${escapeHtml(s.thStatus)}</th>
                  <th scope="col">${escapeHtml(s.thTime)}</th>
                  <th scope="col">${escapeHtml(s.thDuration)}</th>
                </tr>
              </thead>
              <tbody>${runRows}</tbody>
            </table>
          </div>
        </section>
      </div>

      <div class="overview-stack">
        <section class="overview-card">
          <h4>${escapeHtml(s.tagsTitle)}</h4>
          <div class="test-chips">
            ${c.tags.map((tag) => `<span class="chip tag-chip">${escapeHtml(tag)}</span>`).join('')}
          </div>
        </section>
        <section class="overview-card">
          <h4>${escapeHtml(s.boundsTitle)}</h4>
          <dl class="meta-list">
            <div><dt>${escapeHtml(s.allowedOrigin)}</dt><dd class="mono">shop.example.internal</dd></div>
            <div><dt>${escapeHtml(s.secretField)}</dt><dd>${escapeHtml(s.secretVal)}</dd></div>
            <div><dt>${escapeHtml(s.offlineRerun)}</dt><dd>${escapeHtml(c.published ? s.offlineReady : s.offlineAfter)}</dd></div>
          </dl>
        </section>
      </div>
    `;
  }

  function setMode(mode) {
    const modeTabs = [...document.querySelectorAll('.mode-tabs [role="tab"]')];
    modeTabs.forEach((tab) => {
      const selected = tab.dataset.mode === mode;
      tab.setAttribute('aria-selected', String(selected));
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
    const sideTabs = [...document.querySelectorAll('.side-tabs [role="tab"]')];
    sideTabs.forEach((tab) => {
      const selected = tab.dataset.sideTab === tabName;
      tab.setAttribute('aria-selected', String(selected));
    });
    ['publish', 'script', 'live'].forEach((name) => {
      const panel = document.getElementById(`side-panel-${name}`);
      if (!panel) return;
      panel.hidden = name === tabName ? false : 'until-found';
    });
  }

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
    const s = t();
    cases = createInitialCases(locale);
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
    showNotice(s.noticeResetTitle, s.noticeResetBody);
  });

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

  document.getElementById('mode-panel-overview')?.addEventListener('beforematch', () => setMode('overview'));
  document.getElementById('mode-panel-edit')?.addEventListener('beforematch', () => setMode('edit'));
  document.getElementById('side-panel-script')?.addEventListener('beforematch', () => setSideTab('script'));
  document.getElementById('side-panel-live')?.addEventListener('beforematch', () => setSideTab('live'));

  headerActionBtn?.addEventListener('click', () => {
    const s = t();
    const c = getCurrentCase();
    if (!c.published) {
      setMode('edit');
      setSideTab('publish');
      document.getElementById('demo-publish-check')?.focus();
    } else {
      showNotice(s.noticeScheduledTitle(c.version), s.noticeScheduledBody(c.name));
    }
  });

  document.querySelectorAll('.demo-starter-btn').forEach((btn) => {
    btn.addEventListener('click', () => {
      if (!composerInput) return;
      const dict = I18N[locale] || I18N.en;
      composerInput.value = dict['wb.samplePrompt'];
      composerInput.focus();
    });
  });

  function submitComposer() {
    const text = composerInput?.value.trim();
    if (!text) return;
    const s = t();
    const c = getCurrentCase();
    const now = new Date();
    const ts = `${String(now.getHours()).padStart(2, '0')}:${String(now.getMinutes()).padStart(2, '0')}:${String(now.getSeconds()).padStart(2, '0')}`;
    c.extraTurns.push({ role: 'user', text, time: ts });
    c.extraTurns.push({ role: 'assistant', text: s.replyTemplate(text), time: ts });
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

  return {
    setLocale(nextLocale) {
      if (nextLocale === locale) return;
      locale = nextLocale;
      // Refresh only localized fixture content, then retain each case's interactions.
      // Submitted conversation turns are history and keep their original language.
      const previousCases = new Map(cases.map((c) => [c.id, c]));
      cases = createInitialCases(locale).map((c) => {
        const previous = previousCases.get(c.id);
        if (!previous) return c;
        c.extraTurns = previous.extraTurns;
        if (previous.published && !c.published) markPublished(c, t());
        return c;
      });
      renderRail();
      renderMain();
    },
  };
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

function applyLocale(locale, workbench) {
  const dict = I18N[locale] || I18N.en;
  document.documentElement.lang = locale === 'zh-TW' ? 'zh-Hant-TW' : 'en';
  document.title = dict['meta.title'];

  const descMeta = document.querySelector('meta[name="description"]');
  if (descMeta) descMeta.setAttribute('content', dict['meta.description']);

  document.querySelectorAll('[data-i18n]').forEach((el) => {
    const key = el.getAttribute('data-i18n');
    if (key && Object.hasOwn(dict, key)) {
      el.textContent = dict[key];
    }
  });

  document.querySelectorAll('[data-i18n-placeholder]').forEach((el) => {
    const key = el.getAttribute('data-i18n-placeholder');
    if (key && Object.hasOwn(dict, key)) {
      el.setAttribute('placeholder', dict[key]);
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

  workbench.setLocale(locale);
}

let currentLocale = getInitialLocale();
initNavbar();
const workbench = createWorkbench(currentLocale);
applyLocale(currentLocale, workbench);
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
    applyLocale(currentLocale, workbench);
  });
});
