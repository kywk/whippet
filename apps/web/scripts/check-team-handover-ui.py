"""Exercise TEAM-3 in a production Web preview with intercepted v16 HTTP."""

import argparse
from copy import deepcopy
import json
from pathlib import Path
from urllib.parse import parse_qs, urlsplit
from uuid import UUID

from playwright.sync_api import expect, sync_playwright


parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--url', default='http://127.0.0.1:17653')
parser.add_argument('--fixture', type=Path, default=Path(__file__).resolve().parents[3] / 'contracts/testdata/agent-team.json')
parser.add_argument('--chromium-executable')
args = parser.parse_args()

contract = json.loads(args.fixture.read_text(encoding='utf-8'))
assert contract['contractVersion'] == 16
cases = {case['id']: case for case in contract['cases']}
scope = contract['actors']['supervisorA']['workspaceId']
other_scope = '11000000-0000-4000-8000-000000000099'
path = '/api/admin/ai/team'
time = '2026-11-28T08:00:00Z'
test_id = '20000000-0000-4000-8000-000000000001'
registration = cases['register_supervisor_without_key']['response']['result']['structuredContent']['context']


def supervisor(actor, name, assigned):
    identity = contract['actors'][actor]
    workspace = deepcopy(registration['workspace'])
    workspace.update(connection='online', tokenId=identity['tokenId'], readiness='ready', reasons=[], allowedOperations=[])
    workspace['capabilities'].update(maxWorkers=3, maxLaunches=1)
    workspace['capacity'].update(assignedWorkers=assigned, launchable=0, dispatchable=0)
    return {'id': identity['supervisorId'], 'name': name, 'enabled': True, 'revision': 1,
            'workspaceIds': [scope], 'operations': ['cancel', 'stop'], 'limits': {'workers': 3, 'launches': 1},
            'model': registration['model'], 'workspaces': [workspace]}


def identity():
    return {'id': 'dev-admin' if admin else 'dev-site-admin', 'name': 'Super Admin' if admin else 'Site Manager',
            'role': 'superadmin' if admin else 'site_admin',
            'permissions': {'createWorkspace': True, 'manageUsers': True, 'manageSuperAdmins': admin,
                            'manageSiteWorkspaces': True, 'manageSiteRoles': admin, 'manageAIResources': admin}}


workspace = {
    'id': scope, 'name': '團隊交接驗收', 'revision': 1, 'sites': [], 'defaultTestUrl': '', 'timeoutMs': 60000,
    'authorEngine': 'external', 'lifecycle': 'active', 'authorizationRevision': 1, 'scopeStatus': 'confirmed',
    'settings': None, 'conversationId': scope, 'activeRunId': None, 'siteReadiness': [], 'currentProposal': None, 'roles': [],
    'secretsAvailable': False, 'executionAvailable': False, 'unavailableReason': None,
    'permissions': {'manageTests': True, 'manageSettings': True, 'manageMembers': True,
                    'manageWorkspaceAdmins': True, 'manageAgentTokens': True},
}
a, b = supervisor('supervisorA', '主管 A', 2), supervisor('supervisorB', '主管 B', 0)
reassign = cases['reassign_running_worker_a_to_b']
offline_cancel = cases['cancel_offline_exact_attempt']
pending = deepcopy(offline_cancel['response']['body'])
resolved = deepcopy(cases['show_cancelled_and_reclaimed']['response']['bodySubset'])
interrupted = deepcopy(cases['show_interrupted_without_stop_evidence']['response']['bodySubset'])
run_id, attempt_id = pending['runId'], pending['team']['attempt']['attemptId']
base_run = {'workspaceId': scope, 'testId': test_id, 'createdAt': time, 'kind': 'author', 'authorEngine': 'external'}
original = {**base_run, 'id': run_id, 'status': 'running', 'team': {**pending['team'], 'cancellation': None, 'reason': None}}
testless = {**base_run, **interrupted, 'testId': None, 'authorMode': 'workspace', 'status': 'running',
            'team': {**interrupted['team'], 'cancellation': None, 'reason': None}}
