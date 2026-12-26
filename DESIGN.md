---
name: Whippet
design-version: 1.0.0
navigation-pattern: sidebar
description: Carbonless-slip courier-tracking studio for QA teams authoring and verifying Playwright workflows in Traditional Chinese.
colors:
  primary: "#3654AD"
  primary-hover: "#29438F"
  primary-active: "#12266e"
  rail-ink: "#182B56"
  rail-surface: "#233C67"
  rail-selected: "#344E7C"
  rail-foreground: "#eef2ff"
  rail-muted: "#C4D1EA"
  cool-ground: "#F5F7FA"
  paper-white: "#ffffff"
  subtle-wash: "#EFF1F8"
  line-rule: "#DFE5EC"
  ink-primary: "#1C293B"
  ink-muted: "#58677A"
  slip-yellow: "#f4d35e"
  slip-blue: "#6f9ceb"
  slip-pink: "#e88da3"
  status-ok: "#166d42"
  status-ok-bg: "#e6f5ec"
  status-run: "#965800"
  status-run-bg: "#fff4d6"
  status-bad: "#b3261e"
  status-bad-bg: "#fdecea"
typography:
  display:
    fontFamily: "Inter, \"Noto Sans TC\", \"PingFang TC\", \"Microsoft JhengHei\", -apple-system, BlinkMacSystemFont, \"Segoe UI\", sans-serif"
    fontSize: "1.75rem"
    fontWeight: 700
    lineHeight: 1.35
    letterSpacing: "-0.03em"
  headline:
    fontFamily: "Inter, \"Noto Sans TC\", \"PingFang TC\", \"Microsoft JhengHei\", -apple-system, BlinkMacSystemFont, \"Segoe UI\", sans-serif"
    fontSize: "1.5rem"
    fontWeight: 700
    lineHeight: 1.35
    letterSpacing: "-0.02em"
  title:
    fontFamily: "Inter, \"Noto Sans TC\", \"PingFang TC\", \"Microsoft JhengHei\", -apple-system, BlinkMacSystemFont, \"Segoe UI\", sans-serif"
    fontSize: "0.92rem"
    fontWeight: 700
    lineHeight: 1.45
    letterSpacing: "0em"
  body:
    fontFamily: "Inter, \"Noto Sans TC\", \"PingFang TC\", \"Microsoft JhengHei\", -apple-system, BlinkMacSystemFont, \"Segoe UI\", sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: 1.65
    letterSpacing: "0em"
  label:
    fontFamily: "Inter, \"Noto Sans TC\", \"PingFang TC\", \"Microsoft JhengHei\", -apple-system, BlinkMacSystemFont, \"Segoe UI\", sans-serif"
    fontSize: "0.75rem"
    fontWeight: 600
    lineHeight: 1.4
    letterSpacing: "0.02em"
  mono:
    fontFamily: "\"JetBrains Mono\", \"SFMono-Regular\", Menlo, Consolas, ui-monospace, monospace"
    fontSize: "0.76rem"
    fontWeight: 400
    lineHeight: 1.65
    letterSpacing: "0em"
rounded:
  xs: "2px"
  sm: "6px"
  md: "8px"
  lg: "12px"
  xl: "14px"
  pill: "999px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "18px"
  xl: "24px"
components:
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.paper-white}"
    typography: "{typography.title}"
    rounded: "{rounded.md}"
    padding: "7px 14px"
    height: "36px"
  button-primary-hover:
    backgroundColor: "{colors.primary-hover}"
  button-secondary:
    backgroundColor: "{colors.paper-white}"
    textColor: "{colors.ink-primary}"
    typography: "{typography.title}"
    rounded: "{rounded.md}"
    padding: "7px 14px"
    height: "36px"
  button-danger-outline:
    backgroundColor: "{colors.paper-white}"
    textColor: "{colors.status-bad}"
    typography: "{typography.title}"
    rounded: "{rounded.md}"
    padding: "7px 14px"
    height: "36px"
  chip-neutral:
    backgroundColor: "{colors.subtle-wash}"
    textColor: "{colors.ink-muted}"
    typography: "{typography.label}"
    rounded: "{rounded.pill}"
    padding: "2px 9px"
  composer-shell:
    backgroundColor: "{colors.paper-white}"
    textColor: "{colors.ink-primary}"
    rounded: "{rounded.xl}"
    padding: "10px 12px 8px"
  triplicate-slip:
    backgroundColor: "{colors.paper-white}"
    textColor: "{colors.ink-primary}"
    rounded: "{rounded.lg}"
    padding: "12px 14px"
