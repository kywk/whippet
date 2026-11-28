"""Exercise the TEAM-2 Web entry with intercepted v16 responses."""

import argparse
from copy import deepcopy
import json
from pathlib import Path
from urllib.parse import urlsplit
from uuid import UUID

from playwright.sync_api import expect, sync_playwright


parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--url', default='http://127.0.0.1:17653', help='Running Web preview with VITE_USE_MOCK=false.')
parser.add_argument('--fixture', type=Path, default=Path(__file__).resolve().parents[3] / 'contracts/testdata/agent-team.json')
parser.add_argument('--chromium-executable')
args = parser.parse_args()

contract = json.loads(args.fixture.read_text(encoding='utf-8'))
assert contract['contractVersion'] == 16
cases = {case['id']: case for case in contract['cases']}
scope = contract['actors']['supervisorA']['workspaceId']
scope_name = '團隊驗收 Workspace'
path = '/api/admin/ai/team'
registration = cases['register_supervisor_without_key']['response']['result']['structuredContent']['context']


def supervisor(actor, name, assigned):
    context = deepcopy(registration)
    identity = contract['actors'][actor]
    workspace = context['workspace']
    workspace.update(connection='online', tokenId=identity['tokenId'], readiness='ready', reasons=[], allowedOperations=[])
    workspace['capabilities'].update(maxWorkers=2, maxLaunches=0)
    workspace['capacity'].update(assignedWorkers=assigned, launchable=0, dispatchable=0)
    return {
        'id': identity['supervisorId'], 'name': name, 'enabled': True, 'revision': 1,
        'workspaceIds': [scope], 'operations': ['cancel'], 'limits': {'workers': assigned, 'launches': 0},
        'model': context['model'], 'workspaces': [workspace],
    }


def identity(user_id):
    admin = user_id == 'dev-admin'
    return {
        'id': user_id, 'name': 'Super Admin' if admin else 'Site Manager', 'role': 'superadmin' if admin else 'site_admin',
        'permissions': {
            'createWorkspace': True, 'manageUsers': True, 'manageSuperAdmins': admin, 'manageSiteWorkspaces': True,
            'manageSiteRoles': admin, 'manageAIResources': admin,
        },
    }


workspace = {
    'id': scope, 'name': scope_name, 'revision': 1, 'sites': [], 'defaultTestUrl': '', 'timeoutMs': 60000,
    'authorEngine': 'builtin', 'lifecycle': 'active', 'authorizationRevision': 1, 'scopeStatus': 'confirmed',
    'settings': None, 'conversationId': scope, 'activeRunId': None, 'siteReadiness': [], 'currentProposal': None, 'roles': [],
    'secretsAvailable': False, 'executionAvailable': False, 'unavailableReason': None,
    'permissions': {'manageTests': False, 'manageSettings': True, 'manageMembers': True, 'manageWorkspaceAdmins': True, 'manageAgentTokens': True},
}
a, b = supervisor('supervisorA', '主管 A', 1), supervisor('supervisorB', '主管 B', 0)
managed = cases['launch_managed_worker']['response']['result']['structuredContent']['worker']
node_receipt = cases['create_node']['response']['bodySubset']
worker_receipt = cases['enroll_external_worker']['response']['bodySubset']
node = {**node_receipt['node'], 'lastActivityAt': None, 'control': 'enabled', 'operations': []}
full_node = {
    **node, 'id': 'node-full', 'connection': 'online', 'operations': ['launch'],
    'capacity': {'total': 1, 'occupied': 1, 'available': 0},
}
legacy_node = {**node, 'id': 'legacy-manager', 'workspaceIds': None, 'accessTokenId': None}
external = {**worker_receipt['worker']}
nodes, workers = [full_node, legacy_node], [managed]
routing = {'workspaceId': scope, 'revision': 1, 'runKinds': []}
session = None
team_calls = []
assignment_attempts = []
unknown_requests = []


