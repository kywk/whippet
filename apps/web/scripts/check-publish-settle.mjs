// Browser regression: synthetic API only, never contact a real Whippet backend.
// Uses existing worker Playwright; serve the built apps/web/dist on isolated 5187.
import assert from 'node:assert/strict';
import { mkdir,writeFile } from 'node:fs/promises';
const { chromium } = await import(process.env.PLAYWRIGHT_MODULE ?? new URL('../../../runtimes/worker/node_modules/playwright/index.mjs', import.meta.url));
const web = new URL(process.env.WEB_URL ?? 'http://127.0.0.1:5187/');
assert.equal(web.hostname, '127.0.0.1');
const out=process.env.REVIEW_OUT ?? '/private/tmp/whippet-m10-web-review/publish-storm/latest';
await mkdir(out,{recursive:true});
const browser=await chromium.launch({headless:true,executablePath:process.env.CHROMIUM_EXECUTABLE});
const results=[];const now='2026-11-13T00:00:00Z',tid='synthetic-usecase',sid='synthetic-session',wid='synthetic-workspace',pid='synthetic-plan';
const user={id:'dev-qa',name:'QA User',role:'none',permissions:{createWorkspace:false,manageUsers:false,manageSuperAdmins:false}};
const access={manageTests:true,manageSettings:false,manageMembers:false,manageWorkspaceAdmins:false,manageAgentTokens:false};
const workspace={ siteReadiness: [], management: { state: 'active', revision: 1, archiveMode: null, archiveStartedAt: null, archivedAt: null },permissions:access,id:wid,name:'合成 API：發佈收斂測試',revision:1,authorizationRevision:1,lifecycle:'active',scopeStatus:'confirmed',settings:null,conversationId:'workspace-chat',activeRunId:null,currentProposal:null,sites:[],defaultTestUrl:'',timeoutMs:60000,roles:[],secretsAvailable:false,capabilities:Object.fromEntries(['aiExploration','aiExecution','manualExecution','credentialLogin'].map(k=>[k,{available:true,reason:null}]))};
const draft={testId:tid,editingSessionId:sid,revision:2,script:'// 合成：未執行測試',updatedAt:now,scriptOrigin:'manual',validationRunId:'validation',validationStatus:'succeeded',reportUrl:'/synthetic-report'};
const activity={authorEngine:'builtin',id:'validation',testId:tid,editingSessionId:sid,kind:'validation',status:'succeeded',draftRevision:2,createdAt:now,finishedAt:now,reportUrl:'/synthetic-report'};
const run={scriptOrigin:'manual',...activity,workspaceId:wid};
const version={id:'published-usecase',testId:tid,editingSessionId:sid,revision:2,script:draft.script,createdAt:now,validationRunId:run.id,summaryRunId:'summary',description:'合成已發佈版本',backgroundSummary:'僅回歸測試，沒有真後端寫入。',scriptOrigin:'ai',suggestedTags:['回歸']};
const versionSummary={id:version.id,testId:tid,revision:version.revision,createdAt:now,validationRunId:run.id,description:version.description,scriptOrigin:version.scriptOrigin,previousVersionId:null};
const conversationPath=`/tests/${tid}/versions/${version.id}/conversation`;
const candidate={testId:'candidate-module',versionId:'candidate-version',name:'合成候選',slug:'synthetic-candidate',moduleKind:'step',revision:2,bundleHash:'c'.repeat(64)};
try{for(const [size,width]of [['desktop',1440],['narrow',390]])for(const status of process.env.SUCCESS_ONLY? [200]:[200,409,503]){
 const context=await browser.newContext({viewport:{width,height:width===390?844:1000},reducedMotion:'reduce'});const page=await context.newPage();page.setDefaultTimeout(10000);const calls=[],errors=[];let published=false,signedIn=false,publishAt;
 const test=()=>({id:tid,workspaceId:wid,kind:'usecase',name:'合成發布收斂',description:'合成 fixture',tags:[],metadataRevision:published?2:1,publishedVersionId:published?version.id:null,activeEditingSession:published?null:{id:sid,status:'active',draftRevision:2,updatedAt:now}});
 const session=()=>({id:sid,testId:tid,workspaceId:wid,status:published?'published':'active',sourceVersionId:null,sourceVersion:null,conversationId:'chat',conversationSummary:null,contextRevision:1,draft:published?null:draft,summary:null,pendingRunIds:[],reclaimPending:false,publishedVersionId:published?version.id:null,createdAt:now,closedAt:published?now:null});
 let sequence=0;
 const plan=()=>({workflow:{planId:pid,testId:tid,editingSessionId:sid,revision:2,contextRevision:1,planRevision:3,lastProgressAt:now,delayed:false,sequence:++sequence,phase:published?'published':'ready_to_publish',actions:published?['run_version','edit']:['review','publish'],completedStages:1,runId:'summary'},id:pid,testId:tid,editingSessionId:sid,revision:3,baseRevision:2,contextRevision:1,status:published?'done':'composed',validationRunId:run.id,stages:[{id:'candidate',title:'合成新建',action:'create',status:'ready',module:{slug:candidate.slug,moduleKind:'step',description:'合成'},moduleTestId:candidate.testId,candidateVersionId:candidate.versionId,draftRevision:2,args:{}}]});
 const summary=()=>({runId:'summary',planId:pid,planRevision:3,batchHash:'b'.repeat(64),status:'succeeded',stale:false,publishReady:!published,message:'合成摘要',name:'合成批次',description:'合成完整摘要，無真實驗證。',backgroundSummary:'合成背景。',candidates:[candidate]});
 await page.addInitScript(()=>addEventListener('DOMContentLoaded',()=>{const b=document.createElement('div');b.textContent='合成 API 回歸測試 · 非真後端驗收';b.style.cssText='position:fixed;bottom:0;left:0;right:0;z-index:99999;background:#fff0b5;color:#432b00;text-align:center;padding:5px;pointer-events:none';document.body.append(b);}));
 page.on('pageerror',e=>errors.push(e.message));
 await page.route('**/api/**',async route=>{const req=route.request(),url=new URL(req.url()),path=url.pathname.replace('/api',''),query=url.searchParams,method=req.method();calls.push({method,path,at:Date.now(),body:req.postDataJSON()});let data,code=200;
 if(path==='/dev-login'){signedIn=true;data={user};}
 else if(path==='/me'){if(signedIn)data={user};else{code=401;data={error:{message:'請先登入'}};}}
 else if(path===`/workspaces/${wid}/interactive-reviews`||path===`/workspaces/${wid}/interactive-approvals`){code=404;data={};}
 else if(path==='/workspaces')data={items:[workspace]};
 else if(path===`/workspaces/${wid}`||path===`/workspaces/${wid}/settings`)data=workspace;
 else if(path===`/workspaces/${wid}/tests`)data={items:[test()]};
 else if(path===`/workspaces/${wid}/run-activity`){
   const view = query.get('view');
   const testIds = query.getAll('testId');
   const items = !testIds.length || testIds.includes(tid) ? [activity] : [];
   if (view === 'summary') data = { items, testIds: [tid], cursor: 'baseline', nextAfter: null };
   else if (view === 'changes') data = { items, testIds: [tid], cursor: 'baseline', completed: [], formalChanged: false, hasMore: false };
   else if (view === 'formal') data = { items: [], nextAfter: null, weekly: { total: 0, passed: 0, unsuccessful: 0 } };
   else data = { items };
 }
 else if(path===`/tests/${tid}`)data=test();
 else if(path===`/tests/${tid}/versions`)data=query.get('view')==='summary'?{items:published?[versionSummary]:[],nextAfter:null}:{items:published?[version]:[]};
 else if(path===`/tests/${tid}/versions/${version.id}`&&published)data=version;
 else if(path===conversationPath&&method==='GET'){
   const next=new URL(req.url()).searchParams.get('after')==='123';
   data={testId:tid,versionId:version.id,nextCursor:next?null:'123',messages:[next
     ? {id:'reply',role:'assistant',content:'已理解，會確認一筆待辦。',createdAt:now}
     : {id:'request',role:'user',content:'先確認一筆待辦。',createdAt:now}]};
 }
 else if(path===`/tests/${tid}/draft`)data=draft;
 else if(path===`/tests/${tid}/editing-sessions/${sid}`)data={session:session()};
 else if(path===`/tests/${tid}/editing-sessions`)data={items:[session()]};
 else if(path.endsWith('/conversation'))data={id:'chat',testId:tid,editingSessionId:sid,messages:[],nextCursor:null};
 else if(path===`/tests/${tid}/runs`){const items=query.get('scope')==='formal'||query.get('active')==='true'||(query.has('ids')&&!query.get('ids').split(',').includes(run.id))?[]:[run];data=query.get('view')==='summary'?{items,nextAfter:null}:{items};}
 else if(path===`/runs/${run.id}` && method==='GET')data=run;
 else if(path===`/runs/${run.id}/evidence` && method==='GET')data={runId:run.id,delegated:false,artifacts:[],evidenceAllowsPublish:false};
 else if(path.endsWith('/artifacts'))data={items:[]};
 else if(path===`/tests/${tid}/plan`)data={plan:plan()};
 else if(path===`/plans/${pid}/summary`&&method==='GET')data={summary:summary()};
 else if(path===`/plans/${pid}/publish`&&method==='POST'){publishAt=Date.now();code=status;if(status===200){published=true;data={usecaseVersion:version,moduleVersions:[{...version,id:candidate.versionId,testId:candidate.testId}]};}else data={error:{code:status===409?'CONFLICT':'UNAVAILABLE',message:`合成${status}：不可假稱發佈成功`}};}
 else {code=404;data={error:{code:'UNHANDLED',message:path}};errors.push(`unhandled ${method} ${path}`);}
 await route.fulfill({status:code,contentType:'application/json',body:JSON.stringify(data)});
 });
 const label=`${size}-${status}`;let result={label,status,windowMs:4000};
 try{
 await page.goto(web.href);await page.getByRole('button',{name:'登入',exact:true}).click();if(width<=960)await page.getByRole('button',{name:'測試列表',exact:true}).click();await page.locator('.test-item').first().click();await page.locator('#side-tab-script').waitFor({state:'attached'});await page.getByRole('button',{name:'進階資訊',exact:true}).click();await page.getByRole('tab',{name:'驗證與發佈',exact:true}).click();const panel=page.locator('.plan-panel');await panel.getByRole('checkbox').check();await panel.getByRole('button',{name:'確認整批發佈',exact:true}).click();
 await page.waitForTimeout(2000);const targetCalls=()=>calls.filter(c=>c.at>=publishAt&&c.method==='GET'&&[ `/tests/${tid}`,`/tests/${tid}/versions`,`/tests/${tid}/versions/${version.id}`].includes(c.path));const first=targetCalls().length;await page.waitForTimeout(2000);const total=targetCalls().length;result={...result,firstWindowGets:first,secondWindowGets:total-first,totalTargetGets:total,publishPosts:calls.filter(c=>c.path.endsWith('/publish')&&c.method==='POST').length};
 await page.screenshot({path:`${out}/${label}.png`,fullPage:true,animations:'disabled'});await writeFile(`${out}/${label}.txt`,await page.locator('body').innerText());
 assert.equal(result.publishPosts,1);assert.equal(calls.filter(c=>c.method==='POST'&&c.path.endsWith('/editing-session')).length,0);assert.equal(calls.filter(c=>c.method==='POST'&&c.path.endsWith('/summary')).length,0);
 assert.equal(result.secondWindowGets,0,'GETs must stop after published/failed transition, not continuously re-fetch');assert.ok(total<=12,`unexpected GET burst ${total}`);
 if(status===200){
  assert.equal(await page.getByRole('tab',{name:'概覽',exact:true}).getAttribute('aria-selected'),'true');
  await page.locator('.test-head').getByRole('heading',{name:'合成發布收斂',exact:true}).waitFor();
  assert.equal(await page.getByText('正在載入測試詳情…',{exact:true}).count(),0);
  await page.getByRole('tab',{name:'概覽',exact:true}).click();
  await page.waitForTimeout(300);
  assert.equal(targetCalls().length,total,'stable general mode must not trigger another fetch');
  const side=page.locator('.overview-side');
  assert.deepEqual(await side.locator(':scope > :is(section,details) h2').evaluateAll(items=>items.map(item=>item.id)),['test-tags-title','published-script-title','versions-title']);
  const advanced=side.locator('details.published-script-section');
  assert.equal(await advanced.evaluate(el=>el.open),false);
  await advanced.getByText('進階資訊',{exact:true}).press('Enter');
  const script=advanced.getByRole('textbox',{name:'正式版本腳本（唯讀）'});
  await script.waitFor();
  assert.equal(await script.evaluate(el=>el.readOnly),true);
  assert.equal(await script.inputValue(),version.script);
  await script.scrollIntoViewIfNeeded();
  await page.screenshot({path:`${out}/${label}-readonly.png`});
  await page.getByRole('button',{name:'採用 AI 建議標籤 回歸',exact:true}).waitFor();
  const viewVersion=page.getByRole('button',{name:'檢視版本 2'});
  await viewVersion.click();
  const details=page.getByRole('dialog',{name:'版本詳情 · 版本 2'});
  await details.getByText('這是第一個已發佈版本。',{exact:true}).waitFor();
  const conversationGets=()=>calls.filter(call=>call.method==='GET'&&call.path===conversationPath).length;
  assert.equal(conversationGets(),0,'version chat is loaded on demand');
  await details.getByText('查看對話歷程',{exact:true}).click();
  const messages=details.getByRole('list',{name:'版本對話歷程'});
  await messages.getByText('先確認一筆待辦。',{exact:true}).waitFor();
  await details.getByRole('button',{name:'載入更多訊息'}).click();
  await messages.getByText('已理解，會確認一筆待辦。',{exact:true}).waitFor();
  assert.equal(await messages.getByRole('listitem').count(),2);
  assert.equal(conversationGets(),2);
  assert.equal(await details.getByRole('textbox').count(),0,'version chat is read only');
  await page.keyboard.press('Escape');
  await details.waitFor({state:'hidden'});
  assert.equal(await viewVersion.evaluate(button=>button===document.activeElement),true,'closing version details must return focus to the opener');
 }
 else {assert.equal(published,false);assert.equal(await page.getByRole('tab',{name:'對話編輯',exact:true}).getAttribute('aria-selected'),'true');assert.ok(await panel.getByRole('button',{name:'確認整批發佈',exact:true}).isDisabled());assert.equal(await panel.getByRole('checkbox').isChecked(),false);}
 assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth)<=width);assert.deepEqual(errors,[]);result.verdict='PASS';
 }catch(e){await page.screenshot({path:`${out}/${label}-failure.png`,fullPage:true,animations:'disabled'});await writeFile(`${out}/${label}-failure.txt`,await page.locator('body').innerText());result.verdict='FAIL';result.error=e.message;process.exitCode=1;}
 result.errors=errors;results.push(result);await writeFile(`${out}/${label}-requests.json`,JSON.stringify(calls,null,2));await context.close();
}}finally{await writeFile(`${out}/results.json`,JSON.stringify(results,null,2));await browser.close();console.log(JSON.stringify({out,results},null,2));}
