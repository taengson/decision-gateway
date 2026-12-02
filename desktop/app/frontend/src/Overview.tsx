import {useEffect,useRef,useState} from 'react';
import {Call} from '@wailsio/runtime';
import {PasswordInput,type VaultState} from './VaultPanel';
import type {Config} from './configTypes';
import {startSavedConfiguration,StartupCancelled,type StartupStep,type StepState,type StartupView} from './startupFlow';
import './overview.css';
const call=<T,>(method:string,...args:unknown[]):Promise<T>=>Call.ByName(`main.Service.${method}`,...args);
type Props={active:boolean;savedConfig:Config|null;dirty:boolean;busy:boolean;status:(StartupView&{started_at?:string})|null;availability:{reachable:boolean;models:string[]}|null;modelStatus:{busy:boolean;failed:boolean;summary?:string}|null;onBusy:(value:boolean)=>void;onVault:(unlocked:boolean)=>void;onSnapshot:(config:Config)=>void;onRefresh:()=>Promise<void>;onNavigate:(tab:string)=>void;confirm:(message:string)=>Promise<boolean>};
const titles:Record<StartupStep,string>={settings:'저장된 설정',vault:'API 키 보관함',model:'의사결정 모델',gateway:'게이트웨이'};
const steps:StartupStep[]=['settings','vault','model','gateway'];
const labels:Record<StepState['state'],string>={idle:'대기',running:'진행 중',waiting:'입력 대기',ready:'정상',skipped:'해당 없음',error:'확인 필요'};
export function Overview({active,savedConfig,dirty,busy,status,availability,modelStatus,onBusy,onVault,onSnapshot,onRefresh,onNavigate,confirm}:Props){
 const [running,setRunning]=useState(false),[action,setAction]=useState<'start'|'restart'|'stop'|null>(null),[progress,setProgress]=useState<Partial<Record<StartupStep,StepState>>>({}),[result,setResult]=useState(''),[error,setError]=useState('');
 const [vault,setVault]=useState<VaultState|null>(null),[prompt,setPrompt]=useState(false),[password,setPassword]=useState(''),[passwordError,setPasswordError]=useState(''),[unlocking,setUnlocking]=useState(false),[now,setNow]=useState(Date.now());
 const pendingUnlock=useRef<{resolve:()=>void;reject:(error:Error)=>void}|null>(null);
 const controller=useRef<AbortController|null>(null),alive=useRef(true),started=useRef(false);
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;controller.current?.abort();pendingUnlock.current?.reject(new StartupCancelled('시작 흐름을 종료했습니다.'));pendingUnlock.current=null;};},[]);
 useEffect(()=>{
  if(!active&&!running)return;let disposed=false;
  const refresh=async()=>{try{const value=await call<VaultState>('VaultState');if(!disposed){setVault(value);onVault(value.unlocked);}}catch{if(!disposed)setVault(null);}};
  void refresh();const id=setInterval(()=>{setNow(Date.now());void refresh();},1500);
  return()=>{disposed=true;clearInterval(id);};
 },[active,running]);
 const cancelPassword=()=>{if(unlocking)return;setPassword('');setPasswordError('');setPrompt(false);pendingUnlock.current?.reject(new StartupCancelled('보관함 해제를 취소했습니다. Gateway를 새로 시작하지 않았습니다.'));pendingUnlock.current=null;};
 const unlock=async()=>{
  if(unlocking||!password)return;setUnlocking(true);setPasswordError('');
  try{await call('UnlockVault',password);const value=await call<VaultState>('VaultState');if(!value.unlocked)throw new Error('잠금 해제를 확인하지 못했습니다.');setVault(value);onVault(true);setPrompt(false);pendingUnlock.current?.resolve();pendingUnlock.current=null;}
  catch(e){setPasswordError(String(e).replace(/^RuntimeError:\s*/,''));try{setVault(await call<VaultState>('VaultState'));}catch{/* Keep unlock failure visible. */}}
  finally{setPassword('');setUnlocking(false);setNow(Date.now());}
 };
 const start=async(restart=false)=>{
  if(busy||started.current)return;started.current=true;setAction(restart?'restart':'start');setRunning(true);onBusy(true);setResult('');setError('');setProgress(Object.fromEntries(steps.map(s=>[s,{state:'idle',message:'대기 중'}])));
  const abort=new AbortController();controller.current=abort;
  try{
   await startSavedConfiguration({call,restart,signal:abort.signal,progress:(step,value)=>{if(alive.current)setProgress(p=>({...p,[step]:value}));},snapshot:onSnapshot,confirm,
    unlock:()=>new Promise<void>((resolve,reject)=>{setPassword('');setPasswordError('');pendingUnlock.current={resolve,reject};setPrompt(true);})});
   if(alive.current)setResult(restart?'저장된 설정으로 게이트웨이를 재시작했습니다.':'저장된 설정의 동작 확인을 완료했습니다.');
  }catch(e){if(alive.current){if(e instanceof StartupCancelled)setResult(e.message);else setError(String(e).replace(/^(RuntimeError|Error):\s*/,''));}}
  finally{started.current=false;controller.current=null;if(alive.current){try{await onRefresh();}finally{if(alive.current){setRunning(false);setAction(null);onBusy(false);}}}}
 };
 const stop=async()=>{
  if(busy||started.current)return;started.current=true;setAction('stop');onBusy(true);setResult('');setError('');
  try{if(!await confirm('게이트웨이를 중지하면 진행 중인 중계가 중단됩니다. 의사결정 모델은 계속 실행됩니다. 중지하시겠습니까?'))return;await call('Stop',true);if(alive.current)setResult('게이트웨이를 중지했습니다. 의사결정 모델은 그대로 유지됩니다.');}
  catch(e){if(alive.current)setError(String(e).replace(/^(RuntimeError|Error):\s*/,''));}
  finally{started.current=false;if(alive.current){try{await onRefresh();}finally{if(alive.current){setAction(null);onBusy(false);}}}}
 };
 const model=savedConfig?.decision?.model||'vllm-sr/Vela-2.0-0.8B';
 const modelEnabled=!!savedConfig?.decision?.enabled;
 const modelReady=!!availability?.reachable&&availability.models.includes(model);
 const needsVault=!!savedConfig?.mappings.some(m=>m.active!==false&&m.api_key_vault_ref);
 const live:Record<StartupStep,StepState>={
  settings:!savedConfig?{state:'idle',message:'서비스 설정을 저장하세요.'}:{state:'ready',message:`서비스 ${savedConfig.mappings.length}개 · ${savedConfig.listen||'127.0.0.1:4040'}`},
  vault:!needsVault?{state:'skipped',message:'보관함 키를 사용하는 활성 서비스 없음'}:vault?.unlocked?{state:'ready',message:'잠금 해제됨'}:vault?{state:'waiting',message:vault.exists?(status?.state==='running'?'잠김 · 실행 중인 키는 유지됨':'시작할 때 비밀번호 입력 필요'):'보관함을 만들고 서비스 키를 등록하세요.'}:{state:'idle',message:'상태 확인 중'},
  model:!modelEnabled?{state:'skipped',message:'저장 설정에서 서비스 찾기 사용 안 함'}:modelReady?{state:'ready',message:`${model.split('/').at(-1)} 응답 중`}:modelStatus?.busy?{state:'running',message:'모델 작업 진행 중'}:{state:'idle',message:`${model.split('/').at(-1)} 응답 없음`},
  gateway:status?.state==='running'?{state:status.pending_apply?'waiting':'ready',message:status.pending_apply?'실행 중 · 저장 설정 적용 대기':'수신 중'}:['starting','checking','stopping'].includes(status?.state||'')?{state:'running',message:'시작·중지 작업 진행 중'}:{state:['start_failed','exited','recovery_failed'].includes(status?.state||'')?'error':'idle',message:status?'수신 중지':'상태 확인 중'}
 };
 const wait=Math.max(0,Math.ceil((Date.parse(vault?.retry_at||'')-now)/1000)||0);
 return <>
  <section className="overview-launch" hidden={!active}>
   <div className="page-heading"><div><h2>게이트웨이 개요</h2><p>저장된 설정으로 모델과 게이트웨이를 함께 준비합니다.</p></div><button type="button" className="text-button" onClick={()=>onNavigate('settings')}>설정 관리 →</button></div>
   <div className="overview-start"><div><h3>{action==='restart'?'저장 설정으로 재시작하는 중':action==='start'?'저장 설정으로 시작하는 중':action==='stop'?'게이트웨이 중지 중':'게이트웨이 실행'}</h3><p>{running?'각 단계의 동작을 확인하고 있습니다.':status?.state==='running'?'재시작은 저장된 설정을 적용합니다. 중지는 게이트웨이만 중지하며 모델은 유지합니다.':'필요한 보관함 해제와 모델 준비를 거쳐 Gateway를 시작합니다.'}</p></div><div className="overview-actions"><button className="overview-start-button" disabled={busy||!savedConfig?.mappings.length} onClick={()=>void start()}>{action==='start'?'시작 중…':'저장 설정으로 시작'}</button><button className="button-secondary" disabled={busy||status?.state!=='running'||!savedConfig?.mappings.length} onClick={()=>void start(true)}>{action==='restart'?'재시작 중…':'재시작'}</button><button className="button-secondary" disabled={busy||status?.state!=='running'} onClick={()=>void stop()}>{action==='stop'?'중지 중…':'중지'}</button></div></div>
   {dirty&&<p className="overview-draft-note">미저장 편집 내용은 포함되지 않습니다. 반영하려면 서비스 설정에서 먼저 저장하세요.</p>}
   <div className="overview-steps" aria-label="동작 상태">{steps.map((step,index)=>{
    const state=running?(progress[step]||{state:'idle',message:'대기 중'}):live[step];
    return <div className={`overview-step ${state.state}`} key={step}><span className="overview-step-number" aria-hidden="true">{index+1}</span><div className="overview-step-content"><strong>{titles[step]}</strong><p>{state.message}</p></div><span className="overview-step-state">{labels[state.state]}</span></div>;
   })}</div>
   {result&&<p className="overview-run-result" role="status">{result}</p>}{error&&<div className="overview-run-error" role="alert"><strong>요청한 작업을 완료하지 못했습니다.</strong><p>{error}</p></div>}
   <div className="overview-management"><button className="text-button" onClick={()=>onNavigate('models')}>모델 관리 →</button><button className="text-button" onClick={()=>onNavigate('vault')}>보관함 관리 →</button><button className="text-button" onClick={()=>onNavigate('requests')}>요청 모니터링 →</button></div>
  </section>
  {prompt&&<div className="dialog-backdrop"><div className="confirm-dialog overview-unlock" role="dialog" aria-modal="true" aria-labelledby="overview-unlock-title" onKeyDown={e=>{if(e.key==='Escape'){e.preventDefault();cancelPassword();}}}><h3 id="overview-unlock-title">보관함 잠금 해제</h3><p>저장된 서비스의 API 키를 사용하려면 비밀번호가 필요합니다. 해제하면 시작을 자동으로 이어갑니다.</p><form onSubmit={e=>{e.preventDefault();void unlock();}}><PasswordInput label="보관함 비밀번호" value={password} onChange={e=>setPassword(e.target.value)} autoFocus autoComplete="current-password" required maxLength={1024} disabled={unlocking||wait>0}/>{passwordError&&<p role="alert" className="error">{passwordError}</p>}{wait>0&&<p role="status">{wait}초 후 다시 입력할 수 있습니다.</p>}<div className="dialog-actions"><button type="button" className="button-secondary" disabled={unlocking} onClick={cancelPassword}>취소</button><button type="submit" disabled={unlocking||wait>0||!password}>{unlocking?'해제 중…':'해제하고 계속'}</button></div></form></div></div>}
 </>;
}