other = {**testless, 'id': '17000000-0000-4000-8000-000000000099', 'workspaceId': other_scope,
         'team': {**testless['team'], 'attempt': {**testless['team']['attempt'], 'workspaceId': other_scope}}}
runs = {run_id: original, other['id']: other}
external = {**cases['enroll_external_worker']['response']['bodySubset']['worker'], 'supervisorId': a['id'],
            'assignmentVersion': 2, 'connection': 'online', 'lastActivityAt': time,
            'capacity': {'total': 1, 'occupied': 1, 'available': 0}, 'reasons': [],
            'allowedActions': ['assign', 'set_accepting', 'cancel']}
managed = deepcopy(cases['launch_managed_worker']['response']['result']['structuredContent']['worker'])
managed.update(connection='online', process={'state': 'ready', 'reason': None, 'reclaimed': False},
               reasons=[], allowedActions=['assign', 'set_accepting', 'stop'])
case = {'id': test_id, 'workspaceId': scope, 'name': '交接歷史測試', 'kind': 'test', 'activeEditingSession': None}
history_frame = cases['managed_cancel_result']['frame']
historical = {**base_run, 'id': history_frame['runId'], 'kind': 'run', 'authorEngine': 'builtin', 'status': 'cancelled',
              'team': {**resolved['team'], 'mode': 'managed', 'attempt': {**resolved['team']['attempt'],
                       'workerId': managed['id'], 'attemptId': history_frame['attemptId'], 'nodeId': history_frame['managerId'], 'leaseId': None}}}
runs[historical['id']] = historical
node = {**cases['create_node']['response']['bodySubset']['node'], 'lastActivityAt': time, 'connection': 'online',
        'control': 'enabled', 'operations': ['launch', 'stop'], 'capacity': {'total': 1, 'occupied': 1, 'available': 0}}
external_path = f'{path}/workers/{external["id"]}'
stop_path = f'{path}/workers/{managed["id"]}/actions/stop'
admin = True
stop_busy = True
writes, team_calls, unknown = [], [], []


