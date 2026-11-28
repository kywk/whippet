"""Exercise TEAM-1 in a running Web build with intercepted v16 HTTP fixtures."""

import argparse
import copy
import json
from pathlib import Path
from urllib.parse import parse_qs, urlsplit
from uuid import UUID

from playwright.sync_api import expect, sync_playwright

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--url', default='http://127.0.0.1:17653', help='URL of a running Web preview with VITE_USE_MOCK=false.')
parser.add_argument('--fixture', type=Path, default=Path(__file__).resolve().parents[3] / 'contracts/testdata/agent-team.json')
parser.add_argument('--chromium-executable', help='Use an existing compatible Chromium executable.')
args = parser.parse_args()

base = args.url.rstrip('/')
contract = json.loads(args.fixture.read_text(encoding='utf-8'))
assert contract['contractVersion'] == 16
cases = {case['id']: case for case in contract['cases']}
actors = contract['actors']
a_id = actors['supervisorA']['supervisorId']
b_id = actors['supervisorB']['supervisorId']
workspace_id = actors['supervisorA']['workspaceId']
offline_workspace = '11000000-0000-4000-8000-000000000002'
path = '/api/admin/ai/team/supervisors'
a_path = f'{path}/{a_id}'
key = 'synthetic-team1-model-key'
time = '2026-11-28T08:00:00Z'

registration = cases['register_supervisor_without_key']['response']['result']['structuredContent']['context']
a_workspace = copy.deepcopy(registration['workspace'])
a_workspace.update(connection='online', reasons=['key_missing'])
a = {
    'id': a_id, 'name': '主管 A', 'enabled': True, 'revision': 1,
    'workspaceIds': [workspace_id, offline_workspace], 'model': copy.deepcopy(registration['model']),
    'operations': ['dispatch'], 'limits': registration['limits'],
    'workspaces': [a_workspace, {**a_workspace, 'workspaceId': offline_workspace,
                                'connection': 'offline', 'reasons': ['heartbeat_timeout']}],
}
b_workspace = copy.deepcopy(a_workspace)
b_workspace.update(
    connection='online', readiness='ready', verifiedAt=time, reasons=[],
    tokenId=actors['supervisorB']['tokenId'],
    registrationId=cases['report_self_managed_probe']['request']['params']['arguments']['registrationId'],
)
b_workspace['capabilities'].update(engines=['codex'], modelModes=['self_managed'])
b = {
    **a, 'id': b_id, 'name': '主管 B', 'workspaceIds': [workspace_id], 'workspaces': [b_workspace],
    'model': {**a['model'], 'mode': 'self_managed', 'engine': 'codex', 'profileId': None,
              'probeNodeId': None, 'key': None, 'missingFields': []},
}

role = None
legacy = False
conflict = True
probe = None
probe_attempts = []
put_attempts = []
errors = []
list_reads = 0
enrollment = False
new_supervisors = {}
token_requests = []
replay_request = None
workspace_name = 'TEAM-1 驗收 Workspace'
mcp_url = cases['issue_workspace_supervisor_token']['response']['bodySubset']['access']['url']


def identity(role_id):
    admin = role_id == 'dev-admin'
    return {'id': role_id, 'name': 'Super Admin' if admin else 'Site Manager',
            'role': 'superadmin' if admin else 'site_admin',
            'permissions': {'createWorkspace': True, 'manageUsers': True, 'manageSuperAdmins': admin,
                            'manageSiteWorkspaces': True, 'manageSiteRoles': admin, 'manageAIResources': admin}}

def workspace_detail():
    return {
        'id': workspace_id, 'name': workspace_name, 'revision': 1, 'sites': [], 'defaultTestUrl': '', 'timeoutMs': 60000,
        'authorEngine': 'builtin', 'lifecycle': 'active', 'authorizationRevision': 1, 'scopeStatus': 'confirmed',
        'settings': None, 'conversationId': workspace_id, 'activeRunId': None, 'siteReadiness': [],
        'currentProposal': None, 'roles': [], 'secretsAvailable': False, 'executionAvailable': False,
        'unavailableReason': None, 'permissions': {
            'manageTests': False, 'manageSettings': True, 'manageMembers': True, 'manageWorkspaceAdmins': True,
            'manageAgentTokens': True,
        },
    }


