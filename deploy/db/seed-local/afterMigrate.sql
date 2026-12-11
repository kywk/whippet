INSERT INTO workspaces(id, name, lifecycle)
VALUES ('00000000-0000-4000-8000-000000000001', '預設 Workspace', 'draft')
ON CONFLICT DO NOTHING;

INSERT INTO tests(id, workspace_id, name, description) VALUES
('10000000-0000-4000-8000-000000000001', '00000000-0000-4000-8000-000000000001',
 '固定頁面：成功範例', '使用 page.setContent 驗證本地 HTML，不需要外網。'),
('10000000-0000-4000-8000-000000000002', '00000000-0000-4000-8000-000000000001',
 '固定頁面：斷言失敗範例', '刻意斷言錯誤文字，供整合驗證 failed 狀態與報告。')
ON CONFLICT DO NOTHING;

INSERT INTO test_versions(id, test_id, version, description, background_summary, script_origin, script, timeout_ms, workspace_settings) VALUES
('20000000-0000-4000-8000-000000000001', '10000000-0000-4000-8000-000000000001', 1, '確認本機頁面的標題與按鈕。', '使用固定 HTML，不連線至外部網站。', 'manual',
$spec$import { test, expect } from '@playwright/test';

test('Whippet local smoke succeeds', async ({ page }) => {
  await page.setContent('<!doctype html><html><head><title>Whippet</title></head><body><h1>Whippet ready</h1><button>Run test</button></body></html>');
  await expect(page.getByRole('heading')).toHaveText('Whippet ready');
  await expect(page.getByRole('button', { name: 'Run test' })).toBeVisible();
});
$spec$, 60000, '{"revision":1,"sites":[],"defaultTestUrl":"","timeoutMs":60000}'),
('20000000-0000-4000-8000-000000000002', '10000000-0000-4000-8000-000000000002', 1, '驗證失敗斷言會產生報告。', '使用固定 HTML 與刻意不符的標題。', 'manual',
$spec$import { test, expect } from '@playwright/test';

test('Whippet deliberate assertion failure', async ({ page }) => {
  await page.setContent('<!doctype html><html><body><h1>Whippet ready</h1></body></html>');
  await expect(page.getByRole('heading')).toHaveText('Deliberately incorrect heading', { timeout: 1000 });
});
$spec$, 60000, '{"revision":1,"sites":[],"defaultTestUrl":"","timeoutMs":60000}')
ON CONFLICT DO NOTHING;

UPDATE tests SET published_version_id = '20000000-0000-4000-8000-000000000001'
WHERE id = '10000000-0000-4000-8000-000000000001' AND published_version_id IS NULL;
UPDATE tests SET published_version_id = '20000000-0000-4000-8000-000000000002'
WHERE id = '10000000-0000-4000-8000-000000000002' AND published_version_id IS NULL;

INSERT INTO conversations(id,workspace_id,owner_type) VALUES
 ('00000000-0000-4000-8000-000000000002','00000000-0000-4000-8000-000000000001','workspace') ON CONFLICT DO NOTHING;

INSERT INTO platform_users(id, display_name, site_role) VALUES
    ('dev-admin', 'Super Admin', 'superadmin'),
    ('dev-site-admin', 'Site Admin', 'site_admin'),
    ('dev-workspace-admin', 'Workspace Admin', 'none'),
    ('dev-qa', 'QA User', 'none') ON CONFLICT DO NOTHING;

INSERT INTO workspace_memberships(workspace_id, user_id, role)
SELECT w.id, defaults.user_id, defaults.role
FROM workspaces w
CROSS JOIN (VALUES ('dev-workspace-admin', 'workspace_admin'), ('dev-qa', 'qa'))
    AS defaults(user_id, role) WHERE w.id='00000000-0000-4000-8000-000000000001' ON CONFLICT DO NOTHING;