def respond(route):
    request = route.request
    url = urlsplit(request.url)
    method, endpoint = request.method, url.path
    body = request.post_data_json if request.post_data else None

    def reply(value, status=200):
        route.fulfill(status=status, json=value)

    def reject(code, status=409):
        reply({'error': {'code': code}}, status)

    if endpoint == '/api/me':
        return reply({'user': identity()})
    if endpoint == '/api/workspaces':
        return reply({'items': [workspace]})
    if endpoint == f'/api/workspaces/{scope}/tests' and method == 'GET':
        return reply({'items': [case]})
    if endpoint == f'/api/tests/{test_id}' and method == 'GET':
        return reply(case)
    if endpoint == f'/api/tests/{test_id}/versions' and method == 'GET':
        return reply({'items': []})
    if endpoint == f'/api/tests/{test_id}/runs' and method == 'GET':
        return reply({'items': [historical]})
    if endpoint == f'/api/runs/{historical["id"]}/artifacts' and method == 'GET':
        return reply({'items': []})
    if endpoint == f'/api/workspaces/{scope}/run-activity' and method == 'GET':
        # The Workspace activity response has no team association.
        return reply({'items': [{key: value for key, value in run.items() if key != 'team'} for run in runs.values()
                                if run['testId'] and run['workspaceId'] == scope]})
    if endpoint.startswith('/api/runs/') and method == 'GET':
        assert parse_qs(url.query) == {'workspaceId': [scope]}
        run = runs.get(endpoint.rsplit('/', 1)[-1])
        return reply(run) if run else reject('not_found', 404)
    if endpoint.startswith(path + '/'):
        team_calls.append((method, endpoint))
        if not admin:
            return reject('forbidden', 403)
    collections = {path + '/supervisors': [a, b], path + '/nodes': [node], path + '/workers': [external, managed]}
    if endpoint in collections and method == 'GET':
        return reply({'items': collections[endpoint], 'nextAfter': None})
    if endpoint == path + f'/workspaces/{scope}/routing' and method == 'GET':
        return reply({'workspaceId': scope, 'revision': 2, 'runKinds': ['author']})
    writes.append((method, endpoint, body))
    if endpoint == reassign['request']['path'] and method == 'PUT':
        assert body == reassign['request']['body']
        external.update(reassign['response']['bodySubset'])
        a['workspaces'][0]['capacity']['assignedWorkers'] = 1
        b['workspaces'][0]['capacity']['assignedWorkers'] = 1
        return reply(external)
    if endpoint == external_path + '/actions/set_accepting' and method == 'POST':
        assert set(body) == {'expectedAssignmentVersion', 'accepting'}
        if body['expectedAssignmentVersion'] != external['assignmentVersion']:
            return reject('stale_assignment')
        if body['accepting'] and external['connection'] != 'online':
            return reject('worker_unavailable')
        external.update(accepting=body['accepting'], reasons=[] if body['accepting'] else ['claim_paused'])
        external['capacity']['available'] = int(external['accepting'] and not external['capacity']['occupied'])
        return reply(external)
    if endpoint == offline_cancel['request']['path'] and method == 'POST':
        assert UUID(body['requestId']).version == 4
        if body['runId'] == run_id:
            assert body == {**offline_cancel['request']['body'], 'requestId': body['requestId']}
            assert external['connection'] == 'offline'
            pending['team']['cancellation']['requestId'] = body['requestId']
            original.update(status=pending['status'], team=pending['team'])
            return reply(pending, offline_cancel['response']['status'])
        target = runs[body['runId']]
        assert body == {'expectedAssignmentVersion': external['assignmentVersion'], 'runId': target['id'],
                        'attemptId': target['team']['attempt']['attemptId'], 'requestId': body['requestId']}
        if target['id'] == testless['id']:
            target.update(interrupted)
            return reject('stale_attempt')
        assert target['status'] == 'collecting'
        target.update(status='succeeded', team={**target['team'], 'reclaimed': True, 'cancellation': None, 'reason': None})
        return reply({'runId': target['id'], 'status': target['status'], 'team': target['team']})
    if endpoint == stop_path and method == 'POST':
        assert body == {'expectedAssignmentVersion': managed['assignmentVersion'], 'requestId': body['requestId']}
        assert UUID(body['requestId']).version == 4
        if stop_busy:
            managed.update(allowedActions=['assign', 'set_accepting'], reasons=['cleanup_pending'])
            return reject('resource_busy')
        if managed['process']['state'] == 'ready':
            managed.update(accepting=False, process={'state': 'stopping', 'reason': 'cleanup_pending', 'reclaimed': False},
                           allowedActions=[])
            return route.abort('failed')  # The operation committed before the response was lost.
        assert body == writes[-2][2]
        return reply(managed, 202)
    unknown.append((method, endpoint))
    return reject('not_found', 404)