def respond(route):
    global session, routing
    request = route.request
    method, endpoint = request.method, urlsplit(request.url).path
    body = request.post_data_json if request.post_data else None

    def reply(value, status=200):
        route.fulfill(status=status, json=value)

    if endpoint == '/api/dev-login' and method == 'POST':
        session = body['userId']
        return reply({'user': identity(session)})
    if endpoint == '/api/me':
        return reply({'user': identity(session)} if session else {'error': {'code': 'unauthorized'}}, 200 if session else 401)
    if endpoint == '/api/workspaces':
        return reply({'items': [workspace]})
    if endpoint == f'/api/workspaces/{scope}/run-activity' and method == 'GET':
        return reply({'items': []})
    if endpoint in ('/api/admin/workspaces', '/api/admin/ai/resources'):
        return reply({'items': [], 'nextAfter': None})
    if endpoint.startswith(path + '/'):
        team_calls.append((method, endpoint))
        if session != 'dev-admin':
            return reply({'error': {'code': 'forbidden'}}, 403)
    if endpoint == path + '/supervisors' and method == 'GET':
        return reply({'items': [a, b], 'nextAfter': None})
    if endpoint == path + '/supervisors/' + b['id'] and method == 'PUT':
        assert body == {'revision': 1, 'name': b['name'], 'enabled': True, 'workspaceIds': [scope],
                        'limits': {'workers': 1, 'launches': 0}, 'operations': ['cancel', 'dispatch']}
        b.update(operations=body['operations'], limits=body['limits'], revision=2)
        return reply(b)
    if endpoint in (path + '/nodes', path + '/workers') and method == 'GET':
        return reply({'items': nodes if endpoint.endswith('/nodes') else workers, 'nextAfter': None})
    if endpoint == path + '/nodes' and method == 'POST':
        assert body == {**cases['create_node']['request']['body'], 'requestId': body['requestId']}
        assert UUID(body['requestId']).version == 4
        nodes.append(node)
        return reply({'node': node, 'access': {**node_receipt['access'], 'token': 'synthetic-new-node'}}, 201)
    if endpoint == path + '/workers' and method == 'POST':
        assert body == {**cases['enroll_external_worker']['request']['body'], 'requestId': body['requestId']}
        assert UUID(body['requestId']).version == 4
        workers.append(external)
        return reply({'worker': external, 'access': {**worker_receipt['access'], 'token': 'synthetic-new-worker'}}, 201)
    if endpoint == path + '/nodes/legacy-manager/access' and method == 'POST':
        assert set(body) == {'requestId', 'expectedTokenId'} and body['expectedTokenId'] is None
        assert UUID(body['requestId']).version == 4
        legacy_node['accessTokenId'] = '21000000-0000-4000-8000-000000000055'
        return reply({'access': {'tokenId': legacy_node['accessTokenId'], 'url': node_receipt['access']['url'],
                                 'token': 'synthetic-legacy-node'}}, 201)
    if endpoint == cases['assign_external_worker']['request']['path'] and method == 'PUT':
        assert body == cases['assign_external_worker']['request']['body']
        assignment_attempts.append(body)
        if len(assignment_attempts) == 1:
            b['workspaces'][0]['capacity']['assignedWorkers'] = 1
            return reply({'error': {'code': 'quota_exhausted'}}, 409)
        external.update(**cases['assign_external_worker']['response']['bodySubset'])
        external.update(reasons=['waiting_connection'], allowedActions=['assign'])
        return reply(external)
    if endpoint == path + f'/workspaces/{scope}/routing':
        if method == 'PUT':
            assert body == cases['opt_in_team_routing']['request']['body']
            routing = cases['opt_in_team_routing']['response']['body']
        return reply(routing)
    unknown_requests.append((method, endpoint))
    reply({'error': {'code': 'not_found'}}, 404)


def check_receipt(dialog, token, url):
    expect(dialog.get_by_role('heading', name='專用憑證收據')).to_be_visible()
    expect(dialog.get_by_text(url, exact=True)).to_be_visible()
    expect(dialog.get_by_label('一次性接入 Token')).to_have_value(token)
    dialog.get_by_role('button', name='清除明文').click()
    expect(dialog.get_by_label('一次性接入 Token')).to_have_count(0)
    dialog.get_by_role('button', name='完成').click()