def assign_workspace(supervisor, ids):
    supervisor['workspaceIds'] = ids
    supervisor['workspaces'] = [
        {**a_workspace, 'workspaceId': workspace, 'tokenId': None, 'registrationId': None, 'connection': 'waiting_connection',
         'lastActivityAt': None, 'expiresAt': None, 'capabilities': None, 'allowedOperations': [],
         'readiness': 'needs_configuration', 'probe': None, 'verifiedAt': None, 'reasons': ['waiting_connection']}
        for workspace in ids
    ]


def route_api(route):
    global role, conflict, probe, list_reads, replay_request
    request = route.request
    url = urlsplit(request.url)
    method, pathname = request.method, url.path
    body = request.post_data_json if request.post_data else None

    def reply(data, status=200):
        route.fulfill(status=status, json=data)

    if pathname == '/api/dev-login' and method == 'POST':
        role = body['userId']
        reply({'user': identity(role)})
    elif pathname == '/api/me':
        reply({'user': identity(role)} if role else {'error': {'code': 'unauthorized'}}, 200 if role else 401)
    elif pathname == '/api/workspaces':
        reply({'items': [workspace_detail()] if enrollment else []})
    elif pathname in ('/api/admin/workspaces', '/api/admin/ai/resources'):
        reply({'items': [], 'nextAfter': None})
    elif enrollment and pathname == path and method == 'POST':
        index = len(new_supervisors) + 1
        managed = index == 1
        assert body == {
            'name': f'新主管 {index}', 'workspaceIds': [workspace_id] if managed else [],
            'modelMode': 'managed' if managed else 'self_managed', 'requestId': body['requestId'],
            'enabled': True, 'operations': [], 'limits': {'workers': 0, 'launches': 0},
        }
        assert UUID(body['requestId']).version == 4
        supervisor = {field: body[field] for field in ('name', 'enabled', 'operations', 'limits')}
        supervisor.update(
            id=f'12000000-0000-4000-8000-{index + 10:012}', revision=1,
            model={
                'mode': body['modelMode'], 'engine': None, 'provider': None, 'model': None, 'profileId': None, 'probeNodeId': None,
                'configVersion': 1, 'key': {'configured': False, 'version': 0} if managed else None,
                'missingFields': ['engine', 'provider', 'model', 'profileId', 'apiKey'] if managed else ['engine', 'provider', 'model'],
            },
        )
        assign_workspace(supervisor, body['workspaceIds'])
        new_supervisors[supervisor['id']] = supervisor
        reply(supervisor, 201)
    elif enrollment and pathname == path and method == 'GET':
        list_reads += 1
        reply({'items': list(new_supervisors.values()), 'nextAfter': None})
    elif enrollment and pathname.startswith(path + '/') and method == 'PUT' and '/access/' not in pathname:
        supervisor = new_supervisors[pathname.rsplit('/', 1)[1]]
        assert body == {
            **{field: supervisor[field] for field in ('name', 'enabled', 'operations', 'limits', 'revision')},
            'workspaceIds': [workspace_id],
        }
        assign_workspace(supervisor, body['workspaceIds'])
        supervisor['revision'] += 1
        reply(supervisor)
    elif enrollment and pathname.startswith(path + '/') and method == 'POST' and '/access/' in pathname:
        supervisor_path, target_workspace = pathname.split('/access/')
        supervisor = new_supervisors[supervisor_path.rsplit('/', 1)[1]]
        assert target_workspace == workspace_id
        state = supervisor['workspaces'][0]
        assert set(body) == {'requestId', 'expectedTokenId'}
        assert UUID(body['requestId']).version == 4
        assert body['expectedTokenId'] == state['tokenId']
        if state['tokenId'] is None:
            token_requests.append(body['requestId'])
            token_id = f'21000000-0000-4000-8000-{len(token_requests) + 10:012}'
            state['tokenId'] = token_id
            reply({'access': {'tokenId': token_id, 'token': f'synthetic-supervisor-{len(token_requests)}', 'url': mcp_url}}, 201)
        elif replay_request is None:
            replay_request = body.copy()
            reply({'error': {'code': 'network_interruption'}}, 503)
        else:
            assert body == replay_request
            state['tokenId'] = '21000000-0000-4000-8000-000000000019'
            reply({'tokenId': state['tokenId']})
    elif pathname == path:
        list_reads += 1
        if legacy:
            reply({'error': {'code': 'not_found'}}, 404)
        else:
            query = parse_qs(url.query)
            assert query.get('limit') == ['100']
            reply({'items': [b], 'nextAfter': None} if query.get('after') == [a_id] else {'items': [a], 'nextAfter': a_id})
    elif pathname == f'{a_path}/model' and method == 'PUT':
        put_attempts.append(body.copy())
        assert body['configVersion'] == a['model']['configVersion']
        if conflict:
            conflict = False
            a['model']['configVersion'] += 1
            reply({'error': {'code': 'stale_revision', 'message': key}}, 409)
        else:
            assert body == {**cases['configure_managed_supervisor']['request']['body'],
                            'configVersion': a['model']['configVersion'], 'model': 'fixture-model-v2', 'profileId': 'team-fixture-v2', 'probeNodeId': None}
            a['model'].update(body)
            a['model']['configVersion'] += 1
            reply(a)
    elif pathname == f'{a_path}/model-key' and method in ('PUT', 'DELETE'):
        if method == 'PUT':
            assert body == {'expectedSecretVersion': 0, 'apiKey': key}
        else:
            assert body == {'expectedSecretVersion': 1, 'confirmed': True}
        a['model']['configVersion'] += 1
        a['model']['key'] = {'configured': method == 'PUT', 'version': body['expectedSecretVersion'] + 1}
        a['model']['missingFields'] = [] if method == 'PUT' else ['apiKey']
        a_workspace.update(readiness='needs_probe' if method == 'PUT' else 'needs_configuration',
                           reasons=[] if method == 'PUT' else ['key_missing'], probe=None, verifiedAt=None)
        reply(a)
    elif pathname == f'{a_path}/model/probes' and method == 'POST':
        assert set(body) == {'workspaceId', 'configVersion', 'requestId'}
        assert body['workspaceId'] == workspace_id
        assert body['configVersion'] == a['model']['configVersion']
        assert UUID(body['requestId']).version == 4
        probe_attempts.append(body)
        if len(probe_attempts) % 2:
            reply({'error': {'code': 'network_interruption', 'message': key}}, 503)
        else:
            assert probe_attempts[-2] == probe_attempts[-1]
            probe = {**cases['request_managed_probe']['response']['body'], 'configVersion': body['configVersion']}
            if len(probe_attempts) == 2:
                a_workspace.update(readiness='verifying', probe=probe)
                reply(probe, 202)
            else:
                assert probe_attempts[0]['requestId'] != probe_attempts[-1]['requestId']
                probe.update(id='14000000-0000-4000-8000-000000000009', state='passed')
                a_workspace.update(readiness='ready', probe=probe, verifiedAt=time)
                reply(probe)
    else:
        errors.append(f'{method} {pathname}')
        reply({'error': {'code': 'not_found'}}, 404)

