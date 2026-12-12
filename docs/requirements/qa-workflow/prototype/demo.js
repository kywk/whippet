'use strict'
const $ = id => document.getElementById(id)
const sample = '訪客開啟晴日小舖，確認購物車是空的。柳橙氣泡飲一罐 60 元，加入一罐再增加一罐，每一步都檢查數量和合計。'
const steps = ['開啟空購物車', '加入一罐柳橙氣泡飲', '再增加一罐']
const plan = `晴日小舖測試站 ／ 訪客
  <ol>${steps.map((step, i) => `<li>${step}<span>預期 ${i} 罐，合計 NT$${60*i}</span></li>`).join('')}</ol>
  只寫入測試購物車，不送出訂單。沿用共用步驟「開啟小舖」第 1 版，不新增共用步驟。`
const key = 'whippet.w201.demo.v1'
let state = JSON.parse(sessionStorage.getItem(key) || 'null')
let timer
const save = () => sessionStorage.setItem(key, JSON.stringify(state))

// Project a simulated timeline from the last user action, including after reload.
const timeline = {
  queued: 'plan', making: 'checking', checking: 'summarizing', summarizing: 'review',
  stopping: 'cancelled', publishing: 'published', running: 'done'
}
function advance() {
  clearTimeout(timer)
  while (timeline[state.phase]) {
    const due = state.time + 1800
    if (due > Date.now()) {
      timer = setTimeout(() => { advance(); render() }, due - Date.now())
      break
    }
    state.phase = timeline[state.phase]
    state.time = due
  }
  save()
}
function go(phase) {
  if (phase === 'stopping') state.hasCandidate = ['checking', 'summarizing'].includes(state.phase)
  state.phase = phase
  state.time = Date.now()
  advance()
  render()
  if (!$('composer').hidden) $('request').focus()
  else $('phase').focus()
}
function reset() {
  const scene = $('scene').value
  state = { scene, messages: scene === 'start' ? [] : [scene === 'order' ?
    '送出一筆測試訂單，確認訂單成立。' : scene === 'login' ? '以會員身分檢查購物車。' : sample],
    draft: '', history: [], version: 1, attempt: 1, hasCandidate: true }
  go(scene)
}
$('scene').onchange = reset
$('reset').onclick = reset
$('example').onclick = () => {
  $('request').value = state.draft = sample
  save()
  $('request').focus()
}
$('request').oninput = event => {
  $('error').textContent = ''
  state.draft = event.target.value
  save()
}
$('request').onkeydown = event => {
  if (event.key === 'Enter' && !event.shiftKey && !event.isComposing && event.keyCode !== 229) {
    event.preventDefault()
    if (!event.repeat) $('send').click()
  }
}
$('send').onclick = () => {
  if ($('composer').hidden) return
  if (!state.draft.trim()) {
    $('error').textContent = '請先輸入測試需求。'
    return $('request').focus()
  }
  state.messages.push(state.draft.trim())
  state.draft = ''
  go(state.messages.at(-1).includes('120') || state.messages.at(-1).includes('60') ? 'queued' : 'clarify')
}

