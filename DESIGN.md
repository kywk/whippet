---
name: Whippet
design-version: 1.7.1
navigation-pattern: sidebar
description: QA 團隊以對話建立、驗證並發佈 Playwright 測試的工作台，介面提供繁體中文與英文。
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
  dark-primary: "#a3b5f3"
  dark-primary-hover: "#bfcbf7"
  dark-primary-active: "#d1daf9"
  dark-rail-background: "#111a2e"
  dark-rail-hover: "#1b2947"
  dark-rail-selected: "#2a3a5c"
  dark-ground: "#11161b"
  dark-surface: "#1a2128"
  dark-subtle: "#303948"
  dark-line: "#2d3741"
  dark-ink: "#e4eaf0"
  dark-muted: "#a4b1be"
  dark-field-border: "#6c7c8c"
  dark-focus: "#7db4f5"
  dark-ok: "#74d3a9"
  dark-ok-bg: "#17342a"
  dark-run: "#efbb70"
  dark-run-bg: "#3b2e19"
  dark-bad: "#f5a5b2"
  dark-bad-bg: "#43242c"
typography:
  sans: "Inter, Noto Sans TC, PingFang TC, Microsoft JhengHei, system-ui, sans-serif"
  mono: "JetBrains Mono, SFMono-Regular, Menlo, Consolas, ui-monospace, monospace"
  page-title: "24px / 1.35 / 700"
  section-title: "18px / 1.4 / 700"
  card-title: "15px / 1.45 / 700"
  body: "14px / 1.6 / 400"
  button: "13px / 1.4 / 600"
  label: "12px / 1.5 / 600"
rounded:
  sm: "8px"
  md: "12px"
  lg: "12px"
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

