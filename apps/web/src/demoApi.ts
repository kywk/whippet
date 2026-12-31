import { ApiError } from './api/errors';
import type { AgentInstance, AgentPairing } from './agentBridgeTypes';
import type { ExecPolicy, ExecProbe, ExecutionView } from './agentExecutionTypes';
import type {
  AgentAssignments,
  AgentPolicyView,
  AgentProbeResult,
  AgentRole,
  AgentSource,
  CorgiLink,
  CorgiParentReport,
} from './agentTypes';
import type { ManagerStatus } from './managerTypes';
import type {
  AgentToken,
  BrowserSession,
  CatalogItem,
  Conversation,
  ConversationPage,
  CustomReportPreview,
  DevUser,
  Draft,
  DraftCustomReportState,
  EditingSession,
  Message,
  Plan,
  PlanSummary,
  Run,
  RunArtifact,
  SiteRole,
  StageRetry,
  Test,
  Version,
  VersionConversationPage,
  VersionSummary,
  WhippetApi,
  WorkspaceConversationData,
  WorkspaceDetail,
  WorkspaceMember,
  WorkspaceMemberRole,
  WorkspaceNamedRunActivity,
  WorkspaceProposal,
  WorkspaceRunActivity,
  WorkspaceSettingsResponse,
} from './types';
import { sentence } from './notices';

/** 與正式 API 相同，錯誤附代碼供介面翻譯。 */
const demoError = (message: string, code: string, status: number, reason = code.toLowerCase()) => new ApiError(sentence(message, reason), code, status);

const DEMO_USER_STORAGE_KEY = 'whippet.demo.userId';

const USERS: DevUser[] = [
  {
    id: 'dev-admin',
    name: 'Super Admin',
    role: 'superadmin',
    permissions: {
      createWorkspace: true,
      manageUsers: true,
      manageSuperAdmins: true,
      manageSiteWorkspaces: true,
      manageSiteRoles: true,
      manageExecutionNodes: true,
    },
  },
  {
    id: 'dev-site-admin',
    name: 'Site Manager',
    role: 'site_admin',
    permissions: {
      createWorkspace: true,
      manageUsers: true,
      manageSuperAdmins: false,
      manageSiteWorkspaces: true,
      manageSiteRoles: false,
      manageExecutionNodes: false,
    },
  },
  {
    id: 'dev-workspace-admin',
    name: 'Workspace Admin',
    role: 'none',
    permissions: {
      createWorkspace: false,
      manageUsers: false,
      manageSuperAdmins: false,
      manageSiteWorkspaces: false,
      manageSiteRoles: false,
      manageExecutionNodes: false,
    },
  },
  {
    id: 'dev-qa',
    name: 'QA User',
    role: 'none',
    permissions: {
      createWorkspace: false,
      manageUsers: false,
      manageSuperAdmins: false,
      manageSiteWorkspaces: false,
      manageSiteRoles: false,
      manageExecutionNodes: false,
    },
  },
];

function permissionsForUser(user: DevUser, workspaceId: string): WorkspaceDetail['permissions'] {
  if (user.role === 'superadmin' || user.role === 'site_admin') {
    return {
      manageTests: true,
      manageSettings: true,
      manageMembers: true,
      manageWorkspaceAdmins: true,
      manageAgentTokens: true,
    };
  }
  if (user.id === 'dev-workspace-admin') {
    const isAdminHere = workspaceId === 'ws-shop' || workspaceId === 'ws-member';
    return {
      manageTests: true,
      manageSettings: isAdminHere,
      manageMembers: isAdminHere,
      manageWorkspaceAdmins: isAdminHere,
      manageAgentTokens: isAdminHere,
    };
  }
  return {
    manageTests: true,
    manageSettings: false,
    manageMembers: false,
    manageWorkspaceAdmins: false,
    manageAgentTokens: false,
  };
}

function nowIso(offsetMinutes = 0): string {
  return new Date(Date.now() + offsetMinutes * 60_000).toISOString();
}

