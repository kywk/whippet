---
name: Whippet
design-version: 1.2.1
navigation-pattern: sidebar
description: QA 團隊以對話建立、驗證並發佈 Playwright 測試的繁體中文工作台。
colors:
  primary: "#3654ad"
  primary-hover: "#29438f"
  primary-active: "#12266e"
  rail-background: "#182b56"
  rail-hover: "#233c67"
  rail-selected: "#344e7c"
  rail-foreground: "#eef2ff"
  rail-muted: "#c4d1ea"
  ground: "#f5f7fa"
  surface: "#ffffff"
  subtle: "#eff1f8"
  line: "#dfe5ec"
  ink: "#1c293b"
  muted: "#58677a"
  field-border: "#8795a8"
  focus: "#2b54db"
  slip-yellow: "#f4d35e"
  slip-blue: "#6f9ceb"
  slip-pink: "#e88da3"
  ok: "#166d42"
  ok-bg: "#e6f5ec"
  run: "#965800"
  run-bg: "#fff4d6"
  bad: "#b3261e"
  bad-bg: "#fdecea"
typography:
  sans: "Inter, Noto Sans TC, PingFang TC, Microsoft JhengHei, system-ui, sans-serif"
  mono: "JetBrains Mono, SFMono-Regular, Menlo, Consolas, ui-monospace, monospace"
  page-title: "24px / 1.35 / 700"
  section-title: "18px / 1.4 / 700"
  card-title: "14.72px / 1.45 / 700"
  body: "14px / 1.6 / 400"
  button: "13.44px / 1.4 / 600"
  label: "12px / 1.5 / 600"
rounded:
  sm: "8px"
  md: "12px"
  lg: "16px"
  pill: "999px"
spacing-unit: "4px"
layout:
  sidebar: "248px"
  sidebar-collapsed: "68px"
  header: "64px"
  inspector: "460px"
  chat-column: "720px"
  composer: "768px"
  overview-max: "1280px"
breakpoints:
  rail-expanded-default: "1280px"
  inspector-drawer: "1220px"
  rail-drawer: "960px"
  phone: "680px"
---

# Whippet 設計規範

本檔是 Web 介面的唯一設計來源，說明重做時必須保留的結果。實作在 `apps/web/src/styles.css` 的 `:root`，兩者必須同步；`check-workspace-overview.mjs` 會比對上方色票、圓角與版面尺寸。`.impeccable/` 是早期設計工具的紀錄，數值與本檔不同時以本檔為準。產品目的與原則見 [PRODUCT.md](PRODUCT.md)，用語見 [GLOSSARY.md](GLOSSARY.md)。

## 設計主張

每次 AI 工作都像一件有追蹤單的包裹：QA 說明要驗證的流程，看著工作依「改稿 → 驗證 → 摘要 → 發佈」過站，核對證據後親自簽收。介面結合快遞追蹤與三聯複寫單，用在白底的安靜工作桌上，旁邊是深靛藍導覽列。

- **對話是主線。** 腳本變更、驗證與報告都以對話中的單據呈現，不另開流程。
- **離開不等於中斷。** AI 在背景執行，換頁不詢問；回來時由未讀提示帶回結果。
- **證據勝過文字。** 「已通過」必須能連到真實 Run。發佈是最後一個明確的人工動作。
- **工程師入口存在但不搶主流程。** 腳本編輯收在進階入口。

不採用：深色 IDE 外觀、仿紙材質、裝飾漸層、導覽時的阻擋式警告、清單列的彩色側邊條。

## 色彩

| 角色 | 用途 |
| --- | --- |
| `primary` | 主要動作、連結、目前頁籤。一個區域只有一顆實心主按鈕 |
| `rail-*` | 側欄與行動版抽屜。`rail-background` 由 `primary` 34% 與 `#091629` 混合 |
| `ground` / `surface` | 工作區底色／內容面 |
| `subtle` / `line` | 分段控制與 hover 底色／1px 分隔線 |
| `ok` `run` `bad` 與各自的 `-bg` | 成功、進行中或需注意、失敗。一定搭配文字 |
| `slip-yellow` `slip-blue` `slip-pink` | 三聯單 3px **上緣**，依序為進度追蹤、腳本變更、驗證結果。黃色另用於側欄未讀與進行中 |