with sync_playwright() as playwright:
    browser = playwright.chromium.launch(headless=True, executable_path=args.chromium_executable)
    try:
        page = browser.new_page()
        page.set_default_timeout(6000)
        errors = []
        page.on('pageerror', lambda error: errors.append(str(error)))
        page.route('**/api/**', respond)
        page.goto(args.url)
        page.get_by_label('開發身分').select_option('dev-admin')
        page.get_by_role('button', name='登入', exact=True).click()
        page.get_by_role('button', name='更多功能').click()
        page.get_by_role('button', name='全站管理', exact=True).click()
        page.get_by_role('link', name='AI Manager', exact=True).click()
        page.get_by_role('link', name='團隊資源', exact=True).click()
        page.get_by_label('依 Workspace 篩選').select_option(scope)

        def row(name):
            return page.locator('.ai-team-list > li').filter(has=page.get_by_role('heading', name=name, exact=True))

        expect(row('node-full').get_by_text('無可用名額（0）', exact=True)).to_be_visible()
        expect(row('legacy-manager').get_by_text('未知', exact=True)).to_be_visible()
        expect(row(managed['name']).get_by_text('受管 Worker · 節點 node-a · 建立者 主管 A', exact=True)).to_be_visible()
        expect(row(managed['name']).get_by_role('button', name='核發專用憑證')).to_have_count(0)
        dialog = page.get_by_role('dialog')
        page.get_by_role('button', name='建立執行節點', exact=True).click()
        dialog.get_by_label('節點 ID').fill('node-a')
        expect(dialog.get_by_role('checkbox', name=scope_name)).to_be_checked()
        dialog.get_by_role('button', name='建立執行節點', exact=True).click()
        check_receipt(dialog, 'synthetic-new-node', node_receipt['access']['url'])
        expect(row('node-a').get_by_text('已核發專用憑證', exact=True)).to_be_visible()

        row('legacy-manager').get_by_role('button', name='核發專用憑證（legacy-manager）').click()
        dialog.get_by_role('button', name='核發專用憑證', exact=True).click()
        check_receipt(dialog, 'synthetic-legacy-node', node_receipt['access']['url'])

        page.get_by_role('button', name='登錄外部 Worker', exact=True).click()
        dialog.get_by_label('Worker 名稱').fill(external['name'])
        expect(dialog.get_by_label('Workspace', exact=True)).to_have_value(scope)
        dialog.get_by_role('button', name='登錄外部 Worker', exact=True).click()
        check_receipt(dialog, 'synthetic-new-worker', worker_receipt['access']['url'])
        worker_row = row(external['name'])
        expect(worker_row.get_by_text('外部 Worker · 已核發專用憑證', exact=True)).to_be_visible()
        assign = worker_row.get_by_role('button', name='指派 Worker')
        assign.click()
        expect(dialog.get_by_text('目前沒有可指派的主管名額。')).to_be_visible()
        expect(dialog.get_by_role('button', name='確認指派')).to_be_disabled()
        assert not assignment_attempts
        dialog.get_by_role('button', name='返回').click()

        page.get_by_role('link', name='AI 主管名冊', exact=True).click()
        page.get_by_role('button', name='配置 Workspace（主管 B）', exact=True).click()
        dialog.get_by_label('Worker 管理上限').fill('1')
        expect(dialog.get_by_label('Worker 啟動上限')).to_have_value('0')
        dialog.get_by_role('checkbox', name='派工', exact=True).check()
        dialog.get_by_role('button', name='儲存 Workspace 配置').click()
        expect(page.get_by_text('已更新 主管 B 的 Workspace 配置與配額。', exact=True)).to_be_visible()
        page.get_by_role('link', name='團隊資源', exact=True).click()
        page.get_by_label('依 Workspace 篩選').select_option(scope)
        assign.click()
        candidates = dialog.get_by_label('直屬主管')
        expect(candidates.locator(f'option[value="{a["id"]}"]')).to_be_disabled()
        candidates.select_option(b['id'])
        dialog.get_by_role('button', name='確認指派').click()
        expect(dialog.get_by_role('alert')).to_contain_text('quota_exhausted')
        expect(dialog.get_by_role('button', name='確認指派')).to_be_disabled()
        dialog.get_by_role('button', name='返回').click()

        b['workspaces'][0]['capacity']['assignedWorkers'] = 0
        page.get_by_role('button', name='重新載入', exact=True).click()
        assign.click()
        candidates.select_option(b['id'])
        dialog.get_by_role('button', name='確認指派').click()
        expect(worker_row.get_by_text('直屬主管 主管 B', exact=False)).to_be_visible()
        expect(worker_row.get_by_role('button', name='指派 Worker')).to_have_count(0)

        page.get_by_role('checkbox', name='AI 撰寫', exact=True).check()
        page.get_by_role('button', name='儲存團隊路由').click()
        expect(page.get_by_text('已儲存團隊路由。', exact=True)).to_be_visible()
        for token in ('synthetic-new-node', 'synthetic-new-worker', 'synthetic-legacy-node'):
            assert token not in page.content()

        before = len(team_calls)
        session = 'dev-site-admin'
        page.reload(wait_until='networkidle')
        expect(page.get_by_role('heading', name='無法開啟管理頁面')).to_be_visible()
        assert len(team_calls) == before
        assert not errors, errors
        assert not unknown_requests, unknown_requests
        assert len(assignment_attempts) == 2
        print('TEAM-2 Chromium smoke passed with intercepted v16 HTTP')
    finally:
        browser.close()