---

# Design System: Whippet

## 1.0.0 介面規範

Whippet 是 QA 團隊的自動化測試工作台。使用者透過對話改稿，確認驗證結果與摘要後才發佈。沿用下方三聯單視覺與四站進度，狀態、未讀、需確認及失敗原因都要有文字，保留正式驗證與人工確認門檻。

### 品牌與密度

- `apps/web/src/assets/brand/` 依來源共用檔案。完整 logo 與 login-art 都使用原有 `login-art.webp`，mark 與 favicon 都使用 `mark.svg`。側欄使用圖記與 Whippet 字樣，產品圖不可變形或裁切。
- `apps/web/src/styles.css` 的 `--color-brand-primary`、`--color-brand-hover`、`--color-brand-subtle` 分別為 #3654AD、#29438F、#EFF1F8。深色導覽由品牌色 34% 與 #091629 混合。沿用共用 UI 的成功、進行中、錯誤色及三聯單提示色。
- `--color-surface` #FFF、`--color-background` #F5F7FA、`--color-text-primary` #1C293B、`--color-text-secondary` #58677A、`--color-border` #DFE5EC。共用套件變數映射到這些色票。
- 使用本機 Inter、Noto Sans TC 和系統備援。標題、區塊、導覽、內文（`--font-size-body`）、分組依序 24、18、15、14、12px。線性圖示 20px，收合後 22px。以 `--spacing-unit` 4px 排版，桌面內容外距 24px，`--radius-sm/md/lg` 分別為 8、12、16px。
- 表格列與欄位基準 40px、按鈕 36px。測試篩選、對話操作及高風險確認保留 44px，方便觸控。對話框限制在視窗內，長內容局部捲動。完成通知右上顯示約 3 秒，未讀鈴鐺仍保留，錯誤就地說明及提供既有重試操作。

### 登入與導覽

- 登入採左 55% 淡品牌底、插畫、產品名與定位，右 45% 白底，表單最寬 400px，控制項高 48px。寬度 ≤800px 改上下排列，窄版高度 ≤680px 時優先顯示表單。沿用四個開發身分、管理金鑰與登入錯誤處理。
- 工作區與全站管理共用 `Rail.tsx`。頂列 `--header-height` 64px，最左可切換側欄。寬度 ≥1280px 預設展開（`--sidebar-width` 248px），961–1279px 預設收合（`--sidebar-collapsed-width` 68px），以 `whippet.railCollapsed.v1` 記憶明確偏好。≤960px 用獨立抽屜，不改偏好。
- Logo 回工作區首頁，按鈕名稱以 Whippet 開頭並保留工作區名稱。案例清單保留搜尋、標籤、狀態與分頁，收合時以單一入口展開並聚焦搜尋框，並提供共用步驟庫和封存快捷。左下「更多功能」向上開啟，收合時向右上開啟。依現有授權顯示工作區、測試資產、管理、通知、個人帳號與登出。管理頁另外保留快速返回與登出。
- 以 WCAG 2.2 AA 為目標，工作區側欄收合時，有管理測試權限者從首頁按 Tab 依序移至「測試案例」、「共用步驟庫」、「已封存測試」。焦點和滑鼠移入均顯示收合項目名稱，1024×450 時提示須完整顯示在側欄右側。Esc 先關閉彈出選單，再關閉抽屜。支援點外關閉及焦點回復，背景不得取得焦點。180ms 過場尊重 reduced motion。驗收涵蓋 200% 放大、窄版及低高度，頁面不橫向溢位。

### 驗收與聯動

在隔離環境建置 Web，使用合成 API 跑 `scripts/check-workspace-overview.mjs`、`scripts/check-test-history.mjs` 及 `scripts/check-chat-plan.mjs --workspace`。以 `WEB_URL` 指向本機預覽，`UI_SCREENS` 指向測試目錄，檢查登入與錯誤、首頁、權限、側欄、管理、案例、封存及對話流程。完整主流程使用 `check-qa-w206.mjs`，產物位置遵循驗證原則。

1. 色彩語意、字級、密度、共用元件與無障礙規則變更，核對全產品。
2. 側欄斷點、收合、選單與焦點調整，聯動同版型產品。
3. Whippet 的進度、腳本差異、對話與驗證回條只在本產品驗收。特例需在此記錄用途、理由與驗收方式。
4. 設計版本採 SemVer。破壞既有使用方式升主版，向下相容新增升次版，視覺或互動修正升修訂版。依影響範圍同步規格及回歸，保持產品權限與 API 契約。

## Overview