export function createDemoApi(preview = false): WhippetApi {
  let currentUserId: string | null = null;
  try {
    currentUserId = preview ? 'dev-qa' : sessionStorage.getItem(DEMO_USER_STORAGE_KEY);
  } catch {
    currentUserId = null;
  }

  let nextId = 100;
  const uid = (prefix: string) => `${prefix}_${++nextId}`;

  const workspaces: WorkspaceDetail[] = [
    {
      id: 'ws-shop',
      name: '購物網站',
      lifecycle: 'active',
      management: {
        state: 'active',
        revision: 3,
        archiveMode: null,
        archiveStartedAt: null,
        archivedAt: null,
      },
      permissions: {
        manageTests: true,
        manageSettings: true,
        manageMembers: true,
        manageWorkspaceAdmins: true,
        manageAgentTokens: true,
      },
      revision: 3,
      sites: [
        { name: '購物前台', url: 'https://shop.example.internal' },
        { name: '會員登入頁', url: 'https://auth.example.internal' },
      ],
      defaultTestUrl: 'https://shop.example.internal',
      timeoutMs: 45_000,
      authorizationRevision: 2,
      scopeStatus: 'confirmed',
      settings: {
        name: '購物網站',
        purpose: '驗證訪客瀏覽、會員結帳與折扣碼核心流程（合成展示工作區）。',
        backgroundSummary: 'React 前台與結帳 API，支援一般會員與 VIP 帳號登入驗證。',
        targets: [
          {
            name: '購物前台',
            purpose: '商品列表、購物車與結帳',
            origin: 'https://shop.example.internal',
            testScope: 'both',
          },
        ],
        dependencies: [
          { name: 'SSO 登入服務', purpose: 'login', origin: 'https://auth.example.internal' },
          { name: '結帳 API', purpose: 'api', origin: 'https://api.shop.example.internal' },
        ],
        excludedOrigins: ['https://analytics.example.internal'],
        exclusions: '排除第三方金流正式扣款頁與行銷分析追蹤域名。',
        loginRoles: [
          { roleId: 'role-member', name: '一般會員', loginMethod: 'form', loginOrigin: 'https://auth.example.internal' },
        ],
        testAccounts: [
          {
            accountId: 'acc-member',
            name: '合成會員帳號',
            role: '一般會員',
            purpose: '驗證登入後結帳與折扣碼計算',
            sites: [
              {
                targetOrigin: 'https://shop.example.internal',
                entryUrl: 'https://auth.example.internal/login',
                loginMethod: 'form',
                form: {
                  usernameSelector: '#username',
                  passwordSelector: '#password',
                  submitSelector: 'button[type="submit"]',
                },
                success: { url: 'https://shop.example.internal/', visibleSelector: '[data-testid="account-menu"]' },
              },
            ],
          },
        ],
        defaultTestUrl: 'https://shop.example.internal',
        timeoutMs: 45_000,
      },
      siteReadiness: [
        {
          targetOrigin: 'https://shop.example.internal',
          testScope: 'both',
          ready: true,
          reason: null,
          accounts: [
            {
              accountId: 'acc-member',
              state: 'verified',
              reason: null,
              runId: 'run_login_01',
              verifiedAt: nowIso(-240),
            },
          ],
        },
      ],
      conversationId: 'wsconv-shop',
      activeRunId: null,
      currentProposal: null,
      roles: [
        { roleId: 'role-member', secretRef: 'vault://demo/ws-shop/member', secretVersion: 2, configured: true },
      ],
      secretsAvailable: true,
      capabilities: {
        aiExploration: { available: true, reason: null },
        aiExecution: { available: true, reason: null },
        manualExecution: { available: true, reason: null },
        credentialLogin: { available: true, reason: null },
      },
    },
    {
      id: 'ws-member',
      name: '會員中心',
      lifecycle: 'active',
      management: {
        state: 'active',
        revision: 2,
        archiveMode: null,
        archiveStartedAt: null,
        archivedAt: null,
      },
      permissions: {
        manageTests: true,
        manageSettings: true,
        manageMembers: true,
        manageWorkspaceAdmins: true,
        manageAgentTokens: true,
      },
      revision: 2,
      sites: [{ name: '會員中心', url: 'https://member.example.internal' }],
      defaultTestUrl: 'https://member.example.internal',
      timeoutMs: 30_000,
      authorizationRevision: 1,
      scopeStatus: 'confirmed',
      settings: {
        name: '會員中心',
        purpose: '驗證個人資料修改、密碼更新與通知偏好儲存（合成展示工作區）。',
        backgroundSummary: '會員自助管理介面，全部資料皆為本機合成示範。',
        targets: [
          {
            name: '會員中心',
            purpose: '帳號設定與安全管理',
            origin: 'https://member.example.internal',
            testScope: 'authenticated',
          },
        ],
        dependencies: [],
        excludedOrigins: [],
        exclusions: '排除外部簡訊與信件閘道。',
        loginRoles: [],
        testAccounts: [],
        defaultTestUrl: 'https://member.example.internal',
        timeoutMs: 30_000,
      },
      siteReadiness: [
        {
          targetOrigin: 'https://member.example.internal',
          testScope: 'authenticated',
          ready: true,
          reason: null,
          accounts: [],
        },
      ],
      conversationId: 'wsconv-member',
      activeRunId: null,
      currentProposal: null,
      roles: [],
      secretsAvailable: true,
      capabilities: {
        aiExploration: { available: true, reason: null },
        aiExecution: { available: true, reason: null },
        manualExecution: { available: true, reason: null },
        credentialLogin: { available: true, reason: null },
      },
    },
  ];

  const tests: Test[] = [
    {
      id: 'test-checkout',
      workspaceId: 'ws-shop',
      name: '會員結帳與折扣碼驗證',
      kind: 'test',
      description: '驗證會員於購物車輸入折扣碼 WELCOME10 後正確折抵金額並計算總計。',
      tags: ['checkout', 'coupon'],
      metadataRevision: 2,
      publishedVersionId: 'ver-checkout-1',
      activeEditingSession: {
        id: 'sess-checkout-3',
        status: 'active',
        draftRevision: 3,
        updatedAt: nowIso(-18),
      },
    },
    {
      id: 'test-fixture-ok',
      workspaceId: 'ws-shop',
      name: '固定頁面：成功範例',
      kind: 'test',
      description: '載入固定頁面範例，確認主標題與確認按鈕狀態正常。',
      tags: ['smoke', 'local-fixture'],
      metadataRevision: 1,
      publishedVersionId: 'ver-ok-2',
      activeEditingSession: null,
    },
    {
      id: 'test-fixture-fail',
      workspaceId: 'ws-shop',
      name: '固定頁面：斷言失敗範例',
      kind: 'test',
      description: '保留一筆刻意觸發斷言失敗的範例，展示真實錯誤回報與 trace 保留。',
      tags: ['negative-check', 'local-fixture'],
      metadataRevision: 1,
      publishedVersionId: 'ver-fail-1',
      activeEditingSession: null,
    },
    {
      id: 'mod-member-login',
      workspaceId: 'ws-shop',
      name: '會員安全登入模組',
      slug: 'member-login',
      kind: 'module',
      description: '透過 Whippet 受管登入工具完成測試會員登入並確認工作階段生效。',
      tags: ['auth', 'module'],
      metadataRevision: 1,
      publishedVersionId: 'ver-mod-login-1',
      activeEditingSession: null,
    },
    {
      id: 'test-profile',
      workspaceId: 'ws-member',
      name: '會員個人資料更新',
      kind: 'test',
      description: '驗證會員修改顯示名稱並重新整理後，資料持續保留。',
      tags: ['profile'],
      metadataRevision: 1,
      publishedVersionId: 'ver-profile-1',
      activeEditingSession: null,
    },
  ];

  const versionsByTest = new Map<string, Version[]>([
    [
      'test-checkout',
      [
        {
          id: 'ver-checkout-1',
          testId: 'test-checkout',
          revision: 1,
          script: `import { test, expect } from '@playwright/test';\n\ntest('會員結帳與折扣碼驗證', async ({ page }) => {\n  await page.goto('/cart');\n  await expect(page.getByTestId('total')).toHaveText('NT$ 1,000');\n});`,
          createdAt: nowIso(-720),
          validationRunId: 'run-checkout-v1',
          description: '1. 前往購物車頁面\n2. 確認預設商品金額為 NT$ 1,000',
          backgroundSummary: '初始結帳煙霧測試版本。',
          suggestedTags: ['checkout'],
          summaryRunId: 'run-checkout-sum-1',
          editingSessionId: 'sess-checkout-1',
          scriptOrigin: 'ai',
          hasCustomReport: false,
        },
      ],
    ],
    [
      'test-fixture-ok',
      [
        {
          id: 'ver-ok-2',
          testId: 'test-fixture-ok',
          revision: 2,
          script: `import { test, expect } from '@playwright/test';\n\ntest('固定頁面：成功範例', async ({ page }) => {\n  await page.setContent('<h1>Whippet Ready</h1><button>確認</button>');\n  await expect(page.getByRole('heading')).toHaveText('Whippet Ready');\n  await expect(page.getByRole('button', { name: '確認' })).toBeEnabled();\n});`,
          createdAt: nowIso(-360),
          validationRunId: 'run-ok-val-2',
          description: '1. 載入 Whippet Ready 固定頁面\n2. 確認標題文字與確認按鈕皆可互動',
          backgroundSummary: '不依賴外部網路的固定頁面成功基準。',
          suggestedTags: ['smoke'],
          summaryRunId: 'run-ok-sum-2',
          editingSessionId: 'sess-ok-2',
          scriptOrigin: 'ai',
          hasCustomReport: false,
        },
      ],
    ],
    [
      'test-fixture-fail',
      [
        {
          id: 'ver-fail-1',
          testId: 'test-fixture-fail',
          revision: 1,
          script: `import { test, expect } from '@playwright/test';\n\ntest('固定頁面：斷言失敗範例', async ({ page }) => {\n  await page.setContent('<p data-testid="status">維護中</p>');\n  await expect(page.getByTestId('status')).toHaveText('正常服務');\n});`,
          createdAt: nowIso(-300),
          validationRunId: 'run-fail-val-1',
          description: '1. 載入狀態頁\n2. 驗證狀態顯示為「正常服務」（刻意失敗對照）',
          backgroundSummary: '用來驗證失敗狀態、錯誤訊息與 trace 保存。',
          suggestedTags: ['negative-check'],
          summaryRunId: 'run-fail-sum-1',
          editingSessionId: 'sess-fail-1',
          scriptOrigin: 'manual',
          hasCustomReport: false,
        },
      ],
    ],
    [
      'mod-member-login',
      [
        {
          id: 'ver-mod-login-1',
          testId: 'mod-member-login',
          revision: 1,
          script: `export async function loginAsMember(page) {\n  await page.goto('/login');\n}`,
          createdAt: nowIso(-500),
          validationRunId: 'run-mod-val-1',
          description: '共用會員登入步驟模組。',
          backgroundSummary: '供結帳與會員案例重用的登入步驟。',
          summaryRunId: 'run-mod-sum-1',
          editingSessionId: 'sess-mod-1',
          scriptOrigin: 'ai',
        },
      ],
    ],
    [
      'test-profile',
      [
        {
          id: 'ver-profile-1',
          testId: 'test-profile',
          revision: 1,
          script: `import { test, expect } from '@playwright/test';\n\ntest('會員個人資料更新', async ({ page }) => {\n  await page.goto('/profile');\n  await expect(page.getByRole('heading')).toContainText('個人資料');\n});`,
          createdAt: nowIso(-180),
          validationRunId: 'run-profile-val-1',
          description: '確認個人資料頁面正常顯示並可儲存變更。',
          backgroundSummary: '會員中心基準測試。',
          summaryRunId: 'run-profile-sum-1',
          editingSessionId: 'sess-profile-1',
          scriptOrigin: 'ai',
        },
      ],
    ],
  ]);

  const runs: Run[] = [
    {
      id: 'run-checkout-val-3',
      testId: 'test-checkout',
      workspaceId: 'ws-shop',
      status: 'succeeded',
      kind: 'validation',
      draftRevision: 3,
      editingSessionId: 'sess-checkout-3',
      createdAt: nowIso(-20),
      startedAt: nowIso(-20),
      finishedAt: nowIso(-19),
      scriptOrigin: 'ai',
      reportUrl: '/api/runs/run-checkout-val-3/report.html',
    },
    {
      id: 'run-checkout-sum-3',
      testId: 'test-checkout',
      workspaceId: 'ws-shop',
      status: 'succeeded',
      kind: 'author',
      authorMode: 'summary',
      draftRevision: 3,
      editingSessionId: 'sess-checkout-3',
      createdAt: nowIso(-19),
      startedAt: nowIso(-19),
      finishedAt: nowIso(-18),
      scriptOrigin: 'ai',
    },
    {
      id: 'run-checkout-v1',
      testId: 'test-checkout',
      workspaceId: 'ws-shop',
      versionId: 'ver-checkout-1',
      status: 'succeeded',
      kind: 'run',
      createdAt: nowIso(-700),
      startedAt: nowIso(-700),
      finishedAt: nowIso(-699),
      scriptOrigin: 'ai',
      reportUrl: '/api/runs/run-checkout-v1/report.html',
    },
    {
      id: 'run-ok-formal-2',
      testId: 'test-fixture-ok',
      workspaceId: 'ws-shop',
      versionId: 'ver-ok-2',
      status: 'succeeded',
      kind: 'run',
      createdAt: nowIso(-120),
      startedAt: nowIso(-120),
      finishedAt: nowIso(-119),
      scriptOrigin: 'ai',
      reportUrl: '/api/runs/run-ok-formal-2/report.html',
    },
    {
      id: 'run-ok-val-2',
      testId: 'test-fixture-ok',
      workspaceId: 'ws-shop',
      status: 'succeeded',
      kind: 'validation',
      draftRevision: 2,
      editingSessionId: 'sess-ok-2',
      createdAt: nowIso(-365),
      startedAt: nowIso(-365),
      finishedAt: nowIso(-364),
      scriptOrigin: 'ai',
      reportUrl: '/api/runs/run-ok-val-2/report.html',
    },
    {
      id: 'run-fail-formal-1',
      testId: 'test-fixture-fail',
      workspaceId: 'ws-shop',
      versionId: 'ver-fail-1',
      status: 'failed',
      error: 'Expected string: "正常服務" | Received string: "維護中"',
      kind: 'run',
      createdAt: nowIso(-95),
      startedAt: nowIso(-95),
      finishedAt: nowIso(-94),
      scriptOrigin: 'manual',
      reportUrl: '/api/runs/run-fail-formal-1/report.html',
    },
    {
      id: 'run-fail-val-1',
      testId: 'test-fixture-fail',
      workspaceId: 'ws-shop',
      status: 'succeeded',
      kind: 'validation',
      draftRevision: 1,
      editingSessionId: 'sess-fail-1',
      createdAt: nowIso(-305),
      startedAt: nowIso(-305),
      finishedAt: nowIso(-304),
      scriptOrigin: 'manual',
    },
    {
      id: 'run-profile-formal-1',
      testId: 'test-profile',
      workspaceId: 'ws-member',
      versionId: 'ver-profile-1',
      status: 'succeeded',
      kind: 'run',
      createdAt: nowIso(-60),
      startedAt: nowIso(-60),
      finishedAt: nowIso(-59),
      scriptOrigin: 'ai',
      reportUrl: '/api/runs/run-profile-formal-1/report.html',
    },
  ];

  const sessionsByTest = new Map<string, EditingSession>([
    [
      'test-checkout',
      {
        id: 'sess-checkout-3',
        testId: 'test-checkout',
        workspaceId: 'ws-shop',
        status: 'active',
        sourceVersionId: 'ver-checkout-1',
        sourceVersion: {
          id: 'ver-checkout-1',
          description: '驗證商品加入購物車後的預設金額。',
          backgroundSummary: '初始結帳煙霧測試版本。',
        },
        conversationId: 'conv-checkout-3',
        conversationSummary: '補測輸入折扣碼 WELCOME10 後折抵 NT$ 100。',
        contextRevision: 1,
        workflowSequence: 3,
        draft: {
          testId: 'test-checkout',
          revision: 3,
          script: `import { test, expect } from '@playwright/test';\n\ntest('會員結帳與折扣碼驗證', async ({ page }) => {\n  await page.goto('/cart');\n  await page.getByLabel('折扣碼').fill('WELCOME10');\n  await page.getByRole('button', { name: '套用' }).click();\n  await expect(page.getByTestId('discount')).toHaveText('-NT$ 100');\n  await expect(page.getByTestId('total')).toHaveText('NT$ 900');\n});`,
          updatedAt: nowIso(-18),
          validationRunId: 'run-checkout-val-3',
          validationStatus: 'succeeded',
          reportUrl: '/api/runs/run-checkout-val-3/report.html',
          workspaceSettings: {
            revision: 3,
            sites: [{ name: '購物前台', url: 'https://shop.example.internal' }],
            defaultTestUrl: 'https://shop.example.internal',
            timeoutMs: 45_000,
          },
          editingSessionId: 'sess-checkout-3',
          scriptOrigin: 'ai',
        },
        summary: {
          runId: 'run-checkout-sum-3',
          status: 'succeeded',
          revision: 3,
          validationRunId: 'run-checkout-val-3',
          name: '會員結帳與折扣碼驗證',
          description: '1. 前往 /cart\n2. 輸入折扣碼 WELCOME10 並點擊「套用」\n3. 驗證折扣顯示 -NT$ 100，總金額為 NT$ 900',
          backgroundSummary: '已於受管瀏覽器通過真實驗證（run-checkout-val-3），可由 QA 核對後確認簽收。',
          suggestedTags: ['checkout', 'coupon'],
          validForCurrentDraft: true,
        },
        pendingRunIds: [],
        reclaimPending: false,
        publishedVersionId: null,
        createdAt: nowIso(-30),
        closedAt: null,
      },
    ],
  ]);

  const conversationsBySession = new Map<string, Message[]>([
    [
      'sess-checkout-3',
      [
        {
          id: 'msg-1',
          role: 'user',
          content: '請驗證已登入會員在購物車輸入折扣碼 WELCOME10 後，可以折抵 100 元並顯示總金額 NT$ 900。',
          createdAt: nowIso(-25),
        },
        {
          id: 'msg-2',
          role: 'assistant',
          content:
            '已完成第 3 版草稿更新並於受管 Worker 通過驗證。請在右側「驗證與發佈」頁籤檢視摘要與報告，確認無誤後即可勾選簽收發佈。',
          createdAt: nowIso(-19),
          runId: 'run-checkout-val-3',
          baseRevision: 1,
          appliedRevision: 3,
          baseScript: versionsByTest.get('test-checkout')?.[0]?.script,
          proposedScript: sessionsByTest.get('test-checkout')?.draft?.script,
          validationRunId: 'run-checkout-val-3',
        },
      ],
    ],
  ]);

  const membersByWorkspace = new Map<string, WorkspaceMember[]>([
    [
      'ws-shop',
      [
        { id: 'dev-workspace-admin', name: 'Workspace Admin', role: 'workspace_admin' },
        { id: 'dev-qa', name: 'QA User', role: 'qa' },
      ],
    ],
    [
      'ws-member',
      [
        { id: 'dev-workspace-admin', name: 'Workspace Admin', role: 'workspace_admin' },
        { id: 'dev-qa', name: 'QA User', role: 'qa' },
      ],
    ],
  ]);

  const agentSources: AgentSource[] = [
    {
      id: 'src-builtin-demo',
      scope: 'site',
      kind: 'direct',
      name: '內建示範撰稿引擎',
      enabled: true,
      roles: ['workspace-setup', 'qa-author'],
      revision: 1,
      version: 1,
      updatedAt: nowIso(-120),
      config: {
        baseURL: 'https://llm.example.internal/v1',
        protocol: 'responses',
        model: 'demo-playwright-author',
        engine: 'builtin',
        credentialConfigured: true,
      },
      configured: true,
      health: 'ok',
      checkedAt: nowIso(-10),
    },
  ];

  const managers: ManagerStatus[] = [
    {
      id: 'mgr-local-01',
      name: 'Local Runner Manager',
      revision: 1,
      workspaceIds: null,
      control: 'enabled',
      connection: 'online',
      lastActivityAt: nowIso(-1),
      capacity: { total: 4, occupied: 1, available: 3 },
      allowedActions: ['assign', 'pause_dispatch', 'drain_remove'],
    },
  ];

  const agentTokensByWs = new Map<string, AgentToken[]>([
    [
      'ws-shop',
      [
        {
          id: 'tok-ci-1',
          workspaceId: 'ws-shop',
          name: 'GitLab CI Runner Token',
          createdAt: nowIso(-1440),
          revokedAt: null,
          lastUsedAt: nowIso(-35),
        },
      ],
    ],
  ]);

  let agentPolicy: AgentPolicyView = {
    policy: {
      allowedOrigins: ['https://llm.example.internal'],
      allowWorkspaceDirect: true,
      allowWorkspaceExternal: true,
      revision: 1,
    },
    defaults: { 'workspace-setup': 'src-builtin-demo', 'qa-author': 'src-builtin-demo' },
    grants: [],
  };

  function requireUser(): DevUser {
    const found = USERS.find((u) => u.id === currentUserId);
    if (!found) {
      throw demoError('尚未登入或登入已失效，請選擇示範身分。', 'UNAUTHORIZED', 401);
    }
    return found;
  }

  function workspaceForUser(ws: WorkspaceDetail, user: DevUser): WorkspaceDetail {
    return { ...ws, permissions: permissionsForUser(user, ws.id) };
  }

  const customReportStates = new Map<string, DraftCustomReportState>();

  const api: WhippetApi = {
    setAdminToken(_token: string) {
      // Demo mode accepts any or empty admin key cleanly.
    },
    async login(userId: string) {
      const found = USERS.find((u) => u.id === userId);
      if (!found) {
        throw demoError('找不到指定的示範身分。', 'INVALID_USER', 400, 'not_found');
      }
      currentUserId = found.id;
      try {
        if (!preview) sessionStorage.setItem(DEMO_USER_STORAGE_KEY, found.id);
      } catch {
        // Ignore storage errors
      }
      return { ...found, permissions: { ...found.permissions } };
    },
    async logout() {
      currentUserId = null;
      try {
        if (!preview) sessionStorage.removeItem(DEMO_USER_STORAGE_KEY);
      } catch {
        // Ignore
      }
    },
    async getMe() {
      const user = requireUser();
      return { ...user, permissions: { ...user.permissions } };
    },
    async listUsers() {
      requireUser();
      return USERS.map((u) => ({ ...u, permissions: { ...u.permissions } }));
    },
    async updateUserRole(userId: string, role: SiteRole) {
      requireUser();
      const target = USERS.find((u) => u.id === userId);
      if (!target) throw demoError('找不到使用者。', 'NOT_FOUND', 404);
      target.role = role;
      return { ...target, permissions: { ...target.permissions } };
    },
    async listWorkspaces() {
      const user = requireUser();
      return workspaces.map((ws) => workspaceForUser(ws, user));
    },
    async getWorkspace(workspaceId: string) {
      const user = requireUser();
      const ws = workspaces.find((item) => item.id === workspaceId);
      if (!ws) throw demoError('找不到工作區。', 'NOT_FOUND', 404);
      return workspaceForUser(ws, user);
    },
    async createWorkspace(name?: string) {
      const user = requireUser();
      const id = uid('ws');
      const title = name?.trim() || `新工作區 ${workspaces.length + 1}`;
      const created: WorkspaceDetail = {
        id,
        name: title,
        lifecycle: 'draft',
        management: { state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null },
        permissions: permissionsForUser(user, id),
        revision: 1,
        sites: [{ name: title, url: 'https://app.example.internal' }],
        defaultTestUrl: 'https://app.example.internal',
        timeoutMs: 30_000,
        authorizationRevision: 1,
        scopeStatus: 'unconfirmed',
        settings: null,
        siteReadiness: [],
        conversationId: uid('wsconv'),
        activeRunId: null,
        currentProposal: null,
        roles: [],
        secretsAvailable: true,
        capabilities: {
          aiExploration: { available: true, reason: null },
          aiExecution: { available: true, reason: null },
          manualExecution: { available: true, reason: null },
          credentialLogin: { available: true, reason: null },
        },
      };
      workspaces.push(created);
      return workspaceForUser(created, user);
    },
    async getWorkspaceSettings(workspaceId: string): Promise<WorkspaceSettingsResponse> {
      requireUser();
      const ws = workspaces.find((w) => w.id === workspaceId);
      if (!ws) throw demoError('找不到工作區。', 'NOT_FOUND', 404);
      return { id: ws.id, name: ws.name, revision: ws.revision, sites: ws.sites, defaultTestUrl: ws.defaultTestUrl, timeoutMs: ws.timeoutMs };
    },
    async updateWorkspaceSettings(workspaceId: string, input) {
      requireUser();
      const ws = workspaces.find((w) => w.id === workspaceId);
      if (!ws) throw demoError('找不到工作區。', 'NOT_FOUND', 404);
      ws.revision += 1;
      if (input.sites) ws.sites = input.sites;
      if (input.defaultTestUrl) ws.defaultTestUrl = input.defaultTestUrl;
      if (input.timeoutMs) ws.timeoutMs = input.timeoutMs;
      return { id: ws.id, name: ws.name, revision: ws.revision, sites: ws.sites, defaultTestUrl: ws.defaultTestUrl, timeoutMs: ws.timeoutMs };
    },
    async updateWorkspaceTestAccount(workspaceId: string, accountId: string, input) {
      const user = requireUser();
      const ws = workspaces.find((w) => w.id === workspaceId);
      if (!ws || !ws.settings) throw demoError('找不到工作區設定。', 'NOT_FOUND', 404);
      const account = ws.settings.testAccounts.find((a) => a.accountId === accountId);
      if (account) {
        account.name = input.name;
        account.role = input.role;
        account.purpose = input.purpose;
      }
      ws.revision += 1;
      return workspaceForUser(ws, user);
    },
    async getWorkspaceConversation(workspaceId: string): Promise<WorkspaceConversationData> {
      requireUser();
      return {
        id: workspaces.find((w) => w.id === workspaceId)?.conversationId ?? `wsconv-${workspaceId}`,
        workspaceId,
        ownerType: 'workspace',
        contextRevision: 1,
        conversationSummary: '已完成工作區驗測目標與登入設定確認。',
        messages: [
          {
            id: 'wsmsg-1',
            role: 'assistant',
            content: '這是示範環境的工作區設定對話。您可以在左側測試案例清單中點擊案例，體驗對話、三聯單追蹤與人工簽收發佈流程。',
            createdAt: nowIso(-120),
          },
        ],
        activeRunId: null,
      };
    },
    async sendWorkspaceMessage(workspaceId: string, input) {
      requireUser();
      const run: Run = {
        id: uid('run-ws'),
        testId: null,
        workspaceId,
        status: 'succeeded',
        kind: 'author',
        authorMode: 'workspace',
        createdAt: nowIso(),
        startedAt: nowIso(),
        finishedAt: nowIso(),
        scriptOrigin: 'ai',
      };
      runs.unshift(run);
      return { run, conversationId: workspaces.find((w) => w.id === workspaceId)?.conversationId ?? `wsconv-${workspaceId}`, ...(input.content ? {} : {}) };
    },
    async getWorkspaceProposal(_workspaceId: string, proposalId: string): Promise<WorkspaceProposal> {
      throw demoError(`找不到提案 ${proposalId}`, 'NOT_FOUND', 404);
    },
    async confirmWorkspaceScope(_workspaceId: string, proposalId: string) {
      throw demoError(`找不到提案 ${proposalId}`, 'NOT_FOUND', 404);
    },
    async confirmWorkspaceProposal(_workspaceId: string, proposalId: string) {
      throw demoError(`找不到提案 ${proposalId}`, 'NOT_FOUND', 404);
    },
    async cancelWorkspaceProposal(_workspaceId: string, proposalId: string) {
      throw demoError(`找不到提案 ${proposalId}`, 'NOT_FOUND', 404);
    },
    async saveWorkspaceProposalCredentials() {
      return { accountId: 'acc-member', configured: true, secretVersion: 1 };
    },
    async revokeWorkspaceProposalCredentials() {
      return { accountId: 'acc-member', configured: false, secretVersion: 2 };
    },
    async verifyWorkspaceProposalLogin(workspaceId: string) {
      return {
        id: uid('run-login'),
        testId: null,
        workspaceId,
        status: 'succeeded',
        kind: 'workspace_login_verification',
        createdAt: nowIso(),
        startedAt: nowIso(),
        finishedAt: nowIso(),
        scriptOrigin: 'ai',
      };
    },
    async saveWorkspaceCredentials(_workspaceId: string, roleId: string) {
      return { roleId, secretRef: `vault://demo/${roleId}`, secretVersion: 3, configured: true };
    },
    async revokeWorkspaceCredentials(_workspaceId: string, roleId: string) {
      return { roleId, secretRef: null, configured: false };
    },
    async listMembers(workspaceId: string) {
      requireUser();
      return [...(membersByWorkspace.get(workspaceId) ?? [])];
    },
    async updateMember(workspaceId: string, userId: string, role: WorkspaceMemberRole) {
      requireUser();
      const list = membersByWorkspace.get(workspaceId) ?? [];
      const existing = list.find((m) => m.id === userId);
      if (existing) {
        existing.role = role;
        return { ...existing };
      }
      const user = USERS.find((u) => u.id === userId);
      const member: WorkspaceMember = { id: userId, name: user?.name ?? userId, role };
      list.push(member);
      membersByWorkspace.set(workspaceId, list);
      return member;
    },
    adminWorkspaces: {
      async list(state) {
        const user = requireUser();
        const filtered = workspaces
          .filter((w) => state === 'all' || w.management.state === state)
          .map((w) => {
            const detail = workspaceForUser(w, user);
            return { id: detail.id, name: detail.name, lifecycle: detail.lifecycle, management: detail.management, permissions: detail.permissions };
          });
        return { items: filtered, nextAfter: null };
      },
      async get(workspaceId: string) {
        const user = requireUser();
        const ws = workspaces.find((w) => w.id === workspaceId);
        if (!ws) throw demoError('找不到工作區。', 'NOT_FOUND', 404);
        const detail = workspaceForUser(ws, user);
        return {
          workspace: { id: detail.id, name: detail.name, lifecycle: detail.lifecycle, management: detail.management, permissions: detail.permissions },
          impact: { queuedRuns: 0, activeRuns: 0, externalClaims: 0, browserLeases: 0, unreleasedRunSlots: 0 },
        };
      },
      async rename(workspaceId: string, _revision: number, name: string) {
        const user = requireUser();
        const ws = workspaces.find((w) => w.id === workspaceId);
        if (!ws) throw demoError('找不到工作區。', 'NOT_FOUND', 404);
        ws.name = name;
        ws.management.revision += 1;
        const detail = workspaceForUser(ws, user);
        return {
          workspace: { id: detail.id, name: detail.name, lifecycle: detail.lifecycle, management: detail.management, permissions: detail.permissions },
          impact: { queuedRuns: 0, activeRuns: 0, externalClaims: 0, browserLeases: 0, unreleasedRunSlots: 0 },
        };
      },
      async archive(workspaceId: string, _revision: number, mode) {
        const user = requireUser();
        const ws = workspaces.find((w) => w.id === workspaceId);
        if (!ws) throw demoError('找不到工作區。', 'NOT_FOUND', 404);
        ws.management.state = 'archived';
        ws.management.archiveMode = mode;
        ws.management.archivedAt = nowIso();
        ws.management.revision += 1;
        const detail = workspaceForUser(ws, user);
        return {
          workspace: { id: detail.id, name: detail.name, lifecycle: detail.lifecycle, management: detail.management, permissions: detail.permissions },
          impact: { queuedRuns: 0, activeRuns: 0, externalClaims: 0, browserLeases: 0, unreleasedRunSlots: 0 },
        };
      },
      async restore(workspaceId: string) {
        const user = requireUser();
        const ws = workspaces.find((w) => w.id === workspaceId);
        if (!ws) throw demoError('找不到工作區。', 'NOT_FOUND', 404);
        ws.management.state = 'active';
        ws.management.archiveMode = null;
        ws.management.archivedAt = null;
        ws.management.revision += 1;
        const detail = workspaceForUser(ws, user);
        return {
          workspace: { id: detail.id, name: detail.name, lifecycle: detail.lifecycle, management: detail.management, permissions: detail.permissions },
          impact: { queuedRuns: 0, activeRuns: 0, externalClaims: 0, browserLeases: 0, unreleasedRunSlots: 0 },
        };
      },
    },
    managers: {
      async listResources() {
        requireUser();
        return { items: [...managers], nextAfter: null };
      },
      async changeResource(id: string, change) {
        requireUser();
        const target = managers.find((m) => m.id === id);
        if (!target) throw demoError('找不到 Manager。', 'NOT_FOUND', 404);
        target.revision += 1;
        if (change.action === 'assign') target.workspaceIds = change.workspaceIds;
        if (change.action === 'pause_dispatch') target.control = 'paused';
        if (change.action === 'resume_dispatch') target.control = 'enabled';
        if (change.action === 'drain_remove') target.control = 'draining';
        return { ...target };
      },
    },
    agents: {
      async listSources() {
        requireUser();
        return [...agentSources];
      },
      async createSource(_ws, draft) {
        requireUser();
        const created: AgentSource = {
          id: uid('src'),
          scope: 'site',
          kind: draft.kind,
          name: draft.name,
          enabled: draft.enabled,
          roles: draft.roles,
          revision: 1,
          version: 1,
          updatedAt: nowIso(),
          config: { ...draft.config, credentialConfigured: Boolean(draft.config.secret) },
          configured: true,
          health: 'ok',
        };
        agentSources.push(created);
        return created;
      },
      async updateSource(_ws, id, _expectedRevision, patch) {
        requireUser();
        const src = agentSources.find((s) => s.id === id);
        if (!src) throw demoError('找不到 Agent 來源。', 'NOT_FOUND', 404);
        if (patch.name !== undefined) src.name = patch.name;
        if (patch.enabled !== undefined) src.enabled = patch.enabled;
        if (patch.roles !== undefined) src.roles = patch.roles;
        src.revision += 1;
        src.updatedAt = nowIso();
        return { ...src };
      },
      async probeSource(): Promise<AgentProbeResult> {
        return {
          traceId: uid('trace'),
          checkedAt: nowIso(),
          items: [{ check: 'connectivity', status: 'ok', latencyMs: 18 }],
        };
      },
      async getPolicy() {
        return agentPolicy;
      },
      async putPolicy(input) {
        agentPolicy = { ...input, policy: { ...input.policy, revision: input.policy.revision + 1 } };
        return agentPolicy;
      },
      async getAssignments(): Promise<AgentAssignments> {
        return {
          revision: 1,
          assignments: [
            { role: 'workspace-setup', state: 'assigned', sourceId: 'src-builtin-demo', sourceVersion: 1, sourceKind: 'direct', sourceName: '內建示範撰稿引擎', usable: true },
            { role: 'qa-author', state: 'assigned', sourceId: 'src-builtin-demo', sourceVersion: 1, sourceKind: 'direct', sourceName: '內建示範撰稿引擎', usable: true },
          ],
        };
      },
      async putAssignments(_ws, expectedRevision, list) {
        return {
          revision: expectedRevision + 1,
          assignments: list.map((item) => ({
            role: item.role as AgentRole,
            state: item.sourceId ? 'assigned' : 'unassigned',
            sourceId: item.sourceId ?? undefined,
            usable: Boolean(item.sourceId),
          })),
        };
      },
      async getCorgiLink(): Promise<CorgiLink | null> {
        return null;
      },
      async reconcileCorgiLink(workspaceId: string): Promise<CorgiLink> {
        return { linkId: 'link-1', workspaceId, sourceId: 'src-builtin-demo', externalProjectId: 'proj-1', status: 'available', revision: 1, available: 1, total: 1, aliases: [] };
      },
      async archiveCorgiLink(workspaceId: string): Promise<CorgiLink> {
        return { linkId: 'link-1', workspaceId, sourceId: 'src-builtin-demo', externalProjectId: 'proj-1', status: 'archived', revision: 2, available: 0, total: 1, aliases: [] };
      },
      async corgiParent(): Promise<CorgiParentReport> {
        return { ok: true, checkedAt: nowIso(), projectId: 'proj-1', checks: [{ check: 'gateway', status: 'ok' }] };
      },
      async listInstances(): Promise<AgentInstance[]> {
        return [];
      },
      async createPairing(): Promise<AgentPairing> {
        return { code: 'DEMO-PAIR', expiresAt: nowIso(10), installCommand: 'echo "Demo pairing disabled"', installSteps: [] };
      },
      async revokeInstance() {},
      async getExecution(): Promise<ExecutionView> {
        const policy: ExecPolicy = {
          revision: 1,
          scopeRevision: 1,
          accountRevision: 1,
          directory: { mode: 'isolated', access: 'read' },
          origins: ['https://shop.example.internal'],
          siteChecks: [],
          stages: ['explore', 'script_trial', 'validate'],
          accounts: [],
          requireManagedRecheck: true,
        };
        return { configured: true, policy, eligibility: [] };
      },
      async getCredentials() {
        return { sites: [], audit: [] };
      },
      async putExecution(_ws, _inst, input): Promise<ExecPolicy> {
        return {
          revision: input.expectedRevision + 1,
          scopeRevision: 1,
          accountRevision: 1,
          directory: input.directory,
          origins: input.origins,
          siteChecks: input.siteChecks,
          stages: input.stages,
          accounts: input.accounts,
          requireManagedRecheck: input.requireManagedRecheck,
        };
      },
      async startProbe() {
        return { probeId: 'probe-1', expiresAt: nowIso(5) };
      },
      async getProbe(): Promise<ExecProbe> {
        return { probeId: 'probe-1', status: 'passed', expiresAt: nowIso(5), scopeRevision: 1, items: [] };
      },
    },
    async listAgentTokens(workspaceId: string) {
      return [...(agentTokensByWs.get(workspaceId) ?? [])];
    },
    async createAgentToken(workspaceId: string, name: string) {
      const created: AgentToken = {
        id: uid('tok'),
        workspaceId,
        name,
        createdAt: nowIso(),
        revokedAt: null,
        lastUsedAt: null,
      };
      const existing = agentTokensByWs.get(workspaceId) ?? [];
      existing.unshift(created);
      agentTokensByWs.set(workspaceId, existing);
      return { token: `whp_demo_${created.id}`, agentToken: created };
    },
    async revokeAgentToken(workspaceId: string, tokenId: string) {
      const list = agentTokensByWs.get(workspaceId) ?? [];
      const found = list.find((t) => t.id === tokenId);
      if (found) found.revokedAt = nowIso();
    },
    async listAgentToolAudit() {
      return { items: [], nextCursor: null };
    },
    async listBrowserSessions(): Promise<BrowserSession[]> {
      return [];
    },
    async listCatalog(workspaceId: string): Promise<CatalogItem[]> {
      requireUser();
      return tests
        .filter((t) => t.workspaceId === workspaceId && t.kind === 'module' && !t.archived)
        .map((t) => ({
          testId: t.id,
          versionId: t.publishedVersionId ?? 'ver-mod-login-1',
          name: t.name,
          description: t.description,
          module: {
            slug: t.slug ?? 'member-login',
            moduleKind: 'setup',
            exportName: 'loginAsMember',
            signature: '(page: Page) => Promise<void>',
            inputs: '無（使用受管帳號憑證）',
            returns: '已登入的 Page',
            preconditions: '工作區已設定會員登入資訊',
            postconditions: '瀏覽器已進入會員登入後畫面',
            harness: 'whippet-playwright-v1',
          },
          validationRunId: 'run-mod-val-1',
          validationStatus: 'succeeded',
          referencedBy: [{ testId: 'test-checkout', versionId: 'ver-checkout-1' }],
        }));
    },
    async listTests(workspaceId: string) {
      requireUser();
      return tests.filter((t) => t.workspaceId === workspaceId && !t.archived && !t.deleted);
    },
    async listArchivedTests(workspaceId: string) {
      requireUser();
      return tests.filter((t) => t.workspaceId === workspaceId && t.archived);
    },
    async archiveTest(testId: string) {
      requireUser();
      const t = tests.find((item) => item.id === testId);
      if (t) t.archived = true;
    },
    async getTest(testId: string) {
      requireUser();
      const t = tests.find((item) => item.id === testId);
      if (!t) throw demoError('找不到測試案例。', 'NOT_FOUND', 404);
      return { ...t };
    },
    async createTest(workspaceId: string, input) {
      requireUser();
      const id = uid('test');
      const sessId = uid('sess');
      const created: Test = {
        id,
        workspaceId,
        name: input.name?.trim() || '新測試案例',
        description: input.description ?? '',
        kind: input.kind ?? 'test',
        slug: input.slug,
        tags: [],
        metadataRevision: 1,
        publishedVersionId: null,
        activeEditingSession: { id: sessId, status: 'active', draftRevision: 1, updatedAt: nowIso() },
      };
      tests.unshift(created);
      sessionsByTest.set(id, {
        id: sessId,
        testId: id,
        workspaceId,
        status: 'active',
        sourceVersionId: null,
        sourceVersion: null,
        conversationId: uid('conv'),
        conversationSummary: null,
        contextRevision: 1,
        workflowSequence: 1,
        draft: {
          testId: id,
          revision: 1,
          script: `import { test, expect } from '@playwright/test';\n\ntest('${created.name}', async ({ page }) => {\n  await page.goto('/');\n});`,
          updatedAt: nowIso(),
          editingSessionId: sessId,
          scriptOrigin: 'ai',
        },
        summary: null,
        pendingRunIds: [],
        reclaimPending: false,
        publishedVersionId: null,
        createdAt: nowIso(),
        closedAt: null,
      });
      conversationsBySession.set(sessId, []);
      return { ...created };
    },
    async updateTestMetadata(testId: string, patch) {
      requireUser();
      const t = tests.find((item) => item.id === testId);
      if (!t) throw demoError('找不到測試案例。', 'NOT_FOUND', 404);
      if (patch.description !== undefined) t.description = patch.description;
      if (patch.tags !== undefined) t.tags = [...patch.tags];
      t.metadataRevision = (t.metadataRevision ?? 1) + 1;
      return { ...t };
    },
    async createRun(testId: string, _signal, options) {
      requireUser();
      const t = tests.find((item) => item.id === testId);
      if (!t) throw demoError('找不到測試案例。', 'NOT_FOUND', 404);
      const run: Run = {
        id: uid('run'),
        testId,
        workspaceId: t.workspaceId,
        versionId: options?.versionId ?? t.publishedVersionId ?? undefined,
        status: 'succeeded',
        kind: 'run',
        createdAt: nowIso(),
        startedAt: nowIso(),
        finishedAt: nowIso(),
        scriptOrigin: 'ai',
        customReportEnabled: options?.customReport,
        reportUrl: `/api/runs/${uid('rep')}/report.html`,
      };
      runs.unshift(run);
      return run;
    },
    async listRuns(testId: string) {
      return runs.filter((r) => r.testId === testId);
    },
    async listRunSummaries(testId: string, query) {
      const matched = runs.filter((r) => {
        if (r.testId !== testId) return false;
        if ('ids' in query) return query.ids.includes(r.id);
        if (query.scope === 'formal') return r.kind === 'run';
        if (query.scope === 'editing') {
          return (r.kind === 'author' || r.kind === 'validation') &&
            (query.editingSessionId === undefined || r.editingSessionId === query.editingSessionId);
        }
        return true;
      });
      return { items: matched, nextAfter: null };
    },
    async listWorkspaceRunActivity(workspaceId: string, testIds?: readonly string[]): Promise<WorkspaceRunActivity[]> {
      return runs
        .filter((r) => r.workspaceId === workspaceId && r.testId !== null && (!testIds || testIds.includes(r.testId)))
        .map((r) => ({
          id: r.id,
          testId: r.testId!,
          status: r.status,
          createdAt: r.createdAt,
          startedAt: r.startedAt,
          finishedAt: r.finishedAt,
          reportUrl: r.reportUrl,
          kind: r.kind,
          draftRevision: r.draftRevision,
          editingSessionId: r.editingSessionId,
          authorMode: r.authorMode,
        }));
    },
    async getWorkspaceActivitySnapshot(workspaceId: string) {
      const wsTests = tests.filter((t) => t.workspaceId === workspaceId && !t.archived);
      const testIds = wsTests.map((t) => t.id);
      const items = await api.listWorkspaceRunActivity(workspaceId, testIds);
      return { testIds, items, cursor: 'demo-cursor-1', nextAfter: null };
    },
    async getWorkspaceActivityChanges(workspaceId: string, cursor: string) {
      const snap = await api.getWorkspaceActivitySnapshot(workspaceId);
      return {
        testIds: snap.testIds,
        items: snap.items,
        completed: [],
        formalChanged: false,
        cursor,
        hasMore: false,
      };
    },
    async listWorkspaceFormalRuns(workspaceId: string) {
      const formal = runs.filter((r) => r.workspaceId === workspaceId && r.kind === 'run' && r.testId !== null)
        .sort((a, b) => b.createdAt.localeCompare(a.createdAt));
      const items: WorkspaceNamedRunActivity[] = formal.map((r) => {
        const test = tests.find((t) => t.id === r.testId);
        return {
          id: r.id,
          testId: r.testId!,
          testName: test?.name ?? r.testId!,
          status: r.status,
          createdAt: r.createdAt,
          startedAt: r.startedAt,
          finishedAt: r.finishedAt,
          reportUrl: r.reportUrl,
          kind: r.kind,
        };
      });
      const passed = items.filter((i) => i.status === 'succeeded').length;
      const unsuccessful = items.filter((i) => i.status === 'failed' || i.status === 'timed_out').length;
      return { items, nextAfter: null, weekly: { total: items.length, passed, unsuccessful } };
    },
    async getRun(runId: string) {
      const found = runs.find((r) => r.id === runId);
      if (!found) throw demoError('找不到執行紀錄。', 'NOT_FOUND', 404);
      return { ...found };
    },
    async getRunArtifacts(): Promise<RunArtifact[]> {
      return [];
    },
    async getDraft(testId: string, editingSessionId: string): Promise<Draft> {
      const sess = sessionsByTest.get(testId);
      if (!sess || sess.id !== editingSessionId || !sess.draft) {
        throw demoError('找不到草稿。', 'NOT_FOUND', 404);
      }
      return { ...sess.draft };
    },
    async saveDraft(testId: string, editingSessionId: string, _revision: number, script: string, _signal, module) {
      const sess = sessionsByTest.get(testId);
      if (!sess || sess.id !== editingSessionId || !sess.draft) {
        throw demoError('找不到草稿。', 'NOT_FOUND', 404);
      }
      sess.draft = {
        ...sess.draft,
        revision: sess.draft.revision + 1,
        script,
        updatedAt: nowIso(),
        validationRunId: undefined,
        validationStatus: undefined,
        scriptOrigin: 'manual',
        ...(module ? { module } : {}),
      };
      sess.summary = null;
      const test = tests.find((t) => t.id === testId);
      if (test?.activeEditingSession) test.activeEditingSession.draftRevision = sess.draft.revision;
      return { ...sess.draft };
    },
    async validateDraft(testId: string, editingSessionId: string, revision: number) {
      const sess = sessionsByTest.get(testId);
      const t = tests.find((item) => item.id === testId);
      const runId = uid('run-val');
      const run: Run = {
        id: runId,
        testId,
        workspaceId: t?.workspaceId ?? 'ws-shop',
        status: 'succeeded',
        kind: 'validation',
        draftRevision: revision,
        editingSessionId,
        createdAt: nowIso(),
        startedAt: nowIso(),
        finishedAt: nowIso(),
        scriptOrigin: sess?.draft?.scriptOrigin ?? 'ai',
        reportUrl: `/api/runs/${runId}/report.html`,
      };
      runs.unshift(run);
      if (sess?.draft) {
        sess.draft.validationRunId = runId;
        sess.draft.validationStatus = 'succeeded';
        sess.draft.reportUrl = run.reportUrl;
      }
      return run;
    },
    async publishTest(testId: string, editingSessionId: string, _revision: number, summaryRunId: string) {
      const t = tests.find((item) => item.id === testId);
      const sess = sessionsByTest.get(testId);
      if (!t || !sess || sess.id !== editingSessionId || !sess.draft) {
        throw demoError('無法發佈測試版本。', 'BAD_REQUEST', 400, 'resource_state_changed');
      }
      const existing = versionsByTest.get(testId) ?? [];
      const version: Version = {
        id: uid('ver'),
        testId,
        revision: existing.length + 1,
        script: sess.draft.script,
        createdAt: nowIso(),
        validationRunId: sess.draft.validationRunId ?? 'run-val-demo',
        description: sess.summary?.description ?? t.description,
        backgroundSummary: sess.summary?.backgroundSummary ?? '',
        suggestedTags: sess.summary?.suggestedTags,
        summaryRunId,
        editingSessionId,
        scriptOrigin: sess.draft.scriptOrigin,
      };
      existing.unshift(version);
      versionsByTest.set(testId, existing);
      t.publishedVersionId = version.id;
      t.activeEditingSession = null;
      sess.status = 'published';
      sess.publishedVersionId = version.id;
      sess.closedAt = nowIso();
      return version;
    },
    async listVersions(testId: string) {
      return [...(versionsByTest.get(testId) ?? [])];
    },
    async listVersionSummaries(testId: string) {
      const list = versionsByTest.get(testId) ?? [];
      const items: VersionSummary[] = list.map((v, idx) => ({
        id: v.id,
        testId: v.testId,
        revision: v.revision,
        createdAt: v.createdAt,
        validationRunId: v.validationRunId,
        description: v.description,
        scriptOrigin: v.scriptOrigin,
        previousVersionId: list[idx + 1]?.id ?? null,
        hasCustomReport: v.hasCustomReport,
      }));
      return { items, nextAfter: null };
    },
    async getVersion(testId: string, versionId: string) {
      const found = (versionsByTest.get(testId) ?? []).find((v) => v.id === versionId);
      if (!found) throw demoError('找不到版本。', 'NOT_FOUND', 404);
      return { ...found };
    },
    async getVersionConversation(): Promise<VersionConversationPage> {
      return { messages: [], nextCursor: null };
    },
    async cancelRun(runId: string) {
      const found = runs.find((r) => r.id === runId);
      if (!found) throw demoError('找不到任務。', 'NOT_FOUND', 404);
      found.status = 'cancelled';
      return { ...found };
    },
    async getConversation(testId: string, editingSessionId: string): Promise<Conversation> {
      return {
        id: `conv-${editingSessionId}`,
        testId,
        editingSessionId,
        messages: [...(conversationsBySession.get(editingSessionId) ?? [])],
      };
    },
    async getConversationPage(testId: string, editingSessionId: string): Promise<ConversationPage> {
      const msgs = conversationsBySession.get(editingSessionId) ?? [];
      return {
        id: `conv-${editingSessionId}`,
        testId,
        editingSessionId,
        messages: msgs.map((m, i) => ({
          id: m.id,
          role: m.role,
          content: m.content,
          createdAt: m.createdAt,
          runId: m.runId,
          baseRevision: m.baseRevision,
          appliedRevision: m.appliedRevision,
          validationRunId: m.validationRunId,
          newTestNeeded: m.newTestNeeded,
          sequence: String(i + 1),
          hasProposedScript: Boolean(m.proposedScript),
        })),
        nextCursor: null,
      };
    },
    async getConversationScript(_testId: string, editingSessionId: string, _convId: string, messageId: string) {
      const msgs = conversationsBySession.get(editingSessionId) ?? [];
      const msg = msgs.find((m) => m.id === messageId);
      return { baseScript: msg?.baseScript, resultScript: msg?.proposedScript };
    },
    async sendMessage(testId: string, editingSessionId: string, content: string, revision: number) {
      const t = tests.find((item) => item.id === testId);
      const sess = sessionsByTest.get(testId);
      const msgs = conversationsBySession.get(editingSessionId) ?? [];
      msgs.push({ id: uid('msg'), role: 'user', content, createdAt: nowIso() });
      const nextRev = revision + 1;
      const prevScript = sess?.draft?.script ?? '';
      const updatedScript = `${prevScript}\n// 示範補充需求：${content.replace(/\s+/g, ' ').slice(0, 48)}`;
      const runId = uid('run-author');
      const run: Run = {
        id: runId,
        testId,
        workspaceId: t?.workspaceId ?? 'ws-shop',
        status: 'succeeded',
        kind: 'author',
        authorMode: 'edit',
        draftRevision: nextRev,
        editingSessionId,
        createdAt: nowIso(),
        startedAt: nowIso(),
        finishedAt: nowIso(),
        scriptOrigin: 'ai',
      };
      runs.unshift(run);
      if (sess?.draft) {
        sess.draft.revision = nextRev;
        sess.draft.script = updatedScript;
        sess.draft.updatedAt = nowIso();
        sess.summary = {
          runId: uid('run-sum'),
          status: 'succeeded',
          revision: nextRev,
          validationRunId: runId,
          name: t?.name,
          description: `已依最新需求更新測試腳本：${content}`,
          backgroundSummary: '示範模式自動更新摘要。',
          validForCurrentDraft: true,
        };
      }
      msgs.push({
        id: uid('msg'),
        role: 'assistant',
        content: `已依據您的說明「${content}」更新草稿（rev ${nextRev}），並完成示範驗證。`,
        createdAt: nowIso(),
        runId,
        baseRevision: revision,
        appliedRevision: nextRev,
        baseScript: prevScript,
        proposedScript: updatedScript,
      });
      conversationsBySession.set(editingSessionId, msgs);
      return { conversationId: `conv-${editingSessionId}`, run };
    },
    async decideSimilarTest(testId: string) {
      const t = tests.find((item) => item.id === testId) ?? tests[0];
      return { test: t };
    },
    async startEditingSession(testId: string) {
      const existing = sessionsByTest.get(testId);
      if (existing && existing.status === 'active') return { ...existing };
      const t = tests.find((item) => item.id === testId);
      if (!t) throw demoError('找不到測試案例。', 'NOT_FOUND', 404);
      const sessId = uid('sess');
      const latestVer = (versionsByTest.get(testId) ?? [])[0];
      const created: EditingSession = {
        id: sessId,
        testId,
        workspaceId: t.workspaceId,
        status: 'active',
        sourceVersionId: latestVer?.id ?? null,
        sourceVersion: latestVer
          ? { id: latestVer.id, description: latestVer.description, backgroundSummary: latestVer.backgroundSummary }
          : null,
        conversationId: uid('conv'),
        conversationSummary: null,
        contextRevision: 1,
        workflowSequence: 1,
        draft: {
          testId,
          revision: 1,
          script: latestVer?.script ?? `import { test } from '@playwright/test';\ntest('${t.name}', async () => {});`,
          updatedAt: nowIso(),
          editingSessionId: sessId,
          scriptOrigin: 'ai',
        },
        summary: null,
        pendingRunIds: [],
        reclaimPending: false,
        publishedVersionId: null,
        createdAt: nowIso(),
        closedAt: null,
      };
      sessionsByTest.set(testId, created);
      conversationsBySession.set(sessId, []);
      t.activeEditingSession = { id: sessId, status: 'active', draftRevision: 1, updatedAt: nowIso() };
      return { ...created };
    },
    async getActiveEditingSession(testId: string) {
      const found = sessionsByTest.get(testId);
      return found && found.status === 'active' ? { ...found } : null;
    },
    async getEditingSession(testId: string, sessionId: string) {
      const found = sessionsByTest.get(testId);
      if (!found || found.id !== sessionId) throw demoError('找不到編輯週期。', 'NOT_FOUND', 404);
      return { ...found };
    },
    async discardEditingSession(testId: string, sessionId: string) {
      const found = sessionsByTest.get(testId);
      if (!found || found.id !== sessionId) throw demoError('找不到編輯週期。', 'NOT_FOUND', 404);
      found.status = 'discarded';
      found.closedAt = nowIso();
      const t = tests.find((item) => item.id === testId);
      if (t) t.activeEditingSession = null;
      return { ...found };
    },
    async replaceDraftWithNewTest(testId: string) {
      const src = tests.find((item) => item.id === testId) ?? tests[0];
      const created = await api.createTest(src.workspaceId, { name: '新建立測試案例' });
      return { sourceTest: src, test: created };
    },
    async requestSummary(testId: string, editingSessionId: string, revision: number, validationRunId: string) {
      const sess = sessionsByTest.get(testId);
      const t = tests.find((item) => item.id === testId);
      const runId = uid('run-sum');
      const run: Run = {
        id: runId,
        testId,
        workspaceId: t?.workspaceId ?? 'ws-shop',
        status: 'succeeded',
        kind: 'author',
        authorMode: 'summary',
        draftRevision: revision,
        editingSessionId,
        createdAt: nowIso(),
        startedAt: nowIso(),
        finishedAt: nowIso(),
        scriptOrigin: 'ai',
      };
      runs.unshift(run);
      if (sess) {
        sess.summary = {
          runId,
          status: 'succeeded',
          revision,
          validationRunId,
          name: t?.name,
          description: t?.description || '已完成驗收摘要。',
          backgroundSummary: '示範模式摘要已就緒，可進行簽收發佈。',
          validForCurrentDraft: true,
        };
      }
      return run;
    },
    draftCustomReport: {
      async getState(_testId: string, sessionId: string) {
        return (
          customReportStates.get(sessionId) ?? {
            draftRevision: 3,
            stateRevision: 1,
            validationReady: true,
            behaviorConfirmed: false,
            decision: 'undecided',
          }
        );
      },
      async decide(_testId: string, sessionId: string, input) {
        const next: DraftCustomReportState = {
          draftRevision: input.revision,
          stateRevision: input.stateRevision + 1,
          validationReady: true,
          behaviorConfirmed: input.action === 'confirm_behavior' || input.action !== 'discard',
          decision: input.action === 'configure' ? 'configure' : input.action === 'skip' ? 'skip' : 'undecided',
        };
        customReportStates.set(sessionId, next);
        return next;
      },
      async createPreview(_testId: string, _sessionId: string, input): Promise<CustomReportPreview> {
        return {
          id: uid('prev'),
          draftRevision: input.revision,
          evidenceRunId: 'run-checkout-val-3',
          settings: { schemaVersion: 1, items: [] },
          status: 'ready',
          runStatus: 'succeeded',
        };
      },
      async getPreview(_testId: string, _sessionId: string, previewId: string): Promise<CustomReportPreview> {
        return {
          id: previewId,
          draftRevision: 3,
          evidenceRunId: 'run-checkout-val-3',
          settings: { schemaVersion: 1, items: [] },
          status: 'ready',
          runStatus: 'succeeded',
        };
      },
      async adopt(_testId: string, sessionId: string, input) {
        const next: DraftCustomReportState = {
          draftRevision: input.revision,
          stateRevision: input.stateRevision + 1,
          validationReady: true,
          behaviorConfirmed: true,
          decision: 'configure',
          adoptedPreviewId: input.previewId,
        };
        customReportStates.set(sessionId, next);
        return next;
      },
    },
    async getPlan(): Promise<Plan | null> {
      return null;
    },
    async savePlan(testId: string, input): Promise<Plan> {
      return {
        id: 'plan-1',
        testId,
        editingSessionId: input.editingSessionId,
        revision: input.planRevision + 1,
        baseRevision: input.revision,
        contextRevision: 1,
        status: 'draft',
        stages: input.stages.map((s) => ({ ...s, status: 'pending' })),
      };
    },
    async getStageRetry(): Promise<StageRetry> {
      return { eligible: false, reason: 'plan_not_stopped', planRevision: 1, source: null };
    },
    async continuePlanStage(planId: string): Promise<Plan> {
      throw demoError(`Demo plan ${planId} unavailable`, 'NOT_FOUND', 404);
    },
    async retryStage(planId: string): Promise<Plan> {
      throw demoError(`Demo plan ${planId} unavailable`, 'NOT_FOUND', 404);
    },
    async splitPlanStage(planId: string): Promise<Plan> {
      throw demoError(`Demo plan ${planId} unavailable`, 'NOT_FOUND', 404);
    },
    async confirmPlan(planId: string): Promise<Plan> {
      throw demoError(`Demo plan ${planId} unavailable`, 'NOT_FOUND', 404);
    },
    async cancelPlan(planId: string): Promise<Plan> {
      throw demoError(`Demo plan ${planId} unavailable`, 'NOT_FOUND', 404);
    },
    async getPlanSummary(): Promise<PlanSummary | null> {
      return null;
    },
    async requestPlanSummary(): Promise<Run> {
      throw demoError('Demo plan summary unavailable', 'NOT_FOUND', 404);
    },
    async publishPlan() {
      throw demoError('Demo plan publish unavailable', 'NOT_FOUND', 404);
    },
    async continueAuthor(runId: string, editingSessionId: string, revision: number) {
      const run: Run = {
        id: runId,
        testId: 'test-checkout',
        workspaceId: 'ws-shop',
        status: 'succeeded',
        kind: 'author',
        draftRevision: revision,
        editingSessionId,
        createdAt: nowIso(),
        scriptOrigin: 'ai',
      };
      return { run, conversationId: `conv-${editingSessionId}` };
    },
    async interactiveApprovals() {
      return { runProfiles: [], items: [] };
    },
    async approveRun() {
      return { approvalId: 'appr-1', approvalExpiresAt: nowIso(15) };
    },
    async interactiveReview(workspaceId: string, userId: string) {
      return {
        reviewId: 'rev-1',
        workspaceId,
        profileId: 'default',
        userId,
        status: 'approved',
        name: '示範審查',
        description: '示範審查資料',
        sources: [],
        effects: [],
        missing: [],
      };
    },
  };

  return api;
}