- 三聯單色只標示單據類型，不作裝飾，也不放在左右側。
- 一般文字對比至少 4.5:1，控制項邊界至少 3:1。輸入框用 `field-border`，不用較淡的 `line`。

## 字體

- 中文介面一律用 `sans`。數字使用 `tabular-nums` 對齊。
- `mono` 只用於腳本、差異、識別碼、revision 數字與站點時間。中英混排的句子不用等寬字。
- 本文行寬上限 `68ch`。輔助文字最小 12px，手機工具列可到 11.2px。
- 頁面標題 24px，區塊 18px，卡片標題 14.72px，本文 14px，側欄案例名稱 15px。總覽數值為 23–34px，隨容器縮放。
- 時間一律 24 小時制，由 `time.ts` 產生：明細 `2026/12/22 00:05:09`、跨年清單 `2026/12/22 00:05`、側欄 `12/22 00:05`、對話與站點 `00:05:09`。無法解析時顯示「時間未知」。

## 形狀、間距與層次

- 間距以 4px 為單位。桌面內容外距 24px，卡片內距 18–28px。
- 圓角：控制項 8px，單據 10px，對話輸入框 14px，卡片與對話框 16px，狀態標籤為膠囊形。
- 靜止的面板用 1px 邊框，不加陰影。陰影留給浮在內容上的元件：輸入框、選單、通知、抽屜與對話框。單據有極淡陰影，讓它離開底色。
- **不巢狀卡片。** 已有邊框的區塊內，用留白與水平線分隔版本、執行紀錄及子段落。
- 圖示為 20×20 viewBox、1.6px 線條，預設 18px，收合側欄 22px。

## 版面

```text
┌ 側欄 248 ─┬ 頂列 64：側欄開關 · 工作區名稱 ──────────────┐
│ Logo      ├ 測試標題 · 狀態標籤 ·〔概覽｜調整測試〕· 主動作 ┤
│ 搜尋 ⌘K   │ 概覽：說明與執行歷史 1.75fr ｜ 標籤與版本 1fr │
│ 標籤·狀態 │ 編輯：對話（欄寬 720，輸入框 768）｜檢視面板 460 │
│ 案例清單  │                                               │
│ 更多·新增 │                                               │
└───────────┴───────────────────────────────────────────────┘
```

外框高度為 `100dvh`，不捲動；各區自行捲動，任何寬度都不可橫向溢位。

| 寬度 | 變化 |
| --- | --- |
| ≥1280px | 側欄預設展開。961–1279px 預設收合為 68px。使用者的明確選擇存於 `whippet.railCollapsed.v1` |
| ≤1220px | 檢視面板改為右側抽屜，寬度上限 460px |
| ≤960px | 側欄改為左側抽屜，寬度上限 320px，不影響桌面偏好 |
| ≤680px | 標題與動作分行；輸入框的語音、提示與送出維持同一列 |
| ≤355px | 主要動作各占一列 |

工作區首頁最寬 1280px：四格指標，其下為近期正式執行（1.7fr）與驗測範圍（1fr）。首頁與概覽依**容器**寬度改排，因此側欄收合時也正確。

## 導覽

**位置與網址。** 每個畫面都有可分享、可重新整理的網址。上一頁與下一頁依瀏覽順序還原。

| 畫面 | 網址參數 |
| --- | --- |
| 工作區首頁 | `?workspace=<id>` |
| 測試 | `?workspace=<id>&test=<id>` |
| 設定、成員、封存、共用步驟庫 | `?workspace=<id>&view=settings\|members\|archive\|catalog` |
| 全站管理 | `?admin=<頁面>`，不帶工作區參數 |