**Creative North Star: "The Carbonless Waybill"**

Whippet treats automated end-to-end testing like a courier dispatch desk paired with carbonless triplicate slips rather than a dark code IDE. QA specialists describe what they want checked in plain Traditional Chinese, watch live background progress pass cleanly from station to station, inspect human-readable receipts and rendered verification reports, and only ship a formal release once every dispatch gate is verified and explicitly confirmed.

The visual temperature pairs a deep carbon-ink navigation rail with a cool white working desk so eye-strain stays low across long triage sessions while every running, unread, passed, or blocked state reads at a glance. Semantic color is rationed like ink stamps on a paper waybill: clean hairlines, tabular numbers, and a strict separation between conversational QA work and advanced script overrides keep complexity tucked behind explicit doors.

Confirmed visual rejections include the legacy dark forest-green shell (`#285c46`), raw monospace IDE-first chrome, fake tactile bevels or physical-paper textures, modal blocking alerts on navigation, and colored vertical side stripes on list rows.

**Key Characteristics:**
- Deep indigo ink navigation rail anchoring a high-luminance cool studio workspace
- Carbonless triplicate top edges coding in-chat artifacts (`slip-yellow` trail, `slip-blue` script change, `slip-pink` verification)
- Four-station progress grammar (`改稿 → 驗證 → 摘要 → 發佈`) shared across mini rail bars, inline trail cards, and release review
- Monospace restricted strictly to Playwright script lines, diff blocks, timestamps, and identifiers; Traditional Chinese UI labels remain in clean humanist sans

## Colors

The palette contrasts authoritative carbon-blue ink against cool studio paper, holding warm yellow strictly for active attention and unread completion signals.

### Primary
- **Carbon Blue** (`primary`): Primary dispatch CTAs (confirming formal runs, submitting composer turns, confirming publication), active mode indicators, and interactive link accents, shifting to **Carbon Hover** (`primary-hover`) and **Carbon Active** (`primary-active`) on interaction.

### Secondary
- **Deep Dispatch Indigo** (`rail-ink`): Left navigation rail and responsive mobile drawer, stepped up cleanly to **Indigo Step** (`rail-surface`) on hover and **Indigo Active** (`rail-selected`) for selected test rows.

### Tertiary
- **Triplicate Slip Pigments** (`slip-yellow`, `slip-blue`, `slip-pink`): Three muted carbonless slip hues reserved strictly for artifact classification bars and unread/active station markers.

### Neutral
- **Cool Studio Desk** (`cool-ground`): Canvas behind the conversational timeline and overview grid.
- **Receipt Paper** (`paper-white`): Clean workspace headers, chat composer dock, inspection panels, and artifact slip bodies.
- **Tonal Wash & Hairlines** (`subtle-wash`, `line-rule`): Segmented mode tracks, hover washes, and single-pixel structural dividers replacing heavy card shadows.
- **Ink & Slate** (`ink-primary`, `ink-muted`): High-contrast dark indigo body ink and secondary metadata ink calibrated for ≥4.5:1 readability.
- **Operational Semantic Pairings** (`status-ok` / `status-ok-bg`, `status-run` / `status-run-bg`, `status-bad` / `status-bad-bg`): Verification pass badges, active running pills, and isolated danger/failure states.

### Named Rules
**The Three-Slip Top Edge Rule.** The triplicate slip pigments (`slip-yellow`, `slip-blue`, `slip-pink`) appear exclusively as 3px top accent borders marking in-chat artifact types (plus the unread completion indicator and active segment on `slip-yellow`) — never as vertical left/right borders on list rows or arbitrary decorative chips.

**The Cool Ground Purity Rule.** Workspace backgrounds stay strictly on `cool-ground` and `paper-white` neutrals; warm cream grounds are excluded so ink-blue controls and amber running stamps hold crisp separation.

## Typography

**Display Font:** Inter, Noto Sans TC (with PingFang TC, Microsoft JhengHei, system sans fallback)
**Body Font:** Inter, Noto Sans TC (with PingFang TC, Microsoft JhengHei, system sans fallback)
**Label/Mono Font:** JetBrains Mono (with SFMono-Regular, Menlo, Consolas, ui-monospace fallback)

**Character:** Humanist CJK sans conveys calm operational clarity without programmer jargon, paired with tabular monospace numerals and crisp code columns only where identifiers, times, and Playwright scripts appear.

