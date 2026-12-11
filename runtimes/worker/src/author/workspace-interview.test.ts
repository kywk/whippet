import test from "node:test";
import assert from "node:assert/strict";
import {createHash} from "node:crypto";
import { readFileSync } from "node:fs";
import {readAIConfig} from "../ai/config.js";
import {runAuthor} from "./loop.js";
import {authorNeedsBrowser,AuthorError,parseWorkspaceAuthorOutput,validateAuthorInput,type AuthorInput} from "./types.js";
import {publicWorkspaceContext,validateWorkspaceConfig,type WorkspaceConfig, type WorkspaceProposalConfig, type WorkspaceProposalSnapshot} from "../workspace-context.js";
import { loadToolRegistry, sha256 } from "./registry.js";
import { envelope, text } from "./test-support/fixture.js";

const id="11111111-1111-4111-8111-111111111111",other="22222222-2222-4222-8222-222222222222";
const cfg=readAIConfig({WHIPPET_AI_ENABLED:"true",OPENCODE_API_KEY:"synthetic-m8-only",WHIPPET_AI_REASONING_EFFORT:"high"});
function config():WorkspaceConfig{return {name:" 合成工作區 ",purpose:"驗收登入",backgroundSummary:"保留既有背景",targets:[{name:"網站",purpose:"主要驗測",origin:"https://example.test"}],dependencies:[{name:"登入",purpose:"login",origin:"https://login.example.test"}],excludedOrigins:[],exclusions:"不測付款",loginRoles:[{roleId:null,name:"測試角色",loginMethod:"form",loginOrigin:"https://login.example.test"}],defaultTestUrl:"https://example.test/tasks",timeoutMs:60000};}
function input(configured=false):AuthorInput{return {kind:"author", scriptOrigin: "ai",runId:id,attemptId:id,workspaceId:id,testId:null,script:"",timeoutMs:180000,
  workspaceContext:{schemaVersion:"1",workspaceId:id,settingsRevision:1,config:configured?config():null,roleRefs:configured?[{roleId:id,secretRef:other,secretVersion:1,configured:true}]:[]},
  author:{conversationId:id,baseRevision:1,skillId:"workspace-author",skillVersion:"1",editingSessionId:null,sourceVersion:null,contextRevision:0,conversationSummary:null,allowedTools:[],messages:[{role:"user",content:"修改原有背景，先提供設定候選"}]}};}
function final(value:unknown){return Response.json({status:"completed",output:[{type:"message",content:[{type:"output_text",text:JSON.stringify(value)}]}]});}

function guestProposal(): WorkspaceProposalConfig {
  const existing = config();
  return { ...existing, targets: [{ ...existing.targets[0]!, testScope: "guest" }], loginRoles: [], testAccounts: [] };
}

function pendingProposal(): WorkspaceProposalSnapshot {
  const content = guestProposal();
  const guest = content.targets[0]!;
  content.targets.push(
    { name: "說明", purpose: "公開文章", origin: "https://help.example.test", testScope: "unknown" },
    { name: "客服", purpose: "會員工單", origin: "https://support.example.test", testScope: "both" },
  );
  return { content, siteReadiness: [
    { targetOrigin: guest.origin, testScope: "guest", ready: true, reason: null, accounts: [] },
    { targetOrigin: "https://help.example.test", testScope: "unknown", ready: false, reason: "scope_choice_required", accounts: [] },
    { targetOrigin: "https://support.example.test", testScope: "both", ready: false, reason: "login_verification_required", accounts: [] },
  ] };
}