> **共用設計以 [DogStack](https://github.com/kywk/DogStack) 為準。** 任何介面、版型或樣式工作開始前，必須先讀 DogStack 的 [DESIGN.md](https://github.com/kywk/DogStack/blob/main/DESIGN.md)（本機位於 `~/workspace/DogStack`）。嚴格共用層與本檔衝突時，以 DogStack 為準。本專案的 `apps/web/src/dogstack.css` 由 DogStack 同步，禁止直接修改；共用元件的異動先改 DogStack，再同步回來。主色由本專案的 `--color-brand-*` 覆寫。

本檔只寫 Whippet 自己的規則與保留差異。實作在 `apps/web/src/styles.css` 的 `:root`，兩者必須同步；`check-workspace-overview.mjs` 會比對上方淺色與深色（`dark-*`）色票、圓角與版面尺寸。`.impeccable/` 是早期設計工具的紀錄，數值與本檔不同時以本檔為準。產品目的與原則見 [PRODUCT.md](PRODUCT.md)，用語見 [GLOSSARY.md](GLOSSARY.md)。

## 設計主張

每次 AI 工作都像一件有追蹤單的包裹：QA 說明要驗證的流程，看著工作依「改稿 → 驗證 → 摘要 → 發佈」過站，核對證據後親自簽收。介面結合快遞追蹤與三聯複寫單，用在白底的安靜工作桌上，旁邊是深靛藍導覽列。

- **對話是主線。** 腳本變更、驗證與報告都以對話中的單據呈現，不另開流程。
- **離開不等於中斷。** AI 在背景執行，換頁不詢問；回來時由未讀提示帶回結果。
- **證據勝過文字。** 「已通過」必須能連到真實 Run。發佈是最後一個明確的人工動作。
- **工程師入口存在但不搶主流程。** 腳本編輯收在進階入口。

不採用：在淺色主題中使用深色 IDE 外觀、仿紙材質、裝飾漸層、導覽時的阻擋式警告、清單列的彩色側邊條。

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

### 深色主題

- 載入、切換與深色底盤依 DogStack。顏色一律在 `:root` 以 `light-dark()` 寫一次，不另建深色樣式檔，元件內不判斷主題。
- 深色主色是 `dark-primary`，實心按鈕上的文字用 `--ds-on-accent`。底色、文字與分隔線引用 `--ds-dark-*`。
- 側欄保留靛藍，壓得比面板更暗，右側加 1px 分隔線。
- 使用者訊息泡泡在深色改用主色淡底，整段文字不放在亮色塊上。程式碼與差異檢視用 `--code-ground`，新增與刪除列分別用深綠、深紅底。
- 三聯單上緣色、即時監看畫面、頭像、登入插畫與外部測試報告保留原色。登入插畫在兩種主題都放在同一塊淺底，搭配深色文字，不使用混色。
- 主題選項放在側欄「更多功能」與登入頁右上角「顯示設定」，兩處共用 `DisplayPreferences.tsx`。語言選項是同一元件的下一列。
- 官網維持淺色，內嵌 Demo 以 `?theme=light` 固定。`scripts/site/check-theme.mjs` 檢查切換、記住選擇、跟隨系統與深色對比。

### 介面語言

- 語言狀態只讀寫 `window.dogstackLocale`，預設繁體中文。切換後立即重繪，選單保持開啟，不重新載入，也不清除輸入。
- 介面文字放在 `apps/web/src/locales/<語言標籤>/<功能>.json`，`manifest.json` 登記語言、預設語言與 Server 語言。各語言的檔案、鍵與參數相同。元件以 `t('功能.名稱')` 取用，不在模組載入時存成常數。
- 預設語言隨主程式載入，其他語言選用時才下載。下載失敗時畫面留在原語言，提示並可重試。
- 新增語言：複製一個語言資料夾並翻譯，補上 `server.json`，在 `manifest.json` 登記，更新 `index.html` 與 `demo.html` 的 `data-locales`，並在 `contracts/testdata/repair-prompts.json` 加入該語言的修正提示。程式不得判斷特定語言。語言超過三種時選單改為下拉。
- `dogstack-i18n.js`、`dogstack-i18n.d.ts` 與 `scripts/dogstack-i18n-check.mjs` 由 DogStack 同步，不在本專案修改。
- 測試名稱與步驟、對話、AI 回覆、報告、腳本、日誌與代號維持原文。譯文不可當成值或判斷條件。
- Server 句子附代碼與參數，清單在 [`contracts/server-codes.json`](contracts/server-codes.json)，譯文在各語言的 `server.json`。中文介面顯示 Server 原文，其他語言依代碼顯示。舊資料、未知代碼與外部系統訊息顯示原文。
- 對話內文以 `noticed()` 逐句替換平台句子，AI 回覆與使用者內容逐字保留。流程以代碼判斷，不比對句子。
- 「請 AI 排查並修正」依介面語言送出，各語言的句子須與中文得到相同分類。未填名稱時，中文由 Server 命名，其他語言由畫面送出該語言的預設名稱。
- 英文用句首大寫，按鈕以動詞開頭，產品用語依 [GLOSSARY.md](GLOSSARY.md) 的英文名稱。側欄狀態篩選用 Running，避免窄欄折行。
- 日期、數字與單複數依介面語言顯示，時間一律 24 小時制。語音輸入的辨識語言跟隨介面語言。
- `scripts/site/check-language.mjs` 逐頁檢查英文模式的殘留中文、截斷與溢位，`npm run check:locales` 檢查各語言完整並涵蓋全部 Server 代碼，`check-added-language.mjs` 以臨時語言驗證新增流程。

## 字體

字級、字重與行高依 DogStack。Whippet 另有：

- `mono` 只用於腳本、差異、識別碼、revision 數字與站點時間。中英混排的句子不用等寬字。
- 時間一律 24 小時制，由 `time.ts` 產生：明細 `2026/12/22 00:05:09`、跨年清單 `2026/12/22 00:05`、側欄 `12/22 00:05`、對話與站點 `00:05:09`。無法解析時顯示「時間未知」。

## 形狀、間距與層次

- 桌面內容外距 24px。檢視面板與卡片內的子段落用水平線分隔。
- 靜止的內容只用 1px 邊框。陰影留給對話輸入框、選單、通知、抽屜與對話框，一律中性色。
- 圖示為 20×20 viewBox、1.6px 線條，預設 18px，收合側欄 22px。側欄開關另見導覽。

## 保留差異

| 項目 | 理由 |
| --- | --- |
| 對話、三聯單（圓角 10px 與 3px 上緣色）、輸入框（圓角 14px）、使用者訊息泡泡 | 測試製作流程專屬，單據類型靠上緣色辨識 |
| 程式碼、差異檢視、測試軌跡、側欄測試清單 | 產品專屬，共用元件沒有相同用途 |
| 測試計畫的按鈕高 44px | 對話中的關鍵決定，避免誤按 |
| 登入控制項高 48px、側欄搜尋列高 44px | 登入框架與側欄骨架沿用全線現行尺寸 |
| 標題列的分頁緊貼內容，檢視面板分頁列高 46px | 編輯畫面固定滿版，分頁線同時是對話與面板的上緣 |
| 執行紀錄表格與首頁清單貼齊面板邊緣 | 資料表需要完整欄寬 |
| 側欄標籤篩選使用 `.ds-native` | 透明 `select` 疊在圖示上，外觀由圖示提供 |

## 版面

```text
┌ 側欄 248 ─┬ 頂列 64：側欄開關 · 工作區名稱 ──────────────┐
│ Logo      ├ 測試標題 · 狀態 · 主動作 ／ 分頁〔概覽｜調整測試〕┤
│ 搜尋 ⌘K   │ 概覽：說明與執行歷史 ｜ 標籤與版本 320       │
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
| ≤680px | 標題、動作與分頁依序分行；輸入框的語音、提示與送出維持同一列 |
| ≤355px | 主要動作各占一列 |

工作區首頁最寬 1280px：四格指標，其下為近期正式執行（1.7fr）與驗測範圍（1fr）。首頁與概覽依**容器**寬度改排，因此側欄收合時也正確。並排卡片用同一組內距，手機內距只在整個首頁變窄時套用。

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

**側欄。** 工作區與全站管理共用 `Rail.tsx`。原始產品、完整 Demo 與官網內嵌預覽使用相同的產品側欄。

- 桌面頂列高 64px，第一個控制項距側欄右緣 20px，垂直置中。開關 36×36px，表面底色、1px 分隔線色框、8px 圓角。保留鍵盤焦點框。採用 Pointer 原版 22×22px SVG，`viewBox="0 0 24 24"`，無填色，`currentColor` 線寬 1.8、圓端圓角。展開時顯示左箭頭 `panel-close`（收合左側欄），收合時顯示右箭頭 `panel-open`（展開左側欄）。按鈕可讀名稱與 `aria-expanded` 隨狀態同步。
- 品牌圖直接顯示 SVG 的品牌底色，不加白底、邊框或外圈陰影。保留鍵盤焦點環。收合時品牌、導覽及底部動作保留圖示、可讀名稱與目前位置，滑鼠停留或鍵盤聚焦顯示提示。
- 「更多功能」外觀比照 DogStack 下拉清單，與觸發鈕左緣對齊，展開與手機抽屜兩側各內縮 14px（248px 側欄內寬 220px）。收合時在圖示右側開啟，寬度上限 288px。選單限制在視窗內，長內容可捲動，點擊外部或按 Escape 關閉。

- 搜尋框提示文字為「搜尋」，與 `⌘K` 並列時不可截斷，可讀名稱維持「搜尋測試」。
- 目前位置使用半透明白底，不加外框。
- 案例清單提供搜尋、標籤、狀態（全部、進行中、未通過、未讀）與每頁 40 筆分頁。每列顯示名稱、文字狀態、四段進度；有未讀結果時顯示黃色鈴鐺。
- `⌘K`／`Ctrl+K` 從任何狀態展開側欄並聚焦搜尋；Enter 開啟第一筆符合的測試，中文選字中的 Enter 不觸發。
- 收合時保留「測試案例」「共用步驟庫」「已封存測試」入口，hover 與鍵盤焦點都顯示完整名稱。
- 「更多功能」依權限列出工作區、測試資產、管理、通知與帳號。Esc 先關選單，再關抽屜，焦點回到開啟的按鈕。

**登入。** 左 55% 為淡品牌底、插畫與定位，右 45% 為白底表單（最寬 400px、控制項高 48px）。≤800px 改上下排列，高度不足時優先顯示表單。

## 元件

頁首、分頁、面板、詳情、屬性、狀態與下拉選單使用 DogStack 的 `ds-` 元件。按鈕、通知、載入與表格來自 `@agent-gateway/ui`（`apps/web/vendor/`），產品樣式在 `styles.css` 覆寫。

| 元件 | 規格 |
| --- | --- |
| 按鈕 | 主要、次要（外框）、安靜（無框）、危險（紅框，hover 轉實心）。顏色過場 150ms，不縮放 |
| 測試標籤 | 灰底小標籤 `#名稱`，不使用主色。建議標籤為細框，前置加號圖示 |
| 輸入框 | `surface` 底，`field-border` 邊 |
| 表格 | 列高至少 40px，水平線分隔，長識別碼可換行 |
| 對話框 | 最高 `90dvh`，內容自行捲動。破壞性動作寫明對象與後果 |
| 背景完成通知 | 右上角，約 3 秒消失；側欄未讀鈴鐺保留到使用者查看 |
| 錯誤 | 出現在發生處，說明原因並提供原有的重試動作 |

**對話。** 使用者訊息靠右、`primary` 底；AI 回覆靠左、無外框。輸入框固定在底部，AI 執行中仍可打字，Enter 送出、Shift+Enter 換行。未送出的文字存在瀏覽器。

**追蹤單（黃）。** 四站直列，各有完成、進行中、失敗或等待的節點、說明與時間；下方是目前可做的一個主要動作。

**腳本變更（藍）。** 可收合的行差異與 `+N −M` 計數。套用候選腳本不會覆蓋未儲存的手動內容。

**驗證（粉）。** 狀態、報告連結與可展開的錯誤內容。

**測試分頁。** 概覽與調整測試。方向鍵只移動焦點，Enter 才開啟，因為調整已發佈的測試要先確認。

**檢視面板。** 四個分頁：腳本、驗證與發佈、紀錄與畫面、背景。方向鍵、Home 與 End 直接切換，切換時保留未儲存內容。發佈條件逐項列出，全部成立才啟用「確認發佈」。

**共用步驟庫。** 每筆列出中文類型、名稱、說明與引用它的測試，點測試名稱即可開啟。slug 用等寬字，識別碼與函式簽章收在「進階資訊」。

## 動態與無障礙

- 目標為 WCAG 2.2 AA。側欄內的焦點框改用淺色。
- 換頁後焦點移到頁面標題供朗讀，標題不畫焦點框，焦點框只用於可操作的元件。
- 介面閒置時預先載入測試畫面，首次開啟測試不需等待下載。
- 關閉的抽屜與選單不可取得焦點。提供「跳至主要內容」。
- 版面過場 180ms，顏色 140–150ms，只用 ease-out。`prefers-reduced-motion` 時全部停用。
- 支援 200% 放大與低高度視窗。

## 品牌素材

`apps/web/src/assets/brand/` 內的 `hero.webp` 用於登入插畫，由 README 的 HERO 圖縮製並把近白底清成純白，`mark.svg` 用於側欄與 favicon。不可變形或裁切。

## 官網設計規範 / Website Design Specification

官網原始碼位於 `apps/site/`，並由 `scripts/site/build.mjs` 將靜態官網、品牌素材與合成資料展示版（`apps/web/demo.html` 經 `apps/web/vite.demo.config.ts` 建置至 `_site/demo/`）一併組裝輸出；GitHub Pages 流程定義於 `.github/workflows/pages.yml`。

The official homepage lives in `apps/site/` and is assembled by `scripts/site/build.mjs` alongside the static synthetic-data demo (`apps/web/demo.html` built via `apps/web/vite.demo.config.ts` into `_site/demo/`).

### 官網共用版心 / Shared website frame v1

- 七站共用同一份 `frame.css`，最後載入。頂列、首屏、各節（含預覽）及頁尾各使用一層 `.site-frame`，背景可滿版。以可用頁寬減 48px，上限 1280px，水平置中，不再加左右內距。1440px 時左右界為 80 / 1360，1280px 時為 24 / 1256。
- 頂列高 64px，34px 品牌圖靠左，導覽與品牌間隔 24px，操作列靠右。低於 1280px 改為右側選單。首屏欄寬 11:9，間隔 48px，900px 以下含 900px 改單欄。產品預覽內部保留原生版型。
- Load the identical frame.css last across all seven sites. Use one centered frame per header, hero, section, preview and footer. Cap content at 1280px with 24px minimum gutters. Align the brand left and controls right in a 64px bar. Collapse navigation below 1280px and stack the 11:9 hero at 900px or narrower. Keep product layouts inside previews.

### 官網文字渲染 / Website text rendering

七站沿用 Husky 的原生文字渲染。共用 frame.css 管理字型、合成字重、平滑方式、字距與行高。品牌 20px/700、字距 -0.025em，導覽和操作連結 14px/600，語系 12px/600，行高均為 1.6。導覽圖示 18px，操作列高 36px，語系按鈕高 30px。不得在個站另設字型平滑或合成策略。驗收須比對最終渲染和相同文字的筆畫。
Use native rasterization and the shared frame.css typography across all seven sites. Check rendered glyphs and computed styles in both languages, including navigation and controls.

### 官網排版與預覽 / Website typography and preview

官網共用規格（產品工作台及其預覽內容沿用產品規格）。Shared website rules. Product screens retain their own typography.

- 頂列 / Header: 64px. Mark 34×34px, radius 10px, shadow `0 0 0 1.5px rgb(255 255 255 / 0.70)`, no padding, background or version badge. Brand 20px/700, gap 10px.
- 內文 / Main content: centered, max-width 1280px, 24px minimum gutter per side.
- 字型 / Fonts: `"Inter", "Noto Sans TC", "PingFang TC", "Microsoft JhengHei", system-ui, sans-serif`. Code: `ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace`. Local fonts only. Root 100% (16px default).
- 正文 / Body: 14px/1.6, weight 400. H1: `clamp(1.75rem, 1.2rem + 2vw, 2.65rem)`/1.24, 700, tracking -0.025em. Lead: 0.98rem/1.75, 400. H2: `clamp(1.3rem, 1.05rem + 0.9vw, 1.7rem)`/1.32, 700, tracking -0.02em. H3: 16px/1.4, 700.
- 導覽與按鈕 / Nav and actions: 14px/600. Language switch: 12px/600. Caption 12px/400. Code 13px/1.6.
- 功能分頁 / Feature tabs: horizontal scrolling, 0.35rem gap, 44px minimum height, 0.55rem 0.95rem padding, 0.9rem/600, 3px brand underline on selection. Arrow keys, Home/End and visible focus. Synthetic data only.

### 1. 雙語範圍與語系切換 / Bilingual Scope & Language Switching
- **預設語系 / Default Locale**：官網預設以英文（`<html lang="en">`）載入；所有頁面章節、導覽列、功能分頁與頁尾均支援透過頂列 `EN` / `繁中` 分段切換器即時切換為繁體中文（`zh-TW` / `<html lang="zh-TW">`）。
- **預覽狀態 / Preview State**：切換或重選語系只更新官網文案與預覽標題，保留目前分頁，內嵌 Demo 同步換成相同語言，不重新載入。案例、對話、未送出草稿、簽收、發佈結果與搜尋條件均保留。 / Switching or reselecting a language updates the embedded Demo language and keeps the active tab and live Demo state intact.
- **語言包 / Language packs**：文案在 `apps/site/locales/`，格式與產品相同，切換鈕由 `manifest.json` 產生。指向有中英兩版文件的連結放在 `link.json`，以 `data-i18n-href` 隨語言切換。載入失敗時留在原語言並提示重試。 / Copy lives in `apps/site/locales/` in the same format as the product. The switcher is built from `manifest.json`. Links to documents with both versions live in `link.json` and follow the language through `data-i18n-href`.
- **適用範圍 / Scope**：本節規範官網（`apps/site/`）。產品與 Demo 的語言規則見「介面語言」；Demo 的合成資料維持中文。

### 2. 頂部導覽列契約 / Top Navigation Bar Contract
比照 Bloodhound 頂列與 Pointer 語言切換器規範：
Modeled on Bloodhound's primary-color header and Pointer's segmented locale switcher:
- **外框與色彩 / Shell & Color**：`64px` 黏性頂列（`.site-header`），採用主色 `--color-brand-primary`（`#3654ad`）底色與 `#ffffff` 文字；品牌標誌 `mark.svg` 依共用規格使用白色細框陰影，不加底色、內距或版本。
- **導覽連結 / Nav Links**：每個 `<nav>` 文字連結（`Core Value` / `核心價值`、`UI Preview` / `介面預覽`、`Workflow` / `三聯單流程`、`Quick Start` / `快速開始`）前方皆配置 18px inline SVG 線條圖示（`aria-hidden="true"`）。
- **右側控制區 / Right Controls**：依序配置 `EN` / `繁中` 分段切換器（`role="group"`、`aria-pressed`）、`Live Demo`（`./demo/`，`data-nav-demo="true"`）與 `GitHub`（`https://github.com/kywk/whippet`）。
- **行動版抽屜 / Mobile Drawer (`< 1280px`)**：切換按鈕 `#nav-toggle`（`aria-expanded`、`aria-controls="site-menu site-actions"`）開啟可存取的下拉抽屜，支援點擊錨點、外部點擊與 `Escape` 關閉並將焦點還原至切換按鈕；桌面 `1440×900` 與行動 `390×844` 皆不可發生橫向溢位。

### 3. 首頁閱讀順序 / Homepage reading order

英文初始 HTML 與語系字典一致。切換語系時保留已展開的內容。

Initial HTML matches the English dictionary. Changing language preserves open disclosures.

| 區段 / Section | 繁體中文 | English |
| --- | --- | --- |
| `#top` | 短標題說明可重跑的 Playwright 測試，一句交代如何產生與實測。保留品牌插畫，主按鈕開啟 Demo，次按鈕前往預覽。 | Lead with reusable Playwright tests and one sentence on drafting and verification. Keep the brand illustration, primary Demo link and secondary preview link. |
| `#core-value` | 以折扣碼結帳為例，最多三點說明預期金額、核對結果與重跑。 | Use up to three points to show the expected checkout total, review and reruns. |
| `#workbench` | 以分頁直接開啟 Demo 的測試編輯器、工作區與共用步驟庫，保留完整 Demo 入口。標明合成資料。 | Tabs open the interactive test, workspace and module library views with synthetic data. Keep the full Demo link. |
| `#workflow` | 三聯單、發佈條件（`#principles`）與自架架構（`#architecture`）用原生 `details`，預設收合。 | Use closed native disclosures for the three slips, publication requirements and self-hosted architecture. |
| `#quickstart` | 提供可複製的 Docker Compose 指令、登入與範例執行步驟。部署指南只放在此區。 | Provide copyable Docker Compose commands, sign-in and sample run instructions, and a single deployment guide link here. |

### 4. 零外部 CDN 與合成 Live Demo / Zero-CDN Assets & Synthetic Live Demo
- **字體與腳本 / Typography & Scripts**：禁用任何外部 CDN（不得載入 Google Fonts 或第三方 unpkg/jsdelivr polyfill）；統一使用本機／系統字體堆疊 `"Inter", "Noto Sans TC", "PingFang TC", "Microsoft JhengHei", system-ui, sans-serif` 與 `ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace`。
- **合成 Live Demo 與多角色登入 / Synthetic Live Demo & Role Login**：`./demo/` 由隔離入口 `apps/web/demo.html`、`apps/web/src/demoMain.tsx` 與 `apps/web/src/demoApi.ts` 建置而成（不更動 `App.tsx` 等核心產品頁）。官網 iframe 以合成 QA 身分直接開啟指定功能，不讀寫完整 Demo 的登入狀態。完整 Demo 未登入時 `demoApi.getMe()` 回傳 `401 ApiError`，使登入頁直接顯示 `<select id="dev-identity">` 供選擇 `QA User`、`Workspace Admin`、`Site Manager` 或 `Super Admin`，登入後進入合成工作區。

### 5. 跨專案同步規範 / Cross-Project Synchronization
- **跨專案同步要求**：本專案屬於產品線設計聯動範圍。凡涉及**重大設計變更**（字體、間距、語意色票、頂部導覽／側欄版型、登入框架或共用元件規範），**必須同步更新並驗證全線七個關聯專案**：`airedale`（含 Collie）、`bloodhound`、`charlotte`、`corgi`、`husky`、`pointer`、`whippet`。
- **Cross-Project Sync Requirement**: Major design changes (typography, spacing, semantic colors, navbar/sidebar shell patterns, login framework, or shared components) **MUST be synchronized across all seven related projects**: `airedale` (incl. Collie), `bloodhound`, `charlotte`, `corgi`, `husky`, `pointer`, and `whippet`.

## 變更與驗收

1. 設計版本採 SemVer：破壞既有使用方式升主版，相容新增升次版，視覺或互動修正升修訂版。
2. 變更共用樣式時核對全產品；變更側欄斷點、收合或焦點時，一併核對全站管理；變更官網或共用設計系統時，依跨專案規則同步七個關聯專案。
3. 在 `apps/web` 執行 `npm test`（`npm run typecheck && npm run build` 與無障礙檢查），並執行 `node scripts/site/build.mjs` 驗證官網與合成 `./demo/` 組裝。備妥 Web 建置與 Playwright 後，可單獨執行 `node apps/web/scripts/run-checks.mjs site-locale`，自動組裝官網並驗證語系切換。

### 版本紀錄

- **1.7.1**：官網指向有中英兩版文件的連結隨語言切換。視覺不變。
- **1.7.0**：介面文字改為 JSON 語言包，新增語言不需改程式。Server 句子附代碼，英文介面顯示譯文。登入插畫改用 README 的 HERO 圖，兩種主題同為淺底深字。中文文案不變。
- **1.6.0**：新增英文介面，登入頁與側欄選單提供語言切換，官網內嵌 Demo 跟隨官網語言。側欄選單的高度上限由 520px 改為 610px，以容納語言列。中文文案不變。
- **1.5.0**：新增深色主題，可跟隨系統或自行選擇，登入頁與側欄選單提供切換。淺色外觀不變。
- **1.4.0**：改用 DogStack 1.1.0。測試標題、分頁、面板、狀態與下拉選單換成共用元件，字級與圓角收斂，移除彩色膠囊、左側色條、有色陰影與卡片套卡片。
- **1.3.5**：介面統一使用「工作區」與「共用步驟」，共用步驟可連到引用的測試，修正桌面並排卡片內距、標題焦點框與搜尋提示截斷。
- **1.3.4**：產品與 Demo 的側欄開關恢復 Pointer 雙態箭頭，保留原有按鈕尺寸與位置。
- **1.3.3**：移除產品品牌圖白框，對齊側欄選單、首頁位置提示與矮視窗頂列。
- **1.3.2**：官網導覽與控制項採用共用原生文字渲染。 / Use native text rendering for website navigation and controls.
- **1.3.1**：套用官網共用版心與行動選單斷點。 / Align the website frame and mobile menu breakpoint.
- **1.3.0**：統一官網排版，加入可直接操作的 Demo 功能分頁。 / Align website typography and add interactive Demo tabs.
- **1.2.1**：修正官網互動預覽切換語系時的狀態遺失。精簡雙語官網首屏與結帳範例，流程與架構改為按需展開。 / Preserve preview state on locale changes. Shorten the bilingual homepage and show workflow and architecture details on demand.
- **1.2.0**：新增中英雙語「官網設計規範 / Website Design Specification」（主色頂列導覽、Pointer 風格 `EN`/`繁中` 切換、五段式使用者導向章節、零 CDN 字體、合成 `./demo/` 多角色登入入口），並明定重大設計變更須跨七個關聯專案同步。
- **1.1.0**：新增可分享網址、上一頁／下一頁、頁面標題與 `⌘K` 搜尋；統一時間格式；移除說明區漸層與巢狀卡片；側欄篩選在收合過場時維持可點尺寸。
- **1.0.0**：側欄版型、55/45 登入與三聯單進度。