### Hierarchy
- **Display** (`weight: 700`, `1.75rem`, `line-height: 1.35`, `letter-spacing: -0.03em`): Login workspace headline only.
- **Headline** (`weight: 700`, `1.5rem`, `line-height: 1.35`, `letter-spacing: -0.02em`): Active test title and workspace conversation header.
- **Title** (`weight: 700`, `0.92rem`, `line-height: 1.45`): Section titles, card headers, and button labels (`0.84rem`, `weight: 600`).
- **Body** (`weight: 400`, `0.875rem`, `line-height: 1.65`): Conversation prose capped around `68ch` measure for easy reading.
- **Label** (`weight: 600`, `0.75rem`, `line-height: 1.4`): Status pills, metadata keys, and form hints.
- **Mono** (`weight: 400`, `0.76rem`, `line-height: 1.65`, `tabular-nums`): Playwright script viewers, line diffs, run IDs, revision numbers, and timestamps.

### Named Rules
**The Mono Scoped to Tokens Rule.** Never apply the monospace font stack to mixed Traditional Chinese copy (`設定 revision 2`, `已儲存`); apply monospace solely to the code block, diff, count badge, timestamp, revision numeral, or run identifier.

## Layout

Desktop uses a full-height (`100dvh`) non-scrolling outer frame split into two columns: a collapsible `248px` left dispatch rail and a flexible main workspace pane (`minmax(0, 1fr)`). Inside editing mode, the workspace divides again into a fluid centered conversational column (`720px` chat column + `768px` bottom-docked composer) and a `440px` right inspection drawer with four tabs (`腳本`, `驗證與發佈`, `紀錄與畫面`, `背景`).

Overview mode switches the main pane into a scrollable `1320px` two-column summary (`1.25fr` formal run status & history, `0.95fr` version list & read-only formal script).

Responsive breakpoints adapt in two clean steps without horizontal overflow:
- **`≤ 1220px` (Tablet / Compact Desktop):** The `440px` inspection panel slides out as a fixed right drawer toggled from the chat bar, expanding the chat column to full workspace width.
- **`≤ 960px` (Narrow Tablet / Mobile Shell):** The white top bar opens the deep-indigo rail (up to `320px`) in from the left as an overlay drawer; the overview grid collapses into one column.
- **`≤ 680px` (Phone):** Test headers stack vertically with full-width primary action, mobile chat toolbar compacts onto a single non-wrapping line, composer keeps voice input + truncated hint + pinned right submit button on one row, and data tables tighten cell padding to fit within `390px`.

## Elevation & Depth

Whippet relies primarily on crisp tonal contrast (`cool-ground` behind `paper-white` sheets) and `1px` `line-rule` hairlines rather than drop-shadow stacks. Surfaces sit flat at rest; mild ambient shadows are reserved exclusively for floating interactive docks, overlays, and slide-over drawers.

### Shadow Vocabulary
- **Slip Ambient (`box-shadow: 0 2px 6px rgba(16, 28, 82, .04)`)**: Subtle lift separating in-chat triplicate artifacts from the cool workspace canvas.
- **Composer Dock (`box-shadow: 0 8px 24px rgba(16, 28, 82, .07)`)**: Grounding lift around the always-typable bottom input box.
- **Floating Control / Card (`box-shadow: 0 6px 16px rgba(16, 28, 82, .12)` to `0 12px 32px rgba(16, 28, 82, .06)`)**: Jump-to-latest pill and account menu.
- **Slide-Over Drawer (`box-shadow: -12px 0 36px rgba(16, 28, 82, .18)`)**: Mobile and tablet inspection drawer over darkened scrim (`rgba(16, 28, 82, .32–.48)`).

### Named Rules
**The Flat-By-Default Rule.** Overview panels, history summaries, and draft version rows never nest boxed borders or tinted rounded sub-cards inside already bordered white sections; separate nested entries with whitespace and hairline horizontal rules only.

## Shapes

Corners follow a restrained, functional radius ladder: sharp `2px` ticks on mini rail progress segments, `6px` on compact interior badges and tab switches, `8px` (`rounded.md`) on interactive controls (buttons, inputs, rail test items), `10px–12px` (`rounded.lg`) on structured artifact cards and panels, `14px` (`rounded.xl`) on the composer container, and full pills (`999px`) exclusively for status badges, station nodes, and jump-to-latest actions.

Icons use uniform `1.6px` stroke geometry on a crisp `20×20` viewBox (`18×18` default render) alongside a stacked triplicate-slip `W` brand emblem.

## Components