- 換位置才新增瀏覽紀錄；補上網址或修正位置時取代目前紀錄。
- 只有未儲存的手動內容會在離開前詢問，背景 AI 工作不會。使用者選擇留下時，網址一併還原。
- 連結的測試不存在時，顯示首頁並說明可能已封存、刪除或不在此工作區。
- 登出或換身分時清除位置。編輯週期、審核識別碼與機密不放進網址。
- 頁面標題為「畫面 · 工作區 · Whippet」，前綴 `●` 表示有工作進行中、`(n)` 表示未讀數。

**側欄。** 工作區與全站管理共用 `Rail.tsx`。

- 案例清單提供搜尋、標籤、狀態（全部、進行中、未通過、未讀）與每頁 40 筆分頁。每列顯示名稱、文字狀態、四段進度；有未讀結果時顯示黃色鈴鐺。
- `⌘K`／`Ctrl+K` 從任何狀態展開側欄並聚焦搜尋；Enter 開啟第一筆符合的測試，中文選字中的 Enter 不觸發。
- 收合時保留「測試案例」「共用步驟庫」「已封存測試」入口，hover 與鍵盤焦點都顯示完整名稱。
- 「更多功能」依權限列出工作區、測試資產、管理、通知與帳號。Esc 先關選單，再關抽屜，焦點回到開啟的按鈕。

**登入。** 左 55% 為淡品牌底、插畫與定位，右 45% 為白底表單（最寬 400px、控制項高 48px）。≤800px 改上下排列，高度不足時優先顯示表單。

## 元件

共用元件來自 `@agent-gateway/ui`（`apps/web/vendor/`），產品樣式在 `styles.css` 覆寫。

| 元件 | 規格 |
| --- | --- |
| 按鈕 | 高 36px；測試動作、模式切換、首頁動作與篩選 44px。主要、次要（外框）、安靜（無框）、危險（紅框，hover 轉實心）。顏色過場 150ms，不縮放 |
| 狀態標籤 | 膠囊形，內距 2px 9px，語意色加文字 |
| 輸入框 | 高 40px，`surface` 底，`field-border` 邊，圓角 8px |
| 表格 | 列高至少 40px，水平線分隔，長識別碼可換行 |
| 對話框 | 最高 `90dvh`，內容自行捲動。破壞性動作寫明對象與後果 |
| 背景完成通知 | 右上角，約 3 秒消失；側欄未讀鈴鐺保留到使用者查看 |
| 錯誤 | 出現在發生處，說明原因並提供原有的重試動作 |

**對話。** 使用者訊息靠右、`primary` 底；AI 回覆靠左、無外框。輸入框固定在底部，AI 執行中仍可打字，Enter 送出、Shift+Enter 換行。未送出的文字存在瀏覽器。

**追蹤單（黃）。** 四站直列，各有完成、進行中、失敗或等待的節點、說明與時間；下方是目前可做的一個主要動作。

**腳本變更（藍）。** 可收合的行差異與 `+N −M` 計數。套用候選腳本不會覆蓋未儲存的手動內容。

**驗證（粉）。** 狀態、報告連結與可展開的錯誤內容。

**檢視面板。** 四個頁籤：腳本、驗證與發佈、紀錄與畫面、背景。發佈條件逐項列出，全部成立才啟用「確認發佈」。

## 動態與無障礙

- 目標為 WCAG 2.2 AA。所有功能可用鍵盤完成，焦點框為 2px `focus`，側欄內改用淺色。
- 觸控目標至少 24×24px，主要操作 44px。
- 關閉的抽屜與選單不可取得焦點。提供「跳至主要內容」。
- 版面過場 180ms，顏色 140–150ms，只用 ease-out。`prefers-reduced-motion` 時全部停用。
- 支援 200% 放大與低高度視窗。

## 品牌素材