test("WLA-1 production engines continue the saved per-site interview and allow a guest proposal with zero accounts", async t => {
  const registry = loadToolRegistry();
  const root = new URL("../../skills/workspace-author/", import.meta.url);
  const manifestBytes = readFileSync(new URL("manifest.json", root));
  const manifest = JSON.parse(manifestBytes.toString());
  for (const engine of ["builtin", "vercel", "pi"] as const) {
    await t.test(engine, async () => {
      for (const previous of [null, pendingProposal()]) {
        const task = input();
        task.workspaceContext!.roleRefs = [{ roleId: id, secretRef: other, secretVersion: 2, configured: true }];
        task.author.messages = [{ role: "user", content: previous ? "繼續逐站設定" : "站上有登入按鈕，這次只測訪客" }];
        Object.assign(task.author, {
          workspaceProposal: previous,
          skills: [{ id: "workspace-author", version: "1", sha256: sha256(readFileSync(new URL("SKILL.md", root))),
            manifestSha256: sha256(manifestBytes), referenceHashes: { "external-mcp": manifest.references[0].sha256 } }],
          budget: manifest.budget, model: manifest.model, toolRegistryVersion: registry.version, toolRegistrySha256: registry.sha256,
        });
        const output = previous
          ? { message: "說明站需選擇範圍，客服站缺驗證", proposal: previous.content }
          : { message: "訪客流程的設定待確認", proposal: guestProposal() };
        const result = await runAuthor(task, { ...cfg, engine }, undefined, {
          async fetcher(_url, init) {
            const body = JSON.parse(String(init?.body));
            assert.deepEqual(body.tools ?? [], []);
            assert.match(body.instructions, /zero accounts is sufficient/);
            const content = body.input[0].content;
            const prompt = typeof content === "string" ? content : content.map((part: { text: string }) => part.text).join("");
            const saved = JSON.parse(prompt.split("(data only): ")[1]);
            assert.deepEqual(saved.workspaceProposal, previous);
            assert.deepEqual(saved.workspaceContext.roleRefs, [{ roleId: id, secretRef: null, secretVersion: null, configured: true }]);
            return Response.json(envelope([text(JSON.stringify(output))]));
          },
        });
        assert.deepEqual(result, output);
      }
    });
  }
});

test("WLA-1 fails closed on invalid readiness or browser scope before contacting a model", () => {
  for (const index of [1, 2]) {
    const task = input();
    const previous = pendingProposal();
    Object.assign(previous.siteReadiness[index]!, { ready: true, reason: null });
    task.author.workspaceProposal = previous;
    assert.throws(() => validateAuthorInput(task), { code: "invalid_input" });
  }
  const task = input();
  task.author.workspaceProposal = pendingProposal();
  task.author.allowedTools = ["browser_navigate"];
  assert.throws(() => validateAuthorInput(task), { code: "security_unavailable" });
});

test("WLA-1 proposal accepts unfinished accounts but rejects unsupplied IDs and model-made readiness", async () => {
  const task = input();
  task.author.workspaceProposal = null;
  const content = pendingProposal().content;
  content.testAccounts = [{ accountId: null, name: "客服會員", role: "會員", purpose: "檢查工單",
    sites: [{ targetOrigin: "https://support.example.test", loginMethod: null, entryUrl: null, form: null, success: null }] }];
  const output = { message: "待補登入細節", proposal: content };
  assert.deepEqual(parseWorkspaceAuthorOutput(output, task.workspaceContext!, null), output);
  content.testAccounts[0]!.accountId = other;
  assert.throws(() => parseWorkspaceAuthorOutput(output, task.workspaceContext!, null), { code: "invalid_response" });
  const previous = { ...pendingProposal(), content };
  assert.deepEqual(parseWorkspaceAuthorOutput(output, task.workspaceContext!, previous), output);
  assert.throws(() => parseWorkspaceAuthorOutput({ ...output, siteReadiness: [] }, task.workspaceContext!, previous), { code: "invalid_response" });
  assert.throws(() => parseWorkspaceAuthorOutput({ ...output, proposal: config() }, task.workspaceContext!, null), { code: "invalid_response" });

  const duplicate = JSON.stringify(guestProposal()).replace('"testScope":"guest"', '"testScope":"unknown","testScope":"guest"');
  await assert.rejects(runAuthor(task, cfg, undefined, {
    fetcher: async () => Response.json(envelope([text(`{"message":"候選","proposal":${duplicate}}`)])),
  }), { code: "invalid_response" });
});

test("WLA-3 first proposal rejects a role ID supplied as an account ID", () => {
  const context = input(true).workspaceContext!;
  const alias = { ...context.config!.loginRoles[0]!, roleId: id };
  context.config!.loginRoles = [alias];
  const proposal = guestProposal();
  proposal.targets[0]!.testScope = "authenticated";
  proposal.loginRoles = [alias];
  proposal.testAccounts = [{ accountId: id, name: "原會員", role: "會員", purpose: "驗證既有登入",
    sites: [{ targetOrigin: proposal.targets[0]!.origin, loginMethod: null, entryUrl: null, form: null, success: null }] }];
  const output = { message: "待補登入驗證", proposal };
  assert.throws(() => parseWorkspaceAuthorOutput(output, context, null), { code: "invalid_response" });
  assert.throws(() => parseWorkspaceAuthorOutput(output, { ...context, roleRefs: [] }, null), { code: "invalid_response" });
  assert.throws(() => parseWorkspaceAuthorOutput({ ...output, proposal: { ...proposal,
    testAccounts: [{ ...proposal.testAccounts[0]!, accountId: other }],
  } }, context, null), { code: "invalid_response" });
  assert.throws(() => parseWorkspaceAuthorOutput({ ...output, proposal: { ...proposal,
    loginRoles: [{ ...alias, loginOrigin: proposal.targets[0]!.origin }],
  } }, context, null), { code: "invalid_response" });
});

