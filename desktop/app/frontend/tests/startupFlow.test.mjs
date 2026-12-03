import {test} from 'node:test';
import assert from 'node:assert/strict';
import {startSavedConfiguration,StartupCancelled} from '../src/startupFlow.ts';
const model='vllm-sr/Decision-2.0-Kai-0.6B';
function fixture(overrides={}){
 const state={config:{listen:'127.0.0.1:4040',mappings:[{prefix:'/api/local',target_url:'https://api.example.test',type:'api',api_key_vault_ref:'opaque-ref'}],decision:{enabled:true,model}},unlocked:false,exists:true,running:false,pending:false,modelReady:false,job:false,failed:false,otherModel:false,installed:true,...overrides};
 const calls=[],steps=[];
 const call=async(method,...args)=>{
  calls.push({method,args});
  switch(method){
   case 'Saved':return structuredClone(state.config);
   case 'Check':return;
   case 'VaultState':return {exists:state.exists,unlocked:state.unlocked};
   case 'ViewState':return {state:state.running?'running':'stopped',pending_apply:state.pending};
   case 'ModelAvailability':return {reachable:state.modelReady||state.otherModel,models:state.modelReady?[model]:state.otherModel?['other-model']:[]};
   case 'ModelStatus':return {busy:state.job,failed:state.failed,summary:state.failed?'모델 준비 실패':''};
   case 'ModelPrerequisites':return {supported:true,runtime_installed:state.installed,connected:true,os:'linux',memory_known:true,model_ready:state.modelReady,running_model:''};
   case 'ModelActionForModel':state.job=true;return;
   case 'Start':state.running=true;return;
   case 'Apply':state.running=true;state.pending=false;return;
   default:throw new Error('unexpected RPC '+method);
  }
 };
 const options={call,progress:(step,value)=>steps.push({step,...value}),unlock:async()=>{calls.push({method:'userUnlock'});state.unlocked=true;},confirm:async()=>true,wait:async()=>{state.job=false;state.modelReady=!state.failed;}};
 return {state,calls,steps,options};
}
test('unlocks on demand, waits for the saved model response, then starts the gateway',async()=>{
 const f=fixture();await startSavedConfiguration(f.options);
 const names=f.calls.map(c=>c.method);
 assert.ok(names.indexOf('userUnlock')<names.indexOf('ModelActionForModel'));
 assert.ok(names.indexOf('ModelActionForModel')<names.indexOf('Start'));
 assert.deepEqual(f.calls.find(c=>c.method==='ModelActionForModel').args,['start',model]);
 assert.equal(f.steps.at(-1).state,'ready');assert.equal(f.state.running,true);
 assert.ok(f.steps.some(s=>s.step==='vault'&&s.state==='waiting'));
});
test('cancelling the password prompt starts neither model nor gateway',async()=>{
 const f=fixture();f.options.unlock=async()=>{throw new StartupCancelled('cancel');};
 await assert.rejects(startSavedConfiguration(f.options),StartupCancelled);
 assert.equal(f.calls.some(c=>['Start','ModelActionForModel'].includes(c.method)),false);
});
test('disabled discovery and no active vault keys skip model and password work',async()=>{
 const f=fixture();delete f.state.config.decision;f.state.config.mappings[0].active=false;
 await startSavedConfiguration(f.options);
 assert.equal(f.calls.some(c=>['VaultState','userUnlock','ModelActionForModel','ModelAvailability'].includes(c.method)),false);
 assert.ok(f.steps.some(s=>s.step==='model'&&s.state==='skipped'));
});
test('already running services are checked without a restart or unnecessary unlock',async()=>{
 const f=fixture({running:true,modelReady:true});await startSavedConfiguration(f.options);
 assert.equal(f.calls.some(c=>['Start','Apply','userUnlock','ModelActionForModel'].includes(c.method)),false);
});
test('model failure stops the gateway step and reports the failed stage',async()=>{
 const f=fixture({unlocked:true});f.options.wait=async()=>{f.state.job=false;f.state.failed=true;};
 await assert.rejects(startSavedConfiguration(f.options),/모델 준비 실패/);
 assert.equal(f.calls.some(c=>c.method==='Start'),false);
 assert.equal(f.steps.at(-1).step,'model');assert.equal(f.steps.at(-1).state,'error');
});
test('a different model is never stopped or replaced automatically',async()=>{
 const f=fixture({unlocked:true,otherModel:true});await assert.rejects(startSavedConfiguration(f.options),/다른 모델/);
 assert.equal(f.calls.some(c=>['ModelActionForModel','ModelAction','Start'].includes(c.method)),false);
});
test('a saved configuration change during the prompt aborts the old plan',async()=>{
 const f=fixture();f.options.unlock=async()=>{f.state.unlocked=true;f.state.config.listen='127.0.0.1:5050';};
 await assert.rejects(startSavedConfiguration(f.options),/설정이 변경/);
 assert.equal(f.calls.some(c=>['ModelActionForModel','Start'].includes(c.method)),false);
});
test('pending saved changes require restart confirmation before touching runtime',async()=>{
 const f=fixture({running:true,pending:true,modelReady:true});f.options.confirm=async()=>false;
 await assert.rejects(startSavedConfiguration(f.options),StartupCancelled);
 assert.equal(f.calls.some(c=>['Apply','Start','userUnlock'].includes(c.method)),false);
});
test('pending changes are applied once after confirmation',async()=>{
 const f=fixture({running:true,pending:true,modelReady:true,unlocked:true});let confirms=0;f.options.confirm=async()=>{confirms++;return true;};
 await startSavedConfiguration(f.options);assert.equal(confirms,1);assert.equal(f.calls.filter(c=>c.method==='Apply').length,1);
});
test('explicit restart reapplies saved settings and unlocks the vault even with no pending changes',async()=>{
 const f=fixture({running:true,modelReady:true});let confirms=0;f.options.confirm=async()=>{confirms++;return true;};
 await startSavedConfiguration({...f.options,restart:true});
 assert.equal(confirms,1);assert.equal(f.calls.filter(c=>c.method==='Apply').length,1);
 assert.ok(f.calls.findIndex(c=>c.method==='userUnlock')<f.calls.findIndex(c=>c.method==='Apply'));
});
test('cancelled explicit restart leaves the running gateway untouched',async()=>{
 const f=fixture({running:true,modelReady:true});f.options.confirm=async()=>false;
 await assert.rejects(startSavedConfiguration({...f.options,restart:true}),StartupCancelled);
 assert.equal(f.calls.some(c=>['Apply','Start','userUnlock'].includes(c.method)),false);
});
test('installation cancellation does not launch a model or gateway',async()=>{
 const f=fixture({unlocked:true,installed:false});f.options.confirm=async()=>false;
 await assert.rejects(startSavedConfiguration(f.options),StartupCancelled);
 assert.equal(f.calls.some(c=>['ModelActionForModel','Start'].includes(c.method)),false);
});
test('missing vault and missing configuration fail before model work',async()=>{
 const f=fixture({exists:false});await assert.rejects(startSavedConfiguration(f.options),/보관함이 없습니다/);
 assert.equal(f.calls.some(c=>c.method==='ModelActionForModel'),false);
 const empty=fixture();empty.state.config.mappings=[];await assert.rejects(startSavedConfiguration(empty.options),/서비스 설정/);
});