function report(formal = false) {
  const failed = state.phase === 'wrong'
  const official = state.existing ? 2 : 1
  $('reportTitle').textContent = formal ? '正式執行報告 F01' : '驗證報告 ' + runId()
  const rows = steps.map((step, i) => {
    const amount = 'NT$' + i * 60
    return `<tr><td>${step} · 數量</td><td>${i} 罐</td><td>${i} 罐</td></tr>
      <tr class="${failed && i === 2 ? 'bad' : ''}"><td>合計</td><td>${amount}</td>
      <td>${failed && i === 2 ? 'NT$100 ✕' : amount}</td></tr>`
  })
  $('evidence').innerHTML = `<p>模擬資料 ／ ${formal ? '正式版本 ' + official : '草稿版本 ' + state.version} ／ 1 個測試${failed ? '失敗' : '通過'}</p>
    <table><thead><tr><th>檢查項目</th><th>預期</th><th>實際</th></tr></thead>
    <tbody>${rows.join('')}</tbody></table>`
  document.querySelector('dialog').showModal()
}
const runId = () => 'V' + state.version + String.fromCharCode(64 + state.attempt)
function edit() {
  state.history.push('草稿版本 ' + state.version + (state.phase === 'review' ? ' ／ 驗證通過 ' + runId() : ' ／ 計畫已取代'))
  state.version++
  state.draft = state.messages.at(-1)
  state.attempt = 1
  go('edit')
}
function render() {
  const {phase, messages, version} = state
  const writing = ['start','edit','clarify'].includes(phase)
  $('scene').value = state.scene
  $('title').textContent = messages.length ? messages[0].includes('訂單') ? '訂單確認' : '購物車檢查' : '新增測試'
  $('chat').innerHTML = '<b>測試助理</b><p>想確認什麼？請描述操作和預期結果。</p><small>原型固定示範晴日小舖購物車，不解析其他需求。</small>'
  for (const text of messages) {
    const bubble = document.createElement('p')
    bubble.className = 'mine'
    bubble.textContent = text
    $('chat').append(bubble)
  }
  for (const text of state.history) {
    const record = document.createElement('p')
    record.textContent = text
    $('chat').append(record)
  }
  $('composer').hidden = !writing
  $('request').value = state.draft
  $('error').textContent = ''
  $('send').textContent = phase === 'clarify' ? '補充資訊' : '送出需求'
  $('stamp').textContent = messages.length ?
    '案例 Q01 ／ 上次更新時間 ' + new Date(state.time).toLocaleTimeString('zh-TW') : '操作提示'
  const actions = document.createElement('div')
  actions.className = 'actions'
  function show(title, html) {
    $('phase').textContent = title
    $('card').innerHTML = html
    $('card').append(actions)
  }
  function button(label, action, primary = false) {
    const el = document.createElement('button')
    el.textContent = label
    if (primary) el.className = 'primary'
    el.onclick = () => {
      if (actions.isConnected) typeof action === 'function' ? action() : go(action)
    }
    actions.append(el)
    return el
  }
  const main = (label, action) => button(label, action, true)
  const evidence = () => button('查看驗證報告', () => report())
  const detail = '<details><summary>測試步驟與預期</summary>' + plan + '</details>'
  const draft = '草稿版本 ' + version
  const progress = {
    making: '製作中', checking: '驗證中', summarizing: '正在整理摘要'
  }
  switch (phase) {
    case 'start':
    case 'edit':
      show('先說明你想測的流程', '例如「幫我確認氣泡飲加入購物車後，數量和合計有沒有一起變。」<p>確認計畫後才會製作與驗證。發佈前還會請你核對報告。</p>')
      break
    case 'clarify':
      show('需要補充', '每罐多少元？要檢查哪些數量？可使用範例補上完整條件。')
      break
    case 'similar':
      show('找到相似案例', '「訪客購物車」已有正式版本。調整會建立新草稿，原版仍可使用。')
      button('調整既有腳本', () => { state.existing = true; state.version = 2; go('plan') })
      button('繼續新增', 'plan')
      break
    case 'queued':
      show('◷ 已收到', '正在整理測試需求。可以重整頁面查看進度。')
      button('取消', 'stopping')
      break
    case 'plan':
      show('請確認測試內容', `計畫第 ${version} 版 ／ ${plan}<p>只授權製作與驗證此計畫。</p>`)
      main('開始製作測試', () => {
        state.history.push('已確認計畫第 ' + version + ' 版，授權製作與驗證。')
        go('making')
      })
      button('修改需求', edit)
      break
    case 'making':
    case 'checking':
    case 'summarizing':
      show('◷ ' + progress[phase], `${draft} ／ 已完成 ${Object.keys(progress).indexOf(phase)} 個階段，共 3 個
        <p>製作 → 驗證 → 整理摘要</p>${detail}`)
      if (phase === 'summarizing') evidence()
      button('取消', 'stopping')
      break
    case 'review':
    case 'denied': {
      const denied = phase === 'denied'
      show(denied ? '缺少發佈權限' : '✓ 驗證通過，請確認發佈',
        `<b>${draft} ／ 1 個測試通過</b><p>驗證紀錄 ${runId()}，6 項檢查符合預期。</p>
        <p>本批${state.existing ? '更新「訪客購物車」' : '新增「購物車檢查」'}，涵蓋數量與合計。沿用「開啟小舖」第 1 版，無共用步驟一併發佈。</p>
        <p>未涵蓋登入、結帳及付款。</p>${detail}` +
        (denied ? '<p>已保留草稿與報告，請工作區管理員協助發佈。</p>' :
        `<label class="confirm"><input id="agree" type="checkbox" autocomplete="off"> 我已核對${draft}、報告及本批變更</label>`))
      if (!denied) {
        const publish = main('確認發佈', () => {
          if ($('agree').checked) go('publishing')
        })
        publish.disabled = true
        $('agree').onchange = event => { publish.disabled = !event.target.checked }
      }
      evidence()
      if (!denied) button('修改需求', edit)
      break
    }
    case 'publishing':
      show('◷ 發佈中', '正在核對本批版本與驗證紀錄。')
      break
    case 'published':
    case 'running':
    case 'done':
      show(phase === 'published' ? '✓ 已發佈' : phase === 'running' ? '◷ 正式執行中' : '✓ 正式執行完成',
        '案例概覽 ／ 正式版本 ' + (state.existing ? 2 : 1) + '，來自' + draft + (phase === 'done' ? '<p>1 個測試通過</p>' : '') + detail)
      if (phase === 'published') main('執行測試', 'running')
      if (phase === 'done') main('查看報告', () => report(true))
      evidence()
      break
    case 'wrong':
      show('✕ 驗證失敗', '<p class="bad">第 3 步預期 120 元，畫面顯示 100 元。</p>已保存失敗報告，無法發佈。請核對網站計價。')
      main('查看差異', () => report())
      break
    case 'before':
    case 'lost':
      show('正在確認是否收到', '已保留需求 Q01。還沒確認是否收到，請先查詢進度。')
      main('查詢進度', phase === 'before' ? 'unsent' : 'queued')
      break
    case 'unsent':
      show('已確認未受理', '可用原識別 Q01 重送相同需求。')
      main('重送原需求', 'queued')
      break
    case 'pending':
    case 'missing':
      show(phase === 'missing' ? '缺少驗證報告' : '正在核對這次執行結果', '已保存草稿與驗證識別 V1A，請查詢原紀錄。')
      main('查詢進度', 'summarizing')
      break
    case 'stopping':
      show('◷ 取消中', '已記錄取消要求，正在等待回收。')
      break
    case 'expired':
    case 'cancelled':
      show(phase === 'expired' ? '租約逾期' : '已取消', '保留原紀錄，不會自動接續。請先確認回收與寫入風險。')
      main('查詢進度', () => {
        state.history.push((state.hasCandidate ? runId() : 'Q01') + (phase === 'expired' ? ' 租約逾期' : ' 已取消'))
        go(state.hasCandidate ? 'safe' : 'ended')
      })
      break
    case 'ended':
      show('已停止', '已回收，保留需求，沒有可驗證的草稿。')
      break
    case 'safe':
      show('已完成回收', '原草稿有效，確認無重複寫入風險。可另建驗證紀錄，原紀錄保留。')
      main('重新驗證', () => { state.attempt++; go('checking') })
      break
    case 'order':
      show('可能已送出訂單', '已保留訂單識別 DEMO-09，送出時間 14:32。請向網站管理員查核，釐清前無法重送。')
      break
    case 'summaryError':
      show('摘要產生失敗', '已保存驗證報告，補齊摘要後才能發佈。')
      main('重新產生摘要', 'summarizing')
      evidence()
      break
    case 'login':
      show('缺少登入資訊', '已保留需求，請工作區管理員設定測試帳號。請勿在對話輸入密碼。')
      break
    default:
      show('無法確認進度', '請重新載入。')
  }
}
if (state) {
  advance()
  render()
  if (!$('composer').hidden) $('request').focus()
} else reset()