`apps/web/src/assets/brand/` 內的 `login-art.webp` 用於登入插畫，`mark.svg` 用於側欄與 favicon。不可變形或裁切。

## 官網設計規範 / Website Design Specification

官網原始碼位於 `apps/site/`，並由 `scripts/site/build.mjs` 將靜態官網、品牌素材與合成資料展示版（`apps/web/demo.html` 經 `apps/web/vite.demo.config.ts` 建置至 `_site/demo/`）一併組裝輸出；GitHub Pages 流程定義於 `.github/workflows/pages.yml`。

The official homepage lives in `apps/site/` and is assembled by `scripts/site/build.mjs` alongside the static synthetic-data demo (`apps/web/demo.html` built via `apps/web/vite.demo.config.ts` into `_site/demo/`).

### 1. 雙語範圍與語系切換 / Bilingual Scope & Language Switching
- **預設語系 / Default Locale**：官網預設以英文（`<html lang="en">`）載入；所有頁面章節、導覽列、互動工作台預覽與頁尾均支援透過頂列 `EN` / `繁中` 分段切換器即時切換為繁體中文（`zh-TW` / `<html lang="zh-Hant-TW">`）。
- **預覽狀態 / Preview State**：切換語系只更新顯示文案，不清除案例、已送出的對話、簽收確認、發佈結果或目前檢視；重複選取同一語系不重設。歷史對話保持原語言，僅明確重設展示才還原種子案例。
- **適用範圍 / Scope**：本雙語規範與設計對齊僅涵蓋官網（`apps/site/`）與 `DESIGN.md`；核心產品應用程式（`apps/web/src/`）維持既有繁體中文介面。

### 2. 頂部導覽列契約 / Top Navigation Bar Contract
比照 Bloodhound 頂列與 Pointer 語言切換器規範：
Modeled on Bloodhound's primary-color header and Pointer's segmented locale switcher:
- **外框與色彩 / Shell & Color**：`64px` 黏性頂列（`.site-header`），採用主色 `--color-brand-primary`（`#3654ad`）底色與 `#ffffff` 文字；品牌標誌 `mark.svg` 以白底內距外框（`background: #ffffff; padding: 2px; border-radius: 12px;`）與主色頂列保持清晰對比。
- **導覽連結 / Nav Links**：每個 `<nav>` 文字連結（`Core Value` / `核心價值`、`UI Preview` / `介面預覽`、`Workflow` / `三聯單流程`、`Quick Start` / `快速開始`）前方皆配置 18–20px inline SVG 線條圖示（`aria-hidden="true"`）。
- **右側控制區 / Right Controls**：依序配置 `EN` / `繁中` 分段切換器（`role="group"`、`aria-pressed`）、`Live Demo`（`./demo/`，`data-nav-demo="true"`）與 `GitHub`（`https://github.com/kywk/whippet`）。
- **行動版抽屜 / Mobile Drawer (`<= 960px`)**：切換按鈕 `#nav-toggle`（`aria-expanded`、`aria-controls="site-menu"`）開啟可存取的下拉抽屜，支援點擊錨點、外部點擊與 `Escape` 關閉並將焦點還原至切換按鈕；桌面 `1440×900` 與行動 `390×844` 皆不可發生橫向溢位。

### 3. 五段式章節順序與使用者導向文案 / Section Order & User-Oriented Copy
`<main>` 內嚴格維持以下五段順序，文案以使用者情境為核心並保持簡潔入門：
1. **Hero (`#top`)**：價值主張標題、簡明使用者情境說明、`Live Demo` 與預覽行動呼籲、關鍵摘要與品牌插畫 `login-art.webp`。
2. **Core Value (`#core-value`)**：**先陳述目前 QA 與團隊痛點**（腳本脆弱、AI 猜測或改寫預期、帳密與模型依賴風險），**再說明 Whippet 解法**（對話時間軸、Server 真實 Run 證據綁定、人工簽收與離線 Worker 重跑）。
3. **UI / UX Preview (`#workbench`)**：以 Whippet 實作色票（深靛藍 `--rail` `#182b56`、黃／藍／粉三聯單、檢視面板）打造的嵌入式互動工作台，並附 `Live Demo` 入口。
4. **Project-Specific (`#workflow`, `#principles`, `#architecture`)**：三聯複寫單過站流程、六項不可破壞的平台規則、控制面／執行面元件與三種 AI 撰稿來源。
5. **Quick Start (`#quickstart`)**：精簡的三步驟本機 Docker Compose 體驗指南與連結，進階設定引導至 `deploy/README.md` 與 `SPEC.md`。