with sync_playwright() as playwright:
    browser = playwright.chromium.launch(headless=True, executable_path=args.chromium_executable)
    try:
        page = browser.new_page()
        page.set_default_timeout(6500)
        errors = []
        page.on('pageerror', lambda error: errors.append(str(error)))
        page.route('**/api/**', respond)
        page.goto(args.url.rstrip('/') + '/?admin=ai&view=team')
        dialog = page.get_by_role('dialog')
        note = page.locator('.ai-view > .ai-stack > .access-note')
        refresh = page.get_by_role('button', name='重新載入', exact=True)

        def row(name):
            return page.locator('.ai-team-list > li').filter(has=page.get_by_role('heading', name=name, exact=True))

        worker, process, node_row = row(external['name']), row(managed['name']), row(node['id'])

        def confirm(label):
            worker.get_by_role('button', name=label).click()
            dialog.get_by_role('button', name='確認' + label, exact=True).click()

        worker.get_by_role('link', name='查看團隊任務').click()
        expect(page.get_by_label('依 Workspace 篩選')).to_have_value(scope)
        expect(worker.get_by_text('原主管 主管 A', exact=True)).to_be_visible()
        worker.get_by_role('button', name='改派 Worker').click()
        candidates = dialog.get_by_label('直屬主管')
        expect(candidates.locator(f'option[value="{a["id"]}"]')).to_have_count(0)
        candidates.select_option(b['id'])
        dialog.get_by_role('button', name='確認改派', exact=True).click()
        expect(note).to_contain_text('已改派')
        expect(worker).to_contain_text('直屬主管 主管 B')
        expect(worker.get_by_text('交接中', exact=True)).to_be_visible()
        expect(worker.get_by_text('原主管 主管 A', exact=True)).to_be_visible()
        expect(worker.get_by_text('無可用名額（0）', exact=True)).to_be_visible()

        confirm('停用接單')
        expect(note).to_contain_text('已停用接單')
        expect(worker.get_by_text('執行中', exact=True)).to_be_visible()
        expect(worker.get_by_role('button', name='停止受管程序')).to_have_count(0)
        worker.get_by_role('button', name='恢復接單').click()
        external.update(connection='offline', reasons=['heartbeat_timeout', 'claim_paused'])
        dialog.get_by_role('button', name='確認恢復接單', exact=True).click()
        expect(dialog.get_by_role('alert')).to_contain_text('worker_unavailable')
        expect(dialog.get_by_role('button', name='確認恢復接單')).to_be_disabled()
        dialog.get_by_role('button', name='返回').click()
        expect(worker.get_by_role('button', name='恢復接單')).to_be_disabled()

        worker.get_by_role('button', name=f'取消指定任務（{run_id}）').click()
        expect(dialog.get_by_role('button', name='返回')).to_be_focused()
        expect(dialog).to_contain_text(attempt_id)
        dialog.get_by_role('button', name='確認取消任務', exact=True).click()
        expect(worker.get_by_text('已要求取消，等待確認。', exact=True)).to_be_visible()
        expect(worker.get_by_text('執行資源尚占用', exact=True)).to_be_visible()
        expect(worker.get_by_role('button', name='取消指定任務')).to_have_count(0)

        resolved['team']['cancellation']['requestId'] = pending['team']['cancellation']['requestId']
        original.update(status='cancelled', team={**resolved['team'], 'reclaimed': False, 'reason': 'cleanup_pending'})
        refresh.click()
        expect(worker.get_by_text('已取消', exact=True)).to_be_visible()
        expect(worker.get_by_text('等待執行資源回收。', exact=True)).to_be_visible()
        expect(worker.get_by_text('無可用名額（0）', exact=True)).to_be_visible()
        original.update(resolved)
        external.update(connection='online', reasons=['claim_paused'], capacity={'total': 1, 'occupied': 0, 'available': 0})
        expect(worker.get_by_text('執行資源已回收', exact=True)).to_be_visible(timeout=7500)
        expect(worker.get_by_text('交接中', exact=True)).to_have_count(0)
        expect(worker.get_by_text('已要求取消，等待確認。', exact=True)).to_have_count(0)
        expect(worker.get_by_text('原主管 主管 A', exact=True)).to_be_visible()
        confirm('恢復接單')
        expect(note).to_contain_text('已恢復接單')
        expect(worker.get_by_text('無可用名額（0）', exact=True)).to_have_count(0)

        worker.get_by_role('button', name='停用接單').click()
        external['assignmentVersion'] = 5  # B → another supervisor → B while the dialog was open.
        dialog.get_by_role('button', name='確認停用接單', exact=True).click()
        expect(dialog.get_by_role('alert')).to_contain_text('stale_assignment')
        expect(dialog.get_by_role('button', name='確認停用接單')).to_be_disabled()
        dialog.get_by_role('button', name='返回').click()
        expect(worker).to_contain_text('指派版本 5')
        confirm('停用接單')
        expect(note).to_contain_text('已停用接單')
        assert [write[2]['expectedAssignmentVersion'] for write in writes if write[1].endswith('/set_accepting')] == [3, 3, 3, 3, 5]

        lookup = page.get_by_label('依 Run ID 查詢團隊任務')
        lookup.fill(other['id'])
        page.get_by_role('button', name='查詢', exact=True).click()
        expect(page.get_by_role('alert')).to_contain_text('此 Workspace 找不到')
        runs[testless['id']] = testless
        lookup.fill(testless['id'])
        page.get_by_role('button', name='查詢', exact=True).click()
        worker.get_by_role('button', name=f'取消指定任務（{testless["id"]}）').click()
        dialog.get_by_role('button', name='確認取消任務', exact=True).click()
        expect(dialog.get_by_role('alert')).to_contain_text('stale_attempt')
        expect(dialog.get_by_role('button', name='確認取消任務')).to_be_disabled()
        dialog.get_by_role('button', name='返回').click()
        expect(worker.get_by_text('目前無法確認執行結果。', exact=True)).to_be_visible()

        # A separate exact attempt finishes just before its cancellation is submitted.
        testless['team'] = {**testless['team'], 'reclaimed': True}
        winner = {**testless, 'id': '17000000-0000-4000-8000-000000000012', 'status': 'collecting',
                  'team': {**testless['team'], 'attempt': {**testless['team']['attempt'], 'assignmentVersion': 5,
                          'attemptId': '18000000-0000-4000-8000-000000000012'}, 'reclaimed': False,
                           'cancellation': None, 'reason': None}}
        runs[winner['id']] = winner
        lookup.fill(winner['id'])
        page.get_by_role('button', name='查詢', exact=True).click()
        worker.get_by_role('button', name=f'取消指定任務（{winner["id"]}）').click()
        dialog.get_by_role('button', name='確認取消任務', exact=True).click()
        expect(note).to_contain_text('指定任務已先完成，已保留完成結果。')
        expect(worker.get_by_text('訪談完成', exact=True)).to_be_visible()

        process.get_by_role('button', name='停止受管程序').click()
        expect(dialog).to_contain_text(managed['origin']['launchId'])
        dialog.get_by_role('button', name='確認停止程序', exact=True).click()
        expect(dialog.get_by_role('alert')).to_contain_text('resource_busy')
        expect(dialog.get_by_role('button', name='確認停止程序')).to_be_disabled()
        dialog.get_by_role('button', name='返回').click()
        expect(process.get_by_role('button', name='停止受管程序')).to_have_count(0)
        stop_busy = False
        managed.update(allowedActions=['stop'], reasons=[])
        refresh.click()
        process.get_by_role('button', name='停止受管程序').click()
        dialog.get_by_role('button', name='確認停止程序', exact=True).click()
        dialog.get_by_role('button', name='以相同請求確認結果', exact=True).click()
        expect(process.get_by_text('等待節點確認程序回收。', exact=True)).to_be_visible()
        expect(node_row.get_by_text('無可用名額（0）', exact=True)).to_be_visible()
        managed['process'] = {'state': 'stopped', 'reason': None, 'reclaimed': True}
        node['capacity'] = {'total': 1, 'occupied': 0, 'available': 1}
        refresh.click()
        expect(process.get_by_text('已停止 · 已回收', exact=True)).to_be_visible()
        expect(node_row.get_by_text('無可用名額（0）', exact=True)).to_have_count(0)
        expect(process.get_by_role('button', name='停止受管程序')).to_have_count(0)

        page.goto(args.url)
        page.get_by_role('button', name=case['name'], exact=True).click()
        history_row = page.locator(f'tr[data-run-id="{historical["id"]}"]')
        expect(history_row).to_contain_text(f'原主管 {a["id"]}')
        expect(history_row.get_by_text('執行資源已回收', exact=True)).to_be_visible()

        before = len(team_calls)
        admin = False
        page.goto(args.url.rstrip('/') + f'/?admin=ai&view=team&workspace={scope}', wait_until='networkidle')
        expect(page.get_by_role('heading', name='無法開啟管理頁面')).to_be_visible()
        assert len(team_calls) == before
        assert not errors, errors
        assert not unknown, unknown
        print('TEAM-3 Chromium smoke passed with intercepted v16 HTTP')
    finally:
        browser.close()