with sync_playwright() as playwright:
    browser = playwright.chromium.launch(headless=True, executable_path=args.chromium_executable)
    try:
        page = browser.new_page()
        page.set_default_timeout(6500)
        page.on('pageerror', lambda error: errors.append(str(error)))
        page.route('**/api/**', route_api)
        page.goto(base, wait_until='networkidle')
        assert page.get_by_role('button', name='登入', exact=True).count() == 1
        page.get_by_label('開發身分').select_option('dev-admin')
        page.get_by_role('button', name='登入', exact=True).click()
        page.get_by_role('button', name='更多功能').click()
        page.get_by_role('button', name='全站管理', exact=True).click()
        page.get_by_role('link', name='AI Manager', exact=True).click()
        page.get_by_role('link', name='AI 主管名冊').click()

        cards = page.locator('ul.ai-supervisor-list > li')
        card_a = cards.filter(has=page.get_by_role('heading', name='主管 A'))
        card_b = cards.filter(has=page.get_by_role('heading', name='主管 B'))
        expect(card_a.get_by_text('尚缺 模型金鑰。')).to_be_visible()
        expect(card_a.get_by_text('離線', exact=True)).to_be_visible()
        expect(card_a.get_by_role('button', name='驗證模型')).to_have_count(0)
        expect(card_b.get_by_text('主管自帶 · Codex', exact=True)).to_be_visible()
        expect(card_b.get_by_text('就緒', exact=True)).to_be_visible()

        dialog = page.get_by_role('dialog')
        configure = card_a.get_by_role('button', name='設定模型（主管 A）', exact=True)
        configure.click()
        dialog.get_by_role('button', name='儲存').click()
        expect(dialog.get_by_role('alert')).to_contain_text('主管的設定已變更')
        expect(dialog.get_by_role('button', name='儲存')).to_be_disabled()
        assert len(put_attempts) == 1
        assert key not in page.content()
        dialog.get_by_role('button', name='返回').click()
        configure.click()
        dialog.get_by_label('模型', exact=True).fill('fixture-model-v2')
        dialog.get_by_label('部署設定 ID', exact=True).fill('team-fixture-v2')
        dialog.get_by_label('探測節點 ID（選填）', exact=True).fill('')
        dialog.get_by_role('button', name='儲存').click()
        expect(card_a.get_by_text('fixture-model-v2', exact=True)).to_be_visible()
        expect(card_a.get_by_text('自動選擇', exact=True)).to_be_visible()
        expect(card_b.get_by_text('fixture-model', exact=True)).to_be_visible()

        card_a.get_by_role('button', name='設定模型金鑰（主管 A）').click()
        secret = dialog.get_by_label('模型 API Key')
        expect(secret).to_have_attribute('type', 'password')
        secret.fill(key)
        dialog.get_by_role('button', name='儲存').click()
        expect(dialog).to_have_count(0)
        expect(card_a.get_by_text('待驗證', exact=True)).to_be_visible()
        assert key not in page.content()

        retry = card_a.get_by_role('button', name='驗證模型')
        expect(retry).to_have_count(1)
        retry.click()
        expect(page.get_by_role('alert')).to_contain_text('HTTP_503')
        assert key not in page.content()
        retry.click()
        expect(card_a.get_by_text('驗證中', exact=True)).to_be_visible()
        a_workspace.update(readiness='ready', verifiedAt=time, probe={**probe, 'state': 'passed'})
        page.get_by_role('button', name='重新載入', exact=True).click()
        expect(card_a.get_by_text('就緒', exact=True)).to_be_visible()
        revalidate = card_a.get_by_role('button', name='重新驗證模型')
        revalidate.click()
        expect(page.get_by_role('alert')).to_contain_text('HTTP_503')
        revalidate.click()
        expect(page.get_by_text('主管 A：已更新模型驗證狀態，請查看該 Workspace 的結果。', exact=True)).to_be_visible()
        assert len(probe_attempts) == 4
        card_a.get_by_role('button', name='撤銷模型金鑰（主管 A）').click()
        dialog.get_by_role('button', name='確認撤銷').click()
        expect(card_a.get_by_text('已撤銷', exact=True)).to_be_visible()
        expect(card_b.get_by_text('就緒', exact=True)).to_be_visible()

        legacy = True
        page.get_by_role('button', name='重新載入', exact=True).click()
        expect(page.get_by_text('目前 Server 尚未開放 AI 主管管理。')).to_be_visible()

        role = 'dev-site-admin'
        before = list_reads
        page.reload(wait_until='networkidle')
        expect(page.get_by_role('heading', name='無法開啟管理頁面')).to_be_visible()
        assert list_reads == before
        enrollment = True
        legacy = False
        role = 'dev-admin'
        page.reload(wait_until='networkidle')
        expect(page.get_by_text('目前沒有符合條件的 AI 主管。', exact=True)).to_be_visible()

        for index, mode in enumerate(('managed', 'self_managed'), start=1):
            page.get_by_role('button', name='建立 AI 主管', exact=True).click()
            dialog.get_by_label('主管名稱').fill(f'新主管 {index}')
            dialog.get_by_label('模型來源', exact=True).select_option(mode)
            if index == 1:
                dialog.get_by_role('checkbox', name=workspace_name).check()
            dialog.get_by_role('button', name='建立主管', exact=True).click()
            expect(page.get_by_role('heading', name=f'新主管 {index}', exact=True)).to_be_visible()

        newly_created = [cards.filter(has=page.get_by_role('heading', name=f'新主管 {index}', exact=True)) for index in (1, 2)]
        newly_created[1].get_by_role('button', name='配置 Workspace（新主管 2）').click()
        dialog.get_by_role('checkbox', name=workspace_name).check()
        dialog.get_by_role('button', name='儲存 Workspace 配置').click()
        expect(newly_created[1].get_by_role('heading', name=workspace_name)).to_be_visible()

        for index, card in enumerate(newly_created, start=1):
            card.get_by_role('button', name='核發主管憑證').click()
            dialog.get_by_role('button', name='核發主管憑證', exact=True).click()
            expect(dialog.get_by_role('heading', name='主管憑證收據')).to_be_visible()
            expect(dialog.get_by_text(mcp_url, exact=True)).to_be_visible()
            token = f'synthetic-supervisor-{index}'
            expect(dialog.get_by_label('一次性接入 Token')).to_have_value(token)
            dialog.get_by_role('button', name='清除明文').click()
            expect(dialog.get_by_label('一次性接入 Token')).to_have_count(0)
            assert token not in page.content()
            dialog.get_by_role('button', name='完成', exact=True).click()
            expect(card.get_by_text('已核發', exact=True)).to_be_visible()
            expect(card.get_by_text('等待報到', exact=True)).to_be_visible()

        assert len(set(token_requests)) == 2
        newly_created[0].get_by_role('button', name='換發主管憑證').click()
        replace = dialog.get_by_role('button', name='換發主管憑證', exact=True)
        replace.click()
        expect(dialog.get_by_role('alert')).to_contain_text('HTTP_503')
        replace.click()
        expect(dialog.get_by_text('此回應沒有 Token 明文。', exact=False)).to_be_visible()
        expect(dialog.get_by_label('一次性接入 Token')).to_have_count(0)
        dialog.get_by_role('button', name='完成', exact=True).click()

        for index, supervisor in enumerate(new_supervisors.values(), start=1):
            supervisor['workspaces'][0].update(
                connection='online', registrationId=f'13000000-0000-4000-8000-{index + 10:012}',
                lastActivityAt=time, reasons=[],
            )
        page.get_by_role('button', name='重新載入', exact=True).click()
        for card in newly_created:
            expect(card.get_by_text('已連線', exact=True)).to_be_visible()
        assert not errors, errors
        print('TEAM-1 Chromium smoke passed with v16 synthetic HTTP')
        print('Roster, offline and stale state, keys, probe accept/replay, old Server and Site Manager denial')
        print('Two supervisor creations, Workspace assignment, one-time credential and receipt replay')
    finally:
        browser.close()