### 4. 零外部 CDN 與合成 Live Demo / Zero-CDN Assets & Synthetic Live Demo
- **字體與腳本 / Typography & Scripts**：禁用任何外部 CDN（不得載入 Google Fonts 或第三方 unpkg/jsdelivr polyfill）；統一使用本機／系統字體堆疊 `"Inter", "Noto Sans TC", "PingFang TC", "Microsoft JhengHei", system-ui, sans-serif` 與 `ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace`。
- **合成 Live Demo 與多角色登入 / Synthetic Live Demo & Role Login**：`./demo/` 由隔離入口 `apps/web/demo.html`、`apps/web/src/demoMain.tsx` 與 `apps/web/src/demoApi.ts` 建置而成（不更動 `App.tsx` 等核心產品頁）。未登入時 `demoApi.getMe()` 回傳 `401 ApiError`，使登入頁直接顯示 `<select id="dev-identity">` 供選擇 `QA User`、`Workspace Admin`、`Site Manager` 或 `Super Admin`，登入後進入合成工作區。

### 5. 跨專案同步規範 / Cross-Project Synchronization
- **跨專案同步要求**：本專案屬於產品線設計聯動範圍。凡涉及**重大設計變更**（字體、間距、語意色票、頂部導覽／側欄版型、登入框架或共用元件規範），**必須同步更新並驗證全線七個關聯專案**：`airedale`（含 Collie）、`bloodhound`、`charlotte`、`corgi`、`husky`、`pointer`、`whippet`。
- **Cross-Project Sync Requirement**: Major design changes (typography, spacing, semantic colors, navbar/sidebar shell patterns, login framework, or shared components) **MUST be synchronized across all seven related projects**: `airedale` (incl. Collie), `bloodhound`, `charlotte`, `corgi`, `husky`, `pointer`, and `whippet`.

## 變更與驗收

1. 設計版本採 SemVer：破壞既有使用方式升主版，相容新增升次版，視覺或互動修正升修訂版。
2. 變更共用樣式時核對全產品；變更側欄斷點、收合或焦點時，一併核對全站管理；變更官網或共用設計系統時，依跨專案規則同步七個關聯專案。
3. 在 `apps/web` 執行 `npm test`（`npm run typecheck && npm run build` 與無障礙檢查），並執行 `node scripts/site/build.mjs` 驗證官網與合成 `./demo/` 組裝；可用 `node apps/web/scripts/run-checks.mjs site-locale` 單獨驗證切換語系及重設流程（先建置 Web 並備妥 Playwright）。

### 版本紀錄

- **1.2.1**：修正官網互動預覽切換語系時的狀態遺失。
- **1.2.0**：新增中英雙語「官網設計規範 / Website Design Specification」（主色頂列導覽、Pointer 風格 `EN`/`繁中` 切換、五段式使用者導向章節、零 CDN 字體、合成 `./demo/` 多角色登入入口），並明定重大設計變更須跨七個關聯專案同步。
- **1.1.0**：新增可分享網址、上一頁／下一頁、頁面標題與 `⌘K` 搜尋；統一時間格式；移除說明區漸層與巢狀卡片；側欄篩選在收合過場時維持可點尺寸。
- **1.0.0**：側欄版型、55/45 登入與三聯單進度。