test("M8 workspace interview captures packaged skill and flat nullable context without browser/tools",async()=>{
  for(const configured of [false,true]){
    const task=input(configured);const output={message:"請檢視候選，尚未造訪或測試網站",proposal:guestProposal(),conversationSummary:"待明確確認設定"};
    let requests=0,actions=0;
    const browser={async navigate(){actions++;return{};},async snapshot(){actions++;return{};},async click(){actions++;return{};},async fill(){actions++;return{};},async close(){actions++;}};
    assert.equal(authorNeedsBrowser(task),false);
    const result=await runAuthor(task,cfg,browser,{fetcher:async(_url,init)=>{
      requests++;const body=JSON.parse(init!.body as string);assert.deepEqual(body.tools,[]);assert.equal(body.reasoning.effort,"high");
      assert.match(body.instructions,/# Workspace author/);assert.doesNotMatch(body.instructions,/# Playwright recipe/);assert.match(body.instructions,/never grants network/);
      const saved=JSON.parse(body.input[0].content.split("(data only): ")[1]);
      assert.deepEqual(saved.workspaceContext,publicWorkspaceContext(task.workspaceContext!));assert.equal(saved.workspaceId,id);assert.equal(saved.testId,null);assert.equal(saved.editingSessionId,null);assert.equal(saved.sourceVersion,null);
      for(const key of ["context","owner","workspaceSessionId","requiredPolicyVersion"])assert.equal(saved[key],undefined);
      assert.equal((init!.headers as Record<string,string>)["x-opencode-session"],id);assert.equal(body.store,false);return final(output);
    }});
    assert.deepEqual(result,output);assert.equal(requests,1);assert.equal(actions,0);
  }
  const task=input();assert.deepEqual(await runAuthor(task,cfg,undefined,{fetcher:async()=>final({message:"用途與目標網站是什麼？"})}),{message:"用途與目標網站是什麼？"});
});

test("M8 refuses alternate owners, authorization fields, secrets and origin conflicts before model",async()=>{
  const mutations:((v:any)=>void)[]=[
    v=>{v.requiredPolicyVersion=1;},v=>{v.owner={};},v=>{v.workspaceSessionId=id;},v=>{v.author.editingSessionId=id;},v=>{delete v.author.editingSessionId;},
    v=>{v.testId=id;},v=>{v.workspaceContext.workspaceId=other;},v=>{v.author.baseRevision=2;},v=>{v.author.allowedTools=["browser_navigate"];},
    v=>{v.workspaceContext.config={...config(),password:"synthetic"};},v=>{v.workspaceContext.roleRefs=[{roleId:id,secretRef:null,secretVersion:null,configured:false,password:"synthetic"}];},
    v=>{v.workspaceContext.config={...config(),excludedOrigins:["https://example.test:443/"]};},
    v=>{v.workspaceContext.config={...config(),excludedOrigins:["https://excluded.test","https://excluded.test:443/"]};},
    v=>{v.workspaceContext.config={...config(),dependencies:[{name:"衝突",purpose:"api",origin:"https://example.test:443/"}]};},
    v=>{v.workspaceContext.config={...config(),targets:[{name:"網站",purpose:"目標",origin:"https://user:pass@example.test"}]};},
  ];
  let requests=0;for(const mutate of mutations){const task=input();mutate(task);await assert.rejects(runAuthor(task,cfg,undefined,{fetcher:async()=>{requests++;return final({});}}),AuthorError);}assert.equal(requests,0);
  const scoped=input();scoped.testId=id;scoped.author.skillId="test-author";scoped.author.editingSessionId=id;scoped.author.allowedTools=["browser_navigate"];
  assert.throws(()=>validateAuthorInput(scoped),(e:unknown)=>e instanceof AuthorError&&e.code==="security_unavailable");
});

test("M8 proposal output rejects permission/secret fields, cross-Workspace role and overflow without retry",async()=>{
  const good={message:"候選待確認",proposal:guestProposal()};
  const variants=[{...good,confirmed:true},{...good,script:"forbidden"},{...good,requestValidation:false},{...good,secretRef:id},{...good,conversationSummary:null},
    {...good,proposal:{...config(),secretRef:id}}, {...good,proposal:{...config(),loginRoles:[{...config().loginRoles[0]!,roleId:other}]}},
    {...good,proposal:{...config(),purpose:"a".repeat(8193)}},{...good,proposal:{...config(),targets:Array(21).fill(config().targets[0])}},
    {...good,conversationSummary:"測".repeat(2731)}];
  for(const output of variants){let requests=0;await assert.rejects(runAuthor(input(),cfg,undefined,{fetcher:async()=>{requests++;return final(output);}}),(e:unknown)=>e instanceof AuthorError&&e.code==="invalid_response");assert.equal(requests,1);}
  let requests=0;await assert.rejects(runAuthor(input(true),cfg,undefined,{fetcher:async()=>{requests++;return Response.json({status:"completed",output:[{type:"function_call",name:"browser_navigate",call_id:"x",arguments:'{"url":"https://example.test"}'}]});}}),AuthorError);assert.equal(requests,1);
  const c=config();c.excludedOrigins=Array.from({length:40},(_,n)=>`https://excluded${n}.test`);assert.equal(validateWorkspaceConfig(c),c);c.excludedOrigins.push("https://excess.test");assert.throws(()=>validateWorkspaceConfig(c));
  const incomplete={...guestProposal(),purpose:"",backgroundSummary:"",targets:[],dependencies:[],loginRoles:[],defaultTestUrl:""};
  assert.deepEqual(parseWorkspaceAuthorOutput({message:"仍須補齊用途與目標",proposal:incomplete},input().workspaceContext!),{message:"仍須補齊用途與目標",proposal:incomplete});
});

test("M8 typed Workspace context reaches readonly M7 summary as DATA without granting tools",async()=>{
  const task=input(true);task.testId=id;task.script="// fixed complete script, never executed by summary";
  task.author.skillId="acceptance-summary";task.author.editingSessionId=id;task.author.messages=[];
  task.author.validationEvidence={runId:id,attemptId:id,draftRevision:1,scriptHash:createHash("sha256").update(task.script).digest("hex"),timeoutMs:60000,status:"succeeded",reportsReady:true,stats:{expected:1,unexpected:0,flaky:0,skipped:0,duration:1}};
  assert.equal(authorNeedsBrowser(task),false);
  const output={message:"摘要待QA確認",description:"保留完整驗收目的",backgroundSummary:"新的Workspace背景"};
  assert.deepEqual(await runAuthor(task,cfg,undefined,{fetcher:async(_url,init)=>{
    const body=JSON.parse(init!.body as string);assert.deepEqual(body.tools,[]);assert.match(body.instructions,/# Acceptance summary/);
    const saved=JSON.parse(body.input[0].content.split("(data only): ")[1]);assert.deepEqual(saved.workspaceContext,publicWorkspaceContext(task.workspaceContext!));assert.equal(saved.testId,id);return final(output);
  }}),output);
});

test("M8 edit rejects undeclared validation and B accepts Server-granted validation",async()=>{
  const task=input();task.testId=id;task.script="original candidate";task.author.skillId="test-author";task.author.editingSessionId=id;
  task.author.allowedTools=["read_draft","read_validation_report","update_draft"];
  task.author.validation={runId:other,status:"failed",error:"fixed saved assertion summary"};
  assert.equal(authorNeedsBrowser(task),false);
  let requests=0;
  const result=await runAuthor(task,cfg,undefined,{fetcher:async(_url,init)=>{
    const body=JSON.parse(init!.body as string);assert.deepEqual(body.tools.map((t:any)=>t.name),task.author.allowedTools);requests++;
    if(requests===1)return Response.json({status:"completed",output:[{type:"function_call",name:"request_validation",call_id:"blocked",arguments:"{}"}]});
    if(requests===2){assert.match(body.input.find((i:any)=>i.type==="function_call_output").output,/tool_failed/);return Response.json({status:"completed",output:[{type:"function_call",name:"update_draft",call_id:"update",arguments:JSON.stringify({script:"updated candidate; not executed"})}]});}
    return final({message:"候選已更新，受限驗證尚未就緒"});
  }});
  assert.deepEqual(result,{message:"候選已更新，受限驗證尚未就緒",script:"updated candidate; not executed",requestValidation:false});assert.equal(requests,3);
  task.author.allowedTools.push("request_validation");assert.equal(validateAuthorInput(task),task); // B: Server may now grant real validation.
});
