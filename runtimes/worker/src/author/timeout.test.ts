import test from 'node:test';
import assert from 'node:assert/strict';
import {runAuthor} from './loop.js';
import {readAIConfig} from '../ai/config.js';
import type {AuthorInput} from './types.js';

const id='11111111-1111-4111-8111-111111111111';
const config=readAIConfig({WHIPPET_AI_ENABLED:'true',OPENCODE_API_KEY:'synthetic-only'});
test('non-OK response cleanup obeys total deadline and cancellation without changing provider failure',async()=>{
 for(const mode of ['resolved','rejected','timeout','cancel'] as const){
  const input:AuthorInput={kind:'author', scriptOrigin: "ai",runId:id,attemptId:id,script:'',timeoutMs:60,author:{skillId:"test-author",skillVersion:"1",editingSessionId:id,contextRevision:0,sourceVersion:null,conversationSummary:null,allowedTools:["read_draft","read_validation_report","update_draft","request_validation","browser_navigate","browser_snapshot","browser_click","browser_fill"],conversationId:id,baseRevision:1,messages:[{role:'user',content:'synthetic'}]}};
  const controller=new AbortController();let cancels=0;let requestSignal:AbortSignal|null|undefined;
  const timer=mode==='cancel'?setTimeout(()=>controller.abort(),15):undefined;
  let watchdog:ReturnType<typeof setTimeout>|undefined;
  try{
   const outcome=await Promise.race([
    runAuthor(input,config,undefined,{signal:controller.signal,fetcher:async(_url,init)=>{
     requestSignal=init?.signal;
     return {ok:false,body:{cancel:()=>{cancels++;return mode==='resolved'?Promise.resolve():mode==='rejected'?Promise.reject(new Error('synthetic')):new Promise(()=>{});}}} as unknown as Response;
    }}).then(()=> 'unexpected-success',(error:unknown)=>(error as {code?:string}).code),
    new Promise<string>(resolve=>{watchdog=setTimeout(()=>resolve('cleanup-hung'),500);}),
   ]);
   assert.equal(outcome,mode==='timeout'?'timed_out':mode==='cancel'?'cancelled':'provider_failed',mode);
   assert.equal(cancels,1);
   assert.equal(requestSignal?.aborted,mode==='timeout'||mode==='cancel');
  }finally{clearTimeout(timer);clearTimeout(watchdog);}
 }
});

import {mkdtemp,readFile,writeFile,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
import {createInterface} from 'node:readline';
import {loadToolRegistry,sha256} from './registry.js';
import type {SkillManifest} from './manifest.js';
import {runtimeDigest,type AuthorRuntime} from './runtime.js';
import {fileURLToPath} from 'node:url';

test('real main entry emits fixed observations only for explicit M109 opt-in',async()=>{
 const root=await mkdtemp(join(tmpdir(),'whippet-observer-gate-'));
 try{
  const skills=new URL('../../skills/test-author/',import.meta.url);
  const raw=await readFile(new URL('manifest.json',skills));
  const manifest:SkillManifest=JSON.parse(raw.toString());
  const registry=loadToolRegistry();
  const runtime:AuthorRuntime=JSON.parse(await readFile(new URL('../../../../contracts/testdata/agent-runtime.json',import.meta.url),'utf8'));
  runtime.engine=runtime.profileId='builtin';
  runtime.sha256=runtimeDigest(runtime);
  const task:AuthorInput={
   kind:'author',scriptOrigin:'ai',runId:id,attemptId:id,workspaceId:id,testId:id,agentGateway:true,script:'',timeoutMs:3000,
   author:{conversationId:id,baseRevision:1,skillId:'test-author',skillVersion:'1',editingSessionId:id,
    contextRevision:1,sourceVersion:null,conversationSummary:null,allowedTools:[],messages:[{role:'user',content:'synthetic'}],
    companyAgent:{id:'fixture',harness:runtime.engine,domainInstructions:'Synthetic test only.'},runtime,
    skills:[{id:manifest.id,version:manifest.version,sha256:sha256(await readFile(new URL('SKILL.md',skills))),
     manifestSha256:sha256(raw),referenceHashes:Object.fromEntries(manifest.references.map(ref=>[ref.id,ref.sha256]))}],
    budget:manifest.budget,model:manifest.model,toolRegistryVersion:registry.version,toolRegistrySha256:registry.sha256},
  };
  for(const [m109,enabled] of [['',false],['0',false],['true',false],['1',true]] as const){
   const work=await mkdtemp(join(root,'attempt-'));
   await writeFile(join(work,'input.json'),JSON.stringify(task));
   // Reject the actual Gateway request over stdio without credentials or network access.
   const child=spawn(process.execPath,[fileURLToPath(new URL('./main.js',import.meta.url)),'--agent-gateway'],
    {timeout:5000,env:{WHIPPET_WORK_DIR:work,WHIPPET_M109_DIAGNOSTICS:m109}});
   const closed=once(child,'close');
   let stderr='',requests=0;
   const messages:string[]=[];
   child.stderr.on('data',chunk=>{stderr+=chunk;});
   for await(const line of createInterface({input:child.stdout})){
    assert(!line.includes('synthetic-fetch-rejection'));
    const frame=JSON.parse(line);
    if(frame.kind==='log'){messages.push(frame.message);continue;}
    assert.equal(frame.kind,'gateway_model_request');
    assert.equal(frame.attemptId,id);
    requests++;
    child.stdin.write(JSON.stringify({kind:'gateway_response',attemptId:id,requestId:frame.requestId,
     result:{error:'synthetic-fetch-rejection'}})+'\n');
   }
   assert.deepEqual(await closed,[1,null]);
   assert(!stderr.includes('synthetic-fetch-rejection'));
   assert.equal(requests,1);
   const observations=messages.filter(message=>message.startsWith('author:observe:'));
   assert.deepEqual(observations,enabled?['author:observe:1:started','author:observe:1:fetchInvoked','author:observe:1:failed']:[]);
   assert.equal(messages.some(message=>message.startsWith('m109_diagnostic:')),m109==='1');
  }
 }finally{await rm(root,{recursive:true,force:true});}
});