### Buttons
Confidence through clean fill hierarchy and tactile `150ms ease-out` color transitions without scale jumps.
- **Shape:** Gently rounded (`8px`), `36px` minimum touch target height (`44px` for touch-sensitive operations).
- **Primary:** Solid Carbon Blue (`#3654AD`) with white label, `7px 14px` padding; reserved for `執行正式版本`, sending chat turns, and the final enabled `確認發佈` gate.
- **Hover / Focus:** Shifts to `#29438F` on hover (`#12266e` active) with high-visibility `2px solid #2b54db` focus ring offset `2px`.
- **Secondary / Quiet / Danger:** Outlined white surface with hairline border for verification and workspace actions; transparent quiet style for inline reloads; outlined/solid `#b3261e` isolated strictly inside the danger zone for test/draft deletion.

### Chips
Compact pill indicators distinguishing status at a glance without competing with primary CTAs.
- **Style:** Full pill (`999px`), `2px 9px` padding, `0.75rem` weight `600`, paired semantic text on soft background washes (`status-ok`, `status-run`, `status-bad`, or neutral `subtle-wash`).

### Cards / Containers
Structured sheets with hairline borders; never double-nested with extra rounded inner boxes.
- **Corner Style:** Rounded panel corners (`16px` overview/inspector cards, `10px` chat slips).
- **Background:** Crisp `paper-white` on `cool-ground`, `#fbfcff` header/footer strips on artifact slips.
- **Shadow Strategy:** Flat `1px` border at rest on overview cards; subtle `Slip Ambient` shadow on in-chat artifacts.

### Inputs / Fields
Clean rectangular text inputs and expandable composer dock with explicit contrast and IME safety.
- **Style:** `1px solid #8795A8` border, `paper-white` fill, `8px` radius on standard inputs (`14px` on composer container), `#5b6888` placeholder ink (≥4.5:1 contrast).
- **Focus:** Smooth `140ms ease-out` border shift to `primary` (`#3654AD`) plus `2px` focus-visible ring on interactive elements.

### Navigation
The `248px` Deep Indigo rail links the Whippet logo to the current Workspace overview and places the Workspace name in the top bar. Search, tag filtering, and refresh share the toolbar above the independently scrolling list. Case rows show four-segment progress and a yellow bell for unread AI results. The `新增測試` button stays at the lower right of the rail, alongside the footer menu for Workspace switching and secondary controls. Workspace capabilities appear beside the test scope on the overview. At `960px` and below, the rail opens as an overlay drawer.

Background AI results also appear in a compact paper notification at the upper right for three seconds. The notification shows the outcome and case name. An open mobile rail covers the notification so `新增測試` stays visible. The case bell stays visible until the result is viewed.
- **Selected Item State:** Elevated `rail-selected` fill (`#344E7C`) with full-perimeter `1px` inset border (`#4b62b8`) — no colored side stripe.

### Triplicate Slip Artifacts & Tracking Trail
In-chat structural cards anchored by a `3px` top colored edge classifying the artifact:
- **Tracking Trail (`slip-yellow` top bar):** Vertical 4-station timeline (`改稿 → 驗證 → 摘要 → 發佈`) with circular completed/active/failed station nodes, timestamps, background-safe hint, and direct action footer (`前往確認發佈` / `監看與紀錄` / `取消執行`).
- **Script Change (`slip-blue` top bar):** Collapsible LCS line diff with green/red change highlights, `+N -M` counts, and non-destructive candidate script application.
- **Validation Slip (`slip-pink` top bar):** Continuation validation status badge, verification report link, and expandable error trace.

## Do's and Don'ts

### Do:
- **Do** keep left-rail 4-segment trails and `slip-yellow` unread lights synced with background server execution so QA users can switch tests freely without confirmation blockers.
- **Do** isolate engineer script editing behind the explicit collapsible advanced drawer and keep credentials strictly inside the dedicated `登入資料` tab.
- **Do** reserve Carbon Blue filled primary buttons for canonical dispatch milestones (`執行正式版本`, composer send, enabled `確認發佈`).
- **Do** apply tabular monospace (`font-mono`) strictly to scripts, diffs, counts, IDs, revision numbers, and timestamps.

### Don't:
- **Don't** add colored vertical left/right accent stripes (`border-left`, inset side shadow) to rail items, cards, or alerts.
- **Don't** nest bordered or tinted sub-cards inside overview cards or side-panel sections; use whitespace and `1px` horizontal rules instead.
- **Don't** interrupt chat navigation with unsaved/busy confirmation dialogs for AI background runs; persist unsent composer text in `localStorage` instead.
- **Don't** drop `.send-button` onto a second row on narrow mobile screens; keep voice trigger, truncated helper copy, and submit button aligned on a single composer row.