test('waits briefly for a model endpoint that becomes ready after its launch task exits',async()=>{
 const f=fixture({unlocked:true});let ticks=0,time=0;f.options.now=()=>time;f.options.wait=async()=>{time+=10000;ticks++;f.state.job=false;if(ticks>=3)f.state.modelReady=true;};
 await startSavedConfiguration(f.options);assert.equal(f.state.running,true);assert.ok(ticks>=3);
});
test('a completed model task with no response never proceeds to gateway start',async()=>{
 const f=fixture({unlocked:true});let time=0;f.options.now=()=>time;f.options.wait=async()=>{time+=10000;f.state.job=false;};
 await assert.rejects(startSavedConfiguration(f.options),/모델 작업은 끝났지만/);assert.equal(f.calls.some(c=>c.method==='Start'),false);
});
test('Colima uses the readiness path even after a successful connectivity probe',async()=>{
 const f=fixture({unlocked:true});const original=f.options.call;
 f.options.call=async(method,...args)=>method==='ModelPrerequisites'?{supported:true,runtime_installed:true,connected:true,os:'darwin',container_runtime:'docker',container_context:'colima',memory_known:true,model_ready:false,running_model:''}:original(method,...args);
 await startSavedConfiguration(f.options);
 assert.deepEqual(f.calls.find(c=>c.method==='ModelActionForModel').args,['prepare-start',model]);
 assert.equal(f.state.running,true);
});
test('other Docker contexts retain the normal startup path',async()=>{
 const f=fixture({unlocked:true});const original=f.options.call;
 f.options.call=async(method,...args)=>method==='ModelPrerequisites'?{supported:true,runtime_installed:true,connected:true,os:'darwin',container_runtime:'docker',container_context:'desktop-linux',memory_known:true,model_ready:false,running_model:''}:original(method,...args);
 await startSavedConfiguration(f.options);
 assert.deepEqual(f.calls.find(c=>c.method==='ModelActionForModel').args,['start',model]);
});
