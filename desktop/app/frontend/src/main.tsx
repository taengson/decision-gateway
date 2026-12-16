import {modelStartAction} from './startupFlow';
import React, { useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Call } from '@wailsio/runtime';
import './style.css';
import { VaultPanel } from './VaultPanel';
import { VaultKeys } from './VaultKeys';
import { InitialApiKey } from './InitialApiKey';
import {MappingCheck} from './MappingCheck';
import {MappingWorkspace} from './MappingWorkspace';
import {ModelPools} from './ModelPools';
import {MappingConnection} from './MappingConnection';
import {mappingLabel,mappingSummary,mappingAccessURL,createMapping} from './mappingPresentation';
import {WebMappingOptions} from './WebMappingOptions';
import {Overview} from './Overview';
import { RequestMonitoring } from './RequestMonitoring';
import {NetworkAddressPanel,RouteSettings} from './NetworkSettings';
import type { Mapping, Config, PoolAssignment } from './configTypes';

type Event = {time:string; request_id:string; server_id:string; status:number; duration_ns:number};
type ServiceInfo = {prefix:string; type:string; target_url:string; active:boolean};
type DecisionTestResult = {prefix:string; service_id:string; no_match:boolean; confidence?:number; duration_ms:number; request_path:string};
type ColimaInfo = {status:string; cpus:number; memory:number; disk:number; host_memory:number};
type ModelAvailability = {reachable:boolean; models:string[]};
type ModelStatus = {action:string; message:string; busy:boolean; started_at?:string; failed:boolean; summary?:string; activity_at?:string; cache_changed_at?:string; cache_bytes:number};
type PlatformInfo = {os:string; supported:boolean; container_runtime:string; runtime_source:string; command_found:boolean; connected:boolean; container_context?:string; memory_bytes:number; memory_known:boolean; guidance?:string; error?:string};
type Prerequisites = {os:string; supported:boolean; runtime_installed:boolean; container_runtime:string; container_context?:string; connected:boolean; memory_known:boolean; guidance?:string; model_ready:boolean; running_model:string};
type ViewState = {state:string; recovery_error:boolean; started_at?:string; saved_version:string; running_version:string; running_decision?:{enabled:boolean;model:string;timeout_seconds?:number}; pending_apply:boolean; recoverable:boolean; services?:ServiceInfo[]; Recent:Event[]|null; Total:number; Errors4:number; Errors5:number; Dropped:number; DurationTotal:number};
const call = <T,>(method:string, ...args:unknown[]):Promise<T> => Call.ByName(`main.Service.${method}`, ...args);
const names:Record<string,string> = {needs_config:'설정 필요',stopped:'중지',checking:'검사 중',starting:'시작 중',running:'수신 준비',stopping:'종료 중',start_failed:'시작 실패',exited:'비정상 종료',recovery_failed:'복구 실패'};
const typeName = (t?:string) => t === 'api' ? 'API' : '웹';
const defaultModel = 'vllm-sr/Vela-2.0-0.8B';
const modelCatalog = [
  {id:defaultModel,name:'Vela-2.0-0.8B',label:'Vela-2.0-0.8B · 기본',weights:'약 1.5 GB (BF16) / 3.0 GB (FP32)',memory:6,docs:'vela-2/vela-2-0-8b/',note:'기본 서비스 찾기 모델입니다. CPU에서 요청마다 수초가 걸릴 수 있습니다.'},
  {id:'vllm-sr/Decision-2.0-Kai-0.6B',name:'Decision-2.0-Kai-0.6B',label:'Kai-0.6B · Decision 2.0',weights:'약 1.2 GB (BF16) / 2.4 GB (FP32)',memory:4,docs:'decision-2/kai-0-6b/',note:'실제 서비스 찾기와 간이 테스트에 사용합니다.'},
];
const fresh:Config = {listen:'127.0.0.1:4040',mappings:[]};
const normalize = (c:Config):Config => ({...c,mappings:c.mappings ?? [],...(c.private ? {private:{...c.private,client_cidrs:c.private.client_cidrs ?? []}} : {})});


type MappingIssue = {index:number;prefix:string;field:string;message:string};
class MappingValidationError extends Error {}

type FeedbackTarget = 'model' | 'colima' | 'decision';
type Feedback = {error?:string; notice?:string};
function ActionFeedback({feedback,title}:{feedback?:Feedback;title:string}) {
  const region=useRef<HTMLDivElement>(null);
  useEffect(()=>{
    if(!feedback?.error)return;
    region.current?.scrollIntoView({behavior:'smooth',block:'nearest'});
    region.current?.focus({preventScroll:true});
  },[feedback?.error]);
  if(!feedback?.error && !feedback?.notice)return null;
  return <div ref={region} tabIndex={-1} className={`action-feedback ${feedback.error ? 'action-feedback-error' : ''}`} role={feedback.error ? 'alert' : 'status'}>
    <strong>{feedback.error ? `${title} 오류` : title}</strong><p>{feedback.error || feedback.notice}</p>
  </div>;
}

function CriteriaKeywords({value,onChange}:{value:string;onChange:(value:string)=>void}) {
  const [draft,setDraft] = useState('');
  const keywords = value.split('\n').map(item=>item.trim()).filter(Boolean);
  const add = () => {
    const additions = draft.split(/[,，]/).map(item=>item.trim()).filter(Boolean);
    if (additions.length) onChange([...new Set([...keywords,...additions])].join('\n'));
    setDraft('');
  };
  return <div className="criteria-field"><span className="criteria-label">선택 기준 키워드</span><div className="keyword-input" onClick={e=>{if(e.target===e.currentTarget)e.currentTarget.querySelector('input')?.focus();}}>
    {keywords.map((keyword,index)=><span className="keyword-chip" key={`${index}-${keyword}`}><span>{keyword}</span><button type="button" aria-label={`${keyword} 삭제`} onMouseDown={e=>e.preventDefault()} onClick={()=>onChange(keywords.filter((_,i)=>i!==index).join('\n'))}>×</button></span>)}
    <input aria-label="선택 기준 키워드 추가" value={draft} placeholder={keywords.length ? '키워드 추가' : '예: 음성, 화자분리, 전사'} onChange={e=>setDraft(e.target.value)} onBlur={add} onKeyDown={e=>{if(e.nativeEvent.isComposing)return; if(e.key==='Enter' || e.key===','){e.preventDefault();add();} else if(e.key==='Backspace' && !draft && keywords.length){e.preventDefault();onChange(keywords.slice(0,-1).join('\n'));}}}/>
  </div><p className="field-help">키워드 입력 후 Enter 또는 쉼표로 추가합니다. 기존 문장도 그대로 사용할 수 있습니다.</p></div>;
}

function App() {
  const [config,setConfig] = useState<Config>(fresh), [saved,setSaved] = useState('');
  const [savedConfig,setSavedConfig] = useState<Config|null>(null);
  const [mappingIssues,setMappingIssues]=useState<MappingIssue[]>([]);
  const [status,setStatus] = useState<ViewState|null>(null), [busy,setBusy] = useState(false), [error,setError] = useState(''), [notice,setNotice] = useState('');
  const [poolAssignmentState,setPoolAssignmentState] = useState<{assignments:PoolAssignment[];error?:string;updatedAt?:number}|null>(null), [resettingPool,setResettingPool] = useState('');
  const [tab,setTab] = useState('overview');
  const [vaultSelected,setVaultSelected] = useState('');
  const [vaultUnlocked,setVaultUnlocked] = useState(false);
  const [vaultRevision,setVaultRevision] = useState(0);
  const [selectedMapping,setSelectedMapping] = useState(0);
  const mappingKeys=useRef<number[]>([]), nextMappingKey=useRef(0);
  while(mappingKeys.current.length<config.mappings.length)mappingKeys.current.push(++nextMappingKey.current);
  const loadConfig=(value:Config)=>{const firstWeb=value.mappings.findIndex(mapping=>mapping.type==='web');setSelectedMapping(firstWeb>=0?firstWeb:0);mappingKeys.current=value.mappings.map(()=>++nextMappingKey.current);setConfig(value);};
  const [modelStatus,setModelStatus] = useState<ModelStatus|null>(null);
  const [feedback,setFeedback] = useState<Partial<Record<FeedbackTarget,Feedback>>>({});
  const clearFeedback = (target:FeedbackTarget) => setFeedback(current=>({...current,[target]:{}}));
  const feedbackError = (target:FeedbackTarget,error:string) => setFeedback(current=>({...current,[target]:{error}}));
  const feedbackNotice = (target:FeedbackTarget,notice:string) => setFeedback(current=>({...current,[target]:{notice}}));
  const [checkingModel,setCheckingModel] = useState(false);
  const [modelAvailability,setModelAvailability] = useState<ModelAvailability|null>(null);
  const [selectedModel,setSelectedModel] = useState(defaultModel);
  const modelInfo = modelCatalog.find(model=>model.id===selectedModel)!;
  const modelName = modelInfo.name;
  const [decisionMethod,setDecisionMethod] = useState('POST'), [decisionPath,setDecisionPath] = useState(''), [decisionResults,setDecisionResults] = useState<Record<string,DecisionTestResult>>({}), [decisionBusy,setDecisionBusy] = useState(false);
  const decisionResult = decisionResults[selectedModel] ?? null;
  const [colima,setColima] = useState<ColimaInfo|null>(null), [colimaError,setColimaError] = useState('');
  const [colimaCPUs,setColimaCPUs] = useState(''), [colimaMemory,setColimaMemory] = useState('');
  const [platform,setPlatform] = useState<PlatformInfo|null>(null), [platformError,setPlatformError] = useState(''), [platformLoading,setPlatformLoading] = useState(true);
  const refreshPlatform = async () => { setPlatformLoading(true); try {const p=await call<PlatformInfo>('PlatformInfo'); setPlatform(p); setPlatformError(p.error ?? '');} catch(e){setPlatform(null);setPlatformError(String(e));} finally {setPlatformLoading(false);} };
  const refreshColima = async () => { try {const info=await call<ColimaInfo>('ColimaInfo'); setColima(info); setColimaError(''); setColimaCPUs(String(info.cpus)); setColimaMemory(String(info.memory/1073741824));} catch(e){setColima(null);setColimaError(String(e));} };
  const [confirmation,setConfirmation] = useState<{message:string; resolve:(answer:boolean)=>void}|null>(null);
  const modelLabels:Record<string,string>={install:'런타임 패키지 설치',start:'모델 준비 및 실행','prepare-start':'모델 준비 및 실행',status:'상태 확인',stop:'모델 종료',delete:'모델 삭제','configure-colima':'Colima 설정', 'start-colima':'Colima 시작'};
  const fileMatches = [...(modelStatus?.message ?? '').matchAll(/Downloading model files:\s*(\d+)\s+of\s+(\d+)/gi)];
  const lastFiles = fileMatches.at(-1);
  const modelOutput = (modelStatus?.message ?? '').toLowerCase();
  const lastDownload = modelOutput.lastIndexOf('downloading model files:');
  const lastLoading = Math.max(modelOutput.lastIndexOf('loading: loading weights'),modelOutput.lastIndexOf('loading: verifying'),modelOutput.lastIndexOf('warming:'));
  const downloadingFiles = !!lastFiles && Number(lastFiles[1]) < Number(lastFiles[2]) && lastDownload > lastLoading;
  const loadingModel = lastLoading > lastDownload || (!!lastFiles && Number(lastFiles[1]) === Number(lastFiles[2]));
  const cacheAge = modelStatus?.cache_changed_at ? Math.max(0,Math.floor((Date.now()-new Date(modelStatus.cache_changed_at).getTime())/1000)) : null;
  const cacheWait = cacheAge == null ? '' : cacheAge < 60 ? `${cacheAge}초` : `${Math.floor(cacheAge/60)}분 ${cacheAge%60}초`;
  const dirty = JSON.stringify(config) !== saved;
  const refresh = async () => { try { setStatus(await call<ViewState>('ViewState')); } catch { setError('상태를 읽지 못했습니다.'); } };
  useEffect(()=>{
    if(status?.state!=='running'){setPoolAssignmentState(null);return;}
    let alive=true, inFlight=false;
    const load=async()=>{if(inFlight)return;inFlight=true;try{const assignments=await call<PoolAssignment[]>('PoolAssignments','');if(alive)setPoolAssignmentState({assignments:assignments??[],updatedAt:Date.now()});}catch(e){if(alive)setPoolAssignmentState(current=>({assignments:current?.assignments??[],updatedAt:current?.updatedAt,error:String(e).replace(/^RuntimeError:\s*/, '')}));}finally{inFlight=false;}};
    void load();const timer=setInterval(()=>void load(),5000);return()=>{alive=false;clearInterval(timer);};
  },[status?.state]);
  const resetPoolAssignments=async(prefix:string)=>{setResettingPool(prefix);try{await call('ResetPoolAssignments',prefix);const assignments=await call<PoolAssignment[]>('PoolAssignments','');setPoolAssignmentState({assignments:assignments??[],updatedAt:Date.now()});}catch(e){setPoolAssignmentState(current=>({assignments:current?.assignments??[],updatedAt:current?.updatedAt,error:String(e).replace(/^RuntimeError:\s*/, '')}));}finally{setResettingPool('');}};
  useEffect(() => { void refresh(); void call<ViewState>('ViewState').then(s => { if (s.state !== 'needs_config') return call<Config>('Saved').then(value => {const c=normalize(value);loadConfig(c); setSavedConfig(c); setSaved(JSON.stringify(c));if(c.decision){if(modelCatalog.some(model=>model.id===c.decision!.model)){setSelectedModel(c.decision.model);}else if(!c.decision.model || ['vllm-sr/Decision-1.0-Sol-2B','vllm-sr/vela3-lite'].includes(c.decision.model)){setConfig({...c,decision:{...c.decision,model:defaultModel}});setSelectedModel(defaultModel);setNotice('서비스 찾기 모델을 기본 Vela-2.0-0.8B로 변경했습니다. 설정을 저장·적용하고 해당 모델을 실행하세요.');}}}); }).catch(() => setError('저장 설정을 읽지 못했습니다. 설정 파일 및 권한을 확인하세요.')); const id = setInterval(() => void refresh(), 1500); return () => clearInterval(id); }, []);
  useEffect(() => { if(tab !== 'models' && tab !== 'overview') return; const refreshModel=()=>void call<ModelStatus>('ModelStatus').then(setModelStatus).catch(()=>feedbackError('model','모델 작업 상태를 읽지 못했습니다.')); refreshModel(); const id=setInterval(refreshModel,1500); return ()=>clearInterval(id); }, [tab]);
  useEffect(() => {
    if(tab !== 'overview' && tab !== 'models') return;
    let stopped=false, timer:ReturnType<typeof setTimeout>;
    const poll=async()=>{try{const result=await call<ModelAvailability>('ModelAvailability');if(!stopped)setModelAvailability(result);}catch{if(!stopped)setModelAvailability(null);}finally{if(!stopped)timer=setTimeout(poll,5000);}};
    void poll();return ()=>{stopped=true;clearTimeout(timer);};
  }, [tab]);
  useEffect(() => { void refreshPlatform(); }, []);
  useEffect(() => { if((tab==='models' || tab==='overview') && platform?.os==='darwin') void refreshColima(); }, [tab,platform?.os]);
  useEffect(() => { if(tab==='overview') void refreshPlatform(); }, [tab,modelStatus?.action,modelStatus?.busy]);
  useEffect(() => { if(platform?.os!=='darwin') return; if((modelStatus?.action==='configure-colima' || modelStatus?.action==='start-colima' || modelStatus?.action==='status' || modelStatus?.action==='start' || modelStatus?.action==='prepare-start') && !modelStatus.busy) void refreshColima(); }, [modelStatus?.action,modelStatus?.busy,platform?.os]);
  const run = async (fn:()=>Promise<unknown>, success:string, target?:FeedbackTarget) => {
    if(busy)return;setBusy(true);
    if(target)clearFeedback(target);else {setError('');setNotice('');}
    try {await fn();if(target)feedbackNotice(target,success);else setNotice(success);}
    catch(e){if(e instanceof MappingValidationError){setError('');}else if(target)feedbackError(target,String(e));else setError(String(e).replace(/^RuntimeError:\s*/,''));}
    finally {await refresh();setBusy(false);}
  };
  const currentRunning = status && ['running','starting','checking','stopping'].includes(status.state);
  const confirmAction = (message:string) => new Promise<boolean>(resolve => setConfirmation({message,resolve}));
  const answerConfirmation = (answer:boolean) => { confirmation?.resolve(answer); setConfirmation(null); };
  const confirmStop = async () => !currentRunning || await confirmAction('실행 중인 중계가 중단됩니다. 계속하시겠습니까?');
  const openVault = (prefix='') => {setVaultSelected(prefix);setTab('vault');};
  const selectListenIP=(address:string)=>{let port='4040';try{port=new URL(`http://${config.listen||'127.0.0.1:4040'}`).port||'80';}catch{}setConfig({...config,listen:`${address}:${port}`});};
  useEffect(()=>{if(!mappingIssues.length)return;const first=mappingIssues[0];const id=requestAnimationFrame(()=>{const input=document.getElementById(first.field==='model_pools'?'model-pools':`${first.field==='entry_path'?'mapping-entry':first.field==='public_host'?'mapping-host':first.field==='lan_web_port'?'mapping-port':'mapping-target'}-${first.index}`);const advanced=input?.closest('details') as HTMLDetailsElement|null;if(advanced)advanced.open=true;input?.scrollIntoView({behavior:'smooth',block:'center'});input?.focus({preventScroll:true});});return()=>cancelAnimationFrame(id);},[mappingIssues]);
  const validateMappingFields=async()=>{
    const issues=await call<MappingIssue[]>('MappingIssues',config);setMappingIssues(issues);
    if(issues.length){setSelectedMapping(issues[0].index);setTab('settings');throw new MappingValidationError();}
  };
  const selectMapping = (index:number) => {setSelectedMapping(index);requestAnimationFrame(()=>document.querySelector('.mapping-editor-pane')?.scrollIntoView({behavior:'smooth',block:'start'}));};
  const updateMap = (i:number, m:Mapping) => {setMappingIssues(current=>current.filter(issue=>issue.index!==i));setConfig({...config, mappings:config.mappings.map((x,j)=>i===j?m:x)});};
  const addMap = (type:'web'|'api'='web') => { selectMapping(config.mappings.length);setConfig({...config,mappings:[...config.mappings,createMapping(config.mappings,type)]}); };
  const prepareModel = async (model=selectedModel) => {
    const name = model.split('/').at(-1) ?? model;
    if(checkingModel || modelStatus?.busy) return; setCheckingModel(true); clearFeedback('model');
    try {
      const p = await call<Prerequisites>('ModelPrerequisites',model);
      if(!p.supported){feedbackError('model',p.guidance ?? '이 운영체제에서는 모델 관리를 사용할 수 없습니다. 모델 관리에서 OS 정보를 새로고침하세요.');return;}
      if(p.model_ready){feedbackNotice('model',`${name} 모델이 이미 실행 중입니다.`);return;}
      if(p.running_model){feedbackError('model',`다른 모델 ${p.running_model}이 실행 중입니다. 모델 종료 후 다시 시도하세요.`);return;}
      const colimaPending = p.os==='darwin' && p.container_runtime==='docker' && p.container_context==='colima' && !p.connected;
      if(!p.connected && !colimaPending){feedbackError('model',p.guidance || '선택된 컨테이너 런타임에 연결할 수 없습니다. Docker 또는 Podman 상태를 확인하세요.');return;}
      if(p.os==='linux' && p.connected && !p.memory_known){feedbackError('model',p.guidance || '컨테이너 런타임의 사용 가능 메모리를 확인할 수 없어 모델을 준비할 수 없습니다. 런타임 상태를 확인한 뒤 다시 시도하세요.');return;}
      const steps=[!p.runtime_installed ? 'vllm-sr 런타임 설치' : '', !p.connected ? (colimaPending ? 'Colima 시작' : '컨테이너 런타임 확인') : '', '모델 파일을 확인하고 필요하면 다운로드 후 실행'].filter(Boolean);
      if(!p.runtime_installed && !await confirmAction(`다음 작업을 진행합니다:\n${steps.join(' → ')}\n계속하시겠습니까?`)) return;
      await run(async()=>{await call('ModelActionForModel',modelStartAction(p),model);setModelStatus(await call<ModelStatus>('ModelStatus'));},'모델 준비를 시작했습니다.','model');
    } catch(e){feedbackError('model',String(e));} finally {setCheckingModel(false);}
  };
  const runningServices = (status?.services ?? []).map(s=>`${typeName(s.type)} · ${s.prefix}${s.active===false?' (비활성)':''}`);
  const applyState = status ? (status.pending_apply ? '저장했으나 아직 적용 안 됨' : (status.running_version ? '저장 설정이 실행 중과 일치' : '실행되지 않음')) : '상태 확인 중';
  const chooseModel = (model:string) => { setSelectedModel(model); setConfig(current=>current.decision?.enabled ? {...current,decision:{...current.decision,model}} : current); clearFeedback('model');clearFeedback('decision'); };
  const setDiscoveryEnabled = (enabled:boolean) => setConfig(current=>{const next={...current}; if(enabled) next.decision={enabled:true,model:selectedModel,timeout_seconds:current.decision?.timeout_seconds ?? 20}; else delete next.decision; return next;});
  const configuredModel = selectedModel;
  const availableModels = modelAvailability?.models ?? [];
  const configuredReady = !!modelAvailability?.reachable && availableModels.includes(configuredModel);
  const runningDecision = status?.running_decision;
  const runningModelName = runningDecision?.enabled ? (runningDecision.model || defaultModel).split('/').at(-1) : status?.running_version ? '사용 안 함' : '게이트웨이 중지';
  const savedModelName = savedConfig?.decision?.enabled ? (savedConfig.decision.model || defaultModel).split('/').at(-1) : '사용 안 함';
  const modelMismatch = !!runningDecision?.enabled && !!modelAvailability?.reachable && !availableModels.includes(runningDecision.model || defaultModel);
  const modelActionRunning = !!modelStatus?.busy && (modelStatus.action==='start' || modelStatus.action==='prepare-start');
  const decisionLabel = (decision?:Config['decision']) => decision?.enabled ? (decision.model || defaultModel).split('/').at(-1) : '사용 안 함';
  const modelEdited = JSON.stringify(config.decision ?? null) !== JSON.stringify(savedConfig?.decision ?? null);
  const awaitingApply = !!status?.running_version && !!status.pending_apply;
  const applyConfig = async () => { if(await confirmStop()) await run(async()=>{await validateMappingFields();if(currentRunning) await call('Apply',config,true);else await call('Save',config);setSavedConfig(config);setSaved(JSON.stringify(config));},currentRunning ? '설정을 저장하고 적용했습니다.' : '설정을 저장했습니다. 게이트웨이 시작 시 적용됩니다.'); };
  const showDecisionIssue = modelEdited || awaitingApply || modelMismatch || (!!runningDecision?.enabled && modelAvailability !== null && !modelAvailability.reachable);
  const decisionNotice = showDecisionIssue ? <div className="decision-alert" role="status"><div className="decision-alert-icon" aria-hidden="true">!</div><div className="decision-alert-body">{modelEdited ? <><strong>선택한 서비스 찾기 설정이 아직 적용되지 않았습니다</strong><p>{currentRunning ? `현재 서비스 찾기는 ${runningModelName}을 사용합니다.` : '게이트웨이가 중지돼 있습니다.'} {decisionLabel(config.decision)} 설정을 저장하세요.</p></> : awaitingApply ? <><strong>저장한 설정이 아직 적용되지 않았습니다</strong><p>현재 서비스 찾기는 {runningModelName}을 사용합니다. 저장한 설정을 적용하세요.</p></> : modelMismatch ? <><strong>실행 중인 모델이 서비스 찾기 설정과 다릅니다</strong><p>서비스 찾기는 {runningModelName}을 필요로 하지만 {availableModels.map(name=>name.split('/').at(-1)).join(', ') || '다른 모델'}이 응답하고 있습니다. 모델을 종료하고 {runningModelName}을 실행하세요.</p></> : <><strong>서비스 찾기 모델이 응답하지 않습니다</strong><p>{runningModelName}을 실행한 뒤 다시 시도하세요.</p></>}{(modelEdited || awaitingApply) ? <button disabled={busy} onClick={()=>void applyConfig()}>{currentRunning ? '설정 저장하고 적용' : '설정 저장'}</button> : <button disabled={busy} onClick={()=>{setTab('models');setTimeout(()=>document.getElementById('model-controls')?.scrollIntoView({behavior:'smooth',block:'center'}),0);}}>모델 실행 상태 확인</button>}</div></div> : null;

  return <main><header className="app-header"><div className="brand-mark" aria-hidden="true">D<span>·</span></div><div><h1>Decision Gateway</h1><p>게이트웨이 관리 콘솔</p></div><div className="header-status"><span className={status?.state === 'running' ? 'status-dot running' : 'status-dot'}/>{status ? (names[status.state] ?? status.state) : '연결 중'}</div></header>
    <nav aria-label="화면">{[['overview','개요'],['settings','서비스 설정'],['routes','라우트 설정'],['models','모델 관리'],['requests','요청 모니터링'],['vault','API 키 보관함']].map(([id,label])=><button key={id} className={tab===id?'nav-active':''} aria-current={tab===id?'page':undefined} onClick={()=>{if(id==='vault')setVaultSelected('');setTab(id);}}>{label}</button>)}</nav>
    {error && <p role="alert" className="error">오류: {error}</p>}{notice && <p role="status">{notice}</p>}
    {config.private?.access_policy_ref && <div className="decision-alert" role="alert"><div><strong>이전 접속 허용 목록은 현재 적용할 수 없습니다</strong><p>이전 버전의 허용 목록은 보관함에 보존돼 있습니다. 현재 버전에는 목록 적용 기능이 없어 Gateway를 시작할 수 없습니다. 새 접속 기능을 설정하기 전에 기존 설정을 확인하세요.</p><button type="button" className="button-secondary" onClick={()=>{const next={...config,private:undefined,lan_http:true};setConfig(next);setTab('settings');setNotice('사설망 HTTP 설정을 준비했습니다. 허용 목록은 적용되지 않으며, 확인 후 저장해야 합니다.');}}>허용 목록 없이 HTTP 설정 준비</button></div></div>}
    {confirmation && <div className="dialog-backdrop"><div className="confirm-dialog" role="alertdialog" aria-modal="true" aria-labelledby="confirm-message" onKeyDown={e=>{if(e.key==='Escape') answerConfirmation(false);}}><p id="confirm-message">{confirmation.message}</p><div className="dialog-actions"><button className="button-secondary" autoFocus onClick={()=>answerConfirmation(false)}>취소</button><button onClick={()=>answerConfirmation(true)}>계속</button></div></div></div>}
    {tab==='vault' && <section className="vault-page"><div className="page-heading"><div><h2>API 키 보관함</h2><p>보관함을 잠금 해제하고 서비스별 키를 한곳에서 관리합니다.</p></div><span className="edit-status">{vaultUnlocked ? '잠금 해제됨' : '잠김'}</span></div>
      <VaultPanel revision={vaultRevision} disabled={busy} onSessionChange={setVaultUnlocked} onReset={async()=>{const c=normalize(await call<Config>('Saved'));loadConfig(c);setSavedConfig(c);setSaved(JSON.stringify(c));await refresh();}}/>
      <VaultKeys config={savedConfig} unlocked={vaultUnlocked} selectedPrefix={vaultSelected} disabled={busy} onAuthAttempt={()=>setVaultRevision(current=>current+1)} onSettings={()=>setTab('settings')} onSaveKey={async(index,value)=>{
        if(!savedConfig)throw new Error('먼저 서비스 설정을 저장하세요.');
        setBusy(true);try {
        const updated=normalize(await call<Config>('SaveVaultAPIKey',savedConfig,index,value));
        const before=savedConfig.mappings[index], after=updated.mappings[index];
        setSavedConfig(updated);setSaved(JSON.stringify(updated));
        setConfig(current=>({...current,mappings:current.mappings.map(mapping=>mapping.prefix===before.prefix && mapping.target_url===before.target_url ? {...mapping,api_key_vault_ref:after.api_key_vault_ref,api_key_ref:undefined,api_key_file:undefined} : mapping)}));
        await refresh();
        } finally {setBusy(false);}

      }} onDisconnect={async(index)=>{
        if(!savedConfig)throw new Error('저장된 서비스를 찾지 못했습니다.');
        setBusy(true);try {
        const before=savedConfig.mappings[index];
        const next={...savedConfig,mappings:savedConfig.mappings.map((mapping,i)=>i===index ? {...mapping,api_key_vault_ref:undefined,api_key_ref:undefined,api_key_file:undefined} : mapping)};
        await call('Save',next);setSavedConfig(next);setSaved(JSON.stringify(next));
        setConfig(current=>({...current,mappings:current.mappings.map(mapping=>mapping.prefix===before.prefix && mapping.target_url===before.target_url ? {...mapping,api_key_vault_ref:undefined,api_key_ref:undefined,api_key_file:undefined} : mapping)}));
        await refresh();
        } finally {setBusy(false);}

      }}/>
      {status?.running_version && status.pending_apply && <div className="vault-apply"><p>키 연결 변경을 저장했습니다. 실행 중인 Gateway에 반영하려면 저장된 설정을 적용하세요.</p><button disabled={busy || !savedConfig} onClick={async()=>{if(await confirmStop())await run(()=>call('Apply',savedConfig,true),'저장된 키 연결을 적용했습니다.');}}>저장된 연결 적용</button></div>}
    </section>}
    <Overview active={tab==='overview'} savedConfig={savedConfig} dirty={dirty} busy={busy} status={status} availability={modelAvailability} modelStatus={modelStatus} onBusy={setBusy} onVault={setVaultUnlocked} onSnapshot={c=>{const value=normalize(c);setSavedConfig(value);setSaved(JSON.stringify(value));}} onRefresh={async()=>{await refresh();const results=await Promise.allSettled([call<ModelAvailability>('ModelAvailability'),call<ModelStatus>('ModelStatus')]);if(results[0].status==='fulfilled')setModelAvailability(results[0].value);if(results[1].status==='fulfilled')setModelStatus(results[1].value);}} onNavigate={setTab} confirm={confirmAction}/>
    {tab==='settings' && <section className="settings"><div className="page-heading"><div><h2>게이트웨이 설정</h2><p>연결할 서비스와 요청을 전달할 경로를 관리합니다.</p></div><span className="edit-status">{dirty ? '편집 중' : '저장됨'}</span></div>
      <details className="gateway-listener-settings"><summary>공통 수신 설정 <span>{config.listen||'127.0.0.1:4040'} · {config.lan_http?'사설망 접속 허용':'로컬 접속'}</span></summary><div className="settings-block"><div className="block-heading"><div><h3>수신 주소</h3><p>Gateway PC의 실제 IP와 포트를 입력하세요. 예: 192.168.10.10:4040</p></div></div><label>IP 주소 및 포트<input value={config.listen ?? ''} onChange={e=>setConfig({...config,listen:e.target.value})}/></label><NetworkAddressPanel listen={config.listen??'127.0.0.1:4040'} savedListen={savedConfig?.listen} onSelect={selectListenIP}/><label className="check-label"><input type="checkbox" checked={!!config.lan_http} disabled={!!config.private} onChange={e=>setConfig({...config,lan_http:e.target.checked,...(!e.target.checked?{mappings:config.mappings.map(m=>({...m,lan_web_port:undefined,https:undefined}))}:{})})}/> 사설망의 다른 PC에서 HTTP 접속 허용</label>{config.private&&<p>기존 비공개 HTTPS가 설정되어 있어 HTTP 접속과 함께 사용할 수 없습니다.</p>}{config.lan_http&&<><p className="mapping-field-error">접속 허용 목록과 사용자 인증은 아직 없습니다. HTTP 요청·응답과 로그인 정보는 암호화되지 않습니다.</p><p>접속 주소: <strong>http://{config.listen || '서버 IP:포트'}/</strong>. 서비스별 포트도 방화벽에서 허용해야 할 수 있습니다. 필요한 웹 서비스에서 HTTPS 접속을 별도로 켤 수 있습니다.</p><p>전용 포트는 각 웹 서비스의 접속 방식에서 선택합니다. 접속 IP 허용 목록과 사용자 인증은 아직 제공하지 않습니다.</p></>}</div></details>
      <MappingWorkspace renderPools={<ModelPools config={config} savedConfig={savedConfig} running={status?.state==='running'} pendingApply={!!status?.pending_apply} disabled={busy} errors={mappingIssues.filter(issue=>issue.field==='model_pools').map(issue=>issue.message)} assignments={poolAssignmentState} resettingPool={resettingPool} onReset={prefix=>void resetPoolAssignments(prefix)} onChange={pools=>{setMappingIssues(current=>current.filter(issue=>issue.field!=='model_pools'));setConfig({...config,model_pools:pools});}}/>} poolError={mappingIssues.some(issue=>issue.field==='model_pools')} config={config} savedConfig={savedConfig} selected={Math.min(selectedMapping,Math.max(0,config.mappings.length-1))} keys={mappingKeys.current} busy={busy} pendingApply={!!status?.pending_apply} issueIndexes={mappingIssues.filter(issue=>issue.field!=='model_pools').map(issue=>issue.index)} onSelect={selectMapping} onAdd={addMap} renderEditor={(m,i)=><div className="mapping-detail" id={`mapping-card-${i}`} key={mappingKeys.current[i]}>
        <div className="mapping-detail-heading"><div><h3>{mappingLabel(m,i)}</h3><p>{mappingSummary(m)}</p></div><label className="check-label"><input type="checkbox" disabled={busy} checked={m.active!==false} onChange={e=>updateMap(i,{...m,active:e.target.checked})}/> 서비스 사용</label></div>
        <fieldset className="mapping-fields" disabled={busy}>
        <div className="form-grid mapping-basic"><label>서비스 이름 <span className="optional-label">선택</span><input maxLength={80} placeholder={mappingLabel({...m,name:undefined},i)} value={m.name??''} onChange={e=>updateMap(i,{...m,name:e.target.value})}/></label><label>유형<select value={m.type==='api'?'api':'web'} onChange={e=>updateMap(i,{...m,type:e.target.value,...(e.target.value==='api'?{web_root:false,entry_path:undefined,public_host:undefined,lan_web_port:undefined,https:undefined,rewrite_origin:undefined}:{api_key_vault_ref:undefined,api_key_ref:undefined,api_key_file:undefined,model_aliases:undefined})})}><option value="web">웹</option><option value="api">로컬 LLM</option></select></label></div>
        <label>연결할 서버 · 기준 주소<input id={`mapping-target-${i}`} placeholder="https://서비스도메인 또는 http://내부IP:포트" value={m.target_url} aria-invalid={mappingIssues.some(issue=>issue.index===i&&issue.field==='target_url')} onChange={e=>updateMap(i,{...m,target_url:e.target.value})}/>{mappingIssues.filter(issue=>issue.index===i&&issue.field==='target_url').map(issue=><span key={issue.field} className="mapping-field-error" role="alert">{issue.message}</span>)}</label>
        {m.type==='api'&&<><label>공개 경로<input placeholder="/llm/qwen" value={m.prefix} onChange={e=>updateMap(i,{...m,prefix:e.target.value})}/></label><div className="mapping-access"><span>API 클라이언트 접속 주소 <small>저장·적용 후 사용</small></span><code>{mappingAccessURL(config,m)}</code></div><div className="settings-block"><h3>모델 별칭</h3><p className="field-help">클라이언트가 선택할 별칭과 이 서버에서 사용하는 실제 모델명을 연결합니다. 별칭을 등록하면 모델 요청에 등록된 별칭을 사용해야 합니다.</p>{(m.model_aliases??[]).map((item,n)=><div className="form-grid" key={n}><label>별칭<input value={item.alias} placeholder="예: fast" onChange={e=>updateMap(i,{...m,model_aliases:(m.model_aliases??[]).map((a,j)=>j===n?{...a,alias:e.target.value}:a)})}/></label><label>실제 모델명<input value={item.model} placeholder="예: qwen2.5:7b" onChange={e=>updateMap(i,{...m,model_aliases:(m.model_aliases??[]).map((a,j)=>j===n?{...a,model:e.target.value}:a)})}/></label><button type="button" className="button-secondary" onClick={()=>updateMap(i,{...m,model_aliases:(m.model_aliases??[]).filter((_,j)=>j!==n)})}>삭제</button></div>)}<button type="button" className="button-secondary" onClick={()=>updateMap(i,{...m,model_aliases:[...(m.model_aliases??[]),{alias:'',model:''}]})}>별칭 추가</button>{mappingIssues.filter(issue=>issue.index===i&&issue.field==='model_aliases').map(issue=><p className="mapping-field-error" role="alert" key={issue.field}>{issue.message}</p>)}</div></>}
        {m.type === 'api' && (m.api_key_vault_ref ? <div className="service-key-summary"><div><span className="eyebrow">API 키</span><p className="api-key-connected">{savedConfig?.mappings.some(saved=>saved.prefix===m.prefix && saved.api_key_vault_ref===m.api_key_vault_ref) ? '보관함 키 등록됨' : '키 등록됨 · 서비스 설정 저장 필요'}</p></div><button type="button" className="button-secondary" onClick={()=>openVault(m.prefix)}>보관함에서 관리 →</button></div> : <InitialApiKey disabled={busy} onBusy={setBusy} onSessionChange={setVaultUnlocked} onManage={()=>openVault(m.prefix)} onRegistered={ref=>setConfig(current=>({...current,mappings:current.mappings.map((mapping,index)=>index===i ? {...mapping,api_key_vault_ref:ref,api_key_ref:undefined,api_key_file:undefined} : mapping)}))}/>)}

        {m.type === "api" && <details className="mapping-help"><summary>로컬 LLM 경로 안내</summary><p>공개 경로를 제거한 뒤 대상 URL에 이어집니다. 예: {m.prefix || "/qwen"}/v1/models → {(m.target_url || "http://서버:포트").replace(/\/$/, "")}/v1/models. 클라이언트가 /v1을 추가하면 대상 URL의 /v1 중복을 확인하세요.</p></details>}
        {m.type !== 'api' && <MappingConnection config={config} mapping={m} index={i} disabled={busy} onChange={next=>updateMap(i,next)} portErrors={mappingIssues.filter(issue=>issue.index===i&&issue.field==='lan_web_port').map(issue=>issue.message)} hostError={mappingIssues.find(issue=>issue.index===i&&issue.field==='public_host')?.message}/>}
        {m.type !== 'api' && <WebMappingOptions mapping={m} index={i} disabled={busy} gatewayHTTPS={!!config.private} gatewayListen={config.listen??'127.0.0.1:4040'} publicOrigin={config.private?.public_origin} hostError={mappingIssues.find(issue=>issue.index===i&&issue.field==='public_host')?.message} entryError={mappingIssues.find(issue=>issue.index===i&&issue.field==='entry_path')?.message} onChange={next=>updateMap(i,next)} rootOwner={(()=>{const index=config.mappings.findIndex((other,j)=>j!==i&&other.web_root);return index<0?undefined:{prefix:config.mappings[index].prefix||`서비스 ${index+1}`,index};})()} onShowOwner={selectMapping}/>}
        <details className="mapping-setting-section mapping-extra"><summary>추가 설정 <span>{m.prefix||'공개 경로 미입력'}</span></summary><div>
        {m.type!=='api'&&<label>공개 경로<input placeholder="/web/mybee" value={m.prefix} onChange={e=>updateMap(i,{...m,prefix:e.target.value})}/></label>}
        <CriteriaKeywords value={m.criteria??''} onChange={value=>updateMap(i,{...m,criteria:value})}/>
        </div></details>
        <div className="mapping-footer">{m.type==='api'&&<MappingCheck mapping={m} disabled={busy} gatewayHTTPS={!!config.private} onChooseRoot={()=>{}}/>}<button className="button-danger" onClick={()=>{mappingKeys.current.splice(i,1);setMappingIssues([]); setSelectedMapping(Math.max(0,i-1)); setConfig({...config,mappings:config.mappings.filter((_,j)=>i!==j)});}}>매핑 삭제</button></div></fieldset></div>}/>
      <div className="actions settings-actions"><span className="settings-save-state">{dirty ? '저장하지 않은 변경 있음' : '저장된 설정'}</span><button className="button-secondary" disabled={busy} onClick={()=>void run(async()=>{await validateMappingFields();await call('Check',config);},'설정 구조 검사 통과 · API 키는 시작 시 확인합니다')}>설정 검사</button><button className="button-secondary" disabled={busy} onClick={()=>void run(async()=>{await validateMappingFields();await call('Save',config); setSavedConfig(config); setSaved(JSON.stringify(config));},'설정을 저장했습니다. 실제 API 키는 시작·재시작할 때 확인합니다.')}>검사 후 저장</button><button disabled={busy} onClick={async()=>{if(await confirmStop()) await run(async()=>{await validateMappingFields();await call('Apply',config,true); setSavedConfig(config);setSaved(JSON.stringify(config));},'검사 및 적용 완료');}}>검사 후 적용 및 시작</button><button className="button-secondary" disabled={busy} onClick={async()=>{if(await confirmStop() && await confirmAction('이전 설정을 복구하고 시작합니까?')) void run(async()=>{await call('Recover',true); const c=normalize(await call<Config>('Saved'));loadConfig(c);setSavedConfig(c);setSaved(JSON.stringify(c));if(c.decision && modelCatalog.some(model=>model.id===c.decision!.model))setSelectedModel(c.decision.model);},'복구 완료');}}>이전 설정 복구</button></div></section>}
    <RouteSettings active={tab==='routes'} listen={config.listen??''} os={platform?.os}/>
    {tab==='models' && <section className="model-guide"><div className="page-heading"><div><h2>로컬 의사결정 모델</h2><p>Vela 2.0과 Kai 중 서비스 찾기 모델을 선택하고 응답을 테스트합니다.</p></div><span className="edit-status">{modelStatus?.busy ? '진행 중' : modelStatus?.failed ? '작업 실패' : '수동 관리'}</span></div>
      {decisionNotice}
      <div className="model-control-grid">
      <div className="settings-block model-choice" id="model-controls"><h3>모델 선택 및 실행</h3><label>사용할 모델<select value={selectedModel} disabled={!!modelStatus?.busy || decisionBusy || checkingModel} onChange={e=>chooseModel(e.target.value)}>{modelCatalog.map(model=><option key={model.id} value={model.id}>{model.label}</option>)}</select></label><p className="model-runtime-status" role="status"><span className={configuredReady ? 'status-dot running' : 'status-dot'}/>{modelAvailability===null ? '모델 상태 확인 중' : configuredReady ? `${modelName} 실행 중` : modelAvailability.reachable && availableModels.length ? `다른 모델 실행 중: ${availableModels.map(name=>name.split('/').at(-1)).join(', ')}` : '모델이 실행되지 않았습니다'}</p><p className="field-help">모델을 바꿀 때는 실행 중인 모델을 먼저 종료하세요.</p><div className="actions">{[['start','모델 준비 및 실행'],['stop','모델 종료']].map(([action,label])=><button key={action} className={action==='start'?'':'button-secondary'} disabled={checkingModel || (!!modelStatus?.busy && !(action==='stop' && modelStatus.action==='start'))} onClick={async()=>{ if(action==='start'){await prepareModel();return;} if(action==='install' && !await confirmAction('vllm-sr 런타임 패키지의 공식 설치 프로그램을 내려받아 실행합니다. 계속하시겠습니까?')) return; if(action==='stop' && !await confirmAction('vllm-sr 런타임을 종료합니다. 계속하시겠습니까?')) return; if(action==='delete' && !await confirmAction(`${modelName}의 캐시를 삭제합니다. 실행 중인 모델은 먼저 종료해야 합니다. 다시 실행하려면 재다운로드가 필요합니다. 계속하시겠습니까?`)) return; void run(async()=>{if(action==='delete') await call('ModelActionForModel',action,selectedModel); else await call('ModelAction',action);setModelStatus(await call<ModelStatus>('ModelStatus'));},'모델 작업을 시작했습니다.','model');}}>{action==='start' && checkingModel ? '실행 환경 확인 중…' : label}</button>)}</div><ActionFeedback feedback={feedback.model} title={`${modelName} 모델 작업`}/><details className="model-tools"><summary>추가 작업</summary><p>처음 실행할 때 필요한 런타임과 모델을 내려받습니다. {platform?.os==='linux' ? 'Docker 또는 Podman은 직접 준비하세요.' : platform?.os==='darwin' ? 'macOS에서는 Colima의 Docker를 사용합니다.' : ''}</p><div className="actions">{[['install','런타임 설치'],['status','상태 확인'],['delete','모델 삭제']].map(([action,label])=><button key={action} className="button-secondary" disabled={checkingModel || !!modelStatus?.busy} onClick={async()=>{if(action==='install' && !await confirmAction('vllm-sr 런타임 패키지의 공식 설치 프로그램을 내려받아 실행합니다. 계속하시겠습니까?')) return; if(action==='delete' && !await confirmAction(`${modelName}의 캐시를 삭제합니다. 실행 중인 모델은 먼저 종료해야 합니다. 다시 실행하려면 재다운로드가 필요합니다. 계속하시겠습니까?`)) return; void run(async()=>{if(action==='delete') await call('ModelActionForModel',action,selectedModel);else await call('ModelAction',action);setModelStatus(await call<ModelStatus>('ModelStatus'));},'모델 작업을 시작했습니다.','model');}}>{label}</button>)}</div></details>{modelStatus?.action && <div className={`model-progress ${modelStatus.failed ? 'failed' : ''}`} role="status" aria-live="polite"><div className="model-progress-header">{modelStatus.busy ? <span className="model-spinner" aria-hidden="true"/> : <span className="model-progress-icon" aria-hidden="true">{modelStatus.failed ? '!' : '✓'}</span>}<div><strong>{modelLabels[modelStatus.action] ?? '모델 작업'} {modelStatus.busy ? '진행 중' : modelStatus.failed ? '실패' : '완료'}</strong><p>{modelStatus.busy ? ((modelStatus.action==='start' || modelStatus.action==='prepare-start') ? (modelOutput.includes('colima가 준비되지 않아') && !modelOutput.includes('모델 파일이 없으면') ? 'Colima를 시작하고 있습니다.' : downloadingFiles ? `모델 파일 다운로드 중 · ${lastFiles![1]} / ${lastFiles![2]}개` : loadingModel ? '모델 파일을 확인하고 실행하고 있습니다.' : '실행 환경과 모델 준비를 확인하고 있습니다.') : '작업을 진행하고 있습니다.') : modelStatus.failed ? (modelStatus.summary || '아래에서 오류 내용을 확인하세요.') : '아래에서 실행 결과를 확인할 수 있습니다.'}</p></div></div>{modelStatus.busy && (modelStatus.action==='start' || modelStatus.action==='prepare-start') && <div className="model-activity">{downloadingFiles ? <><p><strong>모델 파일 다운로드 중: {lastFiles![1]} / {lastFiles![2]}개</strong> · 파일 개수 기준입니다.</p><p>모델 캐시: {((modelStatus.cache_bytes || 0)/1048576).toFixed(1)} MiB{cacheAge != null ? ` · 크기 변화: ${cacheWait} 전` : ''}</p>{cacheAge != null && cacheAge >= 120 && <p className="model-wait-warning">다운로드 파일의 크기가 한동안 변하지 않았습니다. 네트워크와 실행 내용을 확인하세요.</p>}</> : <p><strong>{loadingModel ? '모델 준비 중: 파일 확인·메모리 로딩 또는 초기 실행' : '런타임과 모델 준비 상태를 확인하고 있습니다'}</strong>{loadingModel && ' · 이 단계에서는 파일 크기가 변하지 않을 수 있습니다.'}</p>}{modelStatus.activity_at && <p>마지막 출력 또는 파일 변화: {new Date(modelStatus.activity_at).toLocaleTimeString()}</p>}</div>}{modelStatus.busy && <p className="progress-note">작업 완료까지의 전체 진행률은 제공되지 않습니다.</p>}</div>}{modelStatus?.message && <details className="model-output" open={modelStatus.busy || modelStatus.failed}><summary>실행 내용</summary><pre><code>{modelStatus.message}</code></pre></details>}</div>
      <div className="settings-block discovery-settings"><h3>서비스 찾기</h3><label className="check-label"><input type="checkbox" checked={!!config.decision?.enabled} onChange={e=>setDiscoveryEnabled(e.target.checked)}/> 등록되지 않은 웹 접속에 선택한 모델 사용</label>{config.decision?.enabled && <><p>선택한 모델: <strong>{modelName}</strong></p><details className="model-tools"><summary>고급 설정</summary><label>응답 제한 시간 (초)<input type="number" min="1" max="120" value={config.decision.timeout_seconds ?? 20} onChange={e=>setConfig({...config,decision:{...config.decision!,timeout_seconds:Number(e.target.value)}})}/></label><p>자동으로 구분하기 어려운 주소는 <code>/__gateway/find</code>에서 찾을 수 있습니다.</p></details><button disabled={busy || (!dirty && !status?.pending_apply)} onClick={()=>void applyConfig()}>설정 저장 및 적용</button></>}</div>
      </div>
      <details className="settings-block decision-test collapsible-panel" open><summary>서비스 선택 간이 테스트</summary><p>현재 편집 중인 서비스 기준으로 시험합니다. 실제 중계에는 적용되지 않습니다.</p><label>요청 주소 또는 경로<input placeholder="http://127.0.0.1:4040/qwen 또는 /qwen" value={decisionPath} onChange={e=>setDecisionPath(e.target.value)}/></label><details className="decision-options"><summary>요청 방식 설정 · 기본 POST</summary><label>요청 메서드<select value={decisionMethod} onChange={e=>setDecisionMethod(e.target.value)}><option>GET</option><option>POST</option><option>PUT</option><option>PATCH</option><option>DELETE</option></select></label></details><p>주소에서 경로만 추출해 모델에 전달합니다. 호스트·포트·쿼리·인증 정보는 전달하지 않습니다. 각 활성 서비스의 선택 기준이 필요합니다.</p><div className="actions"><button disabled={decisionBusy} onClick={async()=>{setDecisionBusy(true);setDecisionResults(current=>{const next={...current};delete next[selectedModel];return next;});clearFeedback('decision');try{const result=await call<DecisionTestResult>('DecisionTest',selectedModel,decisionMethod,decisionPath,config.mappings.map(m=>({prefix:m.prefix,criteria:m.criteria ?? '',active:m.active})));setDecisionResults(current=>({...current,[selectedModel]:result}));}catch(e){feedbackError('decision',String(e));}finally{setDecisionBusy(false);}}}>{decisionBusy?'모델 판단 중…':'판단 테스트'}</button><button className="button-secondary" onClick={()=>setTab('settings')}>서비스 기준 편집</button></div><ActionFeedback feedback={feedback.decision} title="서비스 선택 간이 테스트"/>{decisionBusy && <div className="model-progress" role="status"><div className="model-progress-header"><span className="model-spinner" aria-hidden="true"/><strong>로컬 모델에 판단을 요청하고 있습니다</strong></div><p>CPU 환경에서는 최대 2분까지 기다립니다.</p></div>}{decisionResult && <div className="decision-result" role="status"><strong>{modelName} · {decisionResult.no_match?'일치하는 서비스 없음':`선택된 서비스: ${decisionResult.prefix}`}</strong>{!decisionResult.no_match && <p>서비스 ID: <code>{decisionResult.service_id}</code></p>}<p>판단에 사용한 경로: <code>{decisionResult.request_path}</code></p><p>판단 시간 {decisionResult.duration_ms} ms{decisionResult.confidence != null ? ` · 모델 신뢰도 ${(decisionResult.confidence*100).toFixed(1)}%` : ''}</p><p>테스트 결과이며 실제 중계 경로는 변경되지 않습니다.</p></div>}</details>
      {Object.keys(decisionResults).length>0 && <div className="settings-block"><h3>모델별 최근 간이 테스트</h3><p>현재 앱 세션의 모델별 마지막 결과입니다. 같은 입력과 서비스 기준으로 시험해야 비교할 수 있습니다. 실제 중계와 보안 검사에는 적용되지 않습니다.</p><div className="table-wrap"><table><thead><tr><th>모델</th><th>입력 경로</th><th>선택 결과</th><th>판단 시간</th></tr></thead><tbody>{modelCatalog.filter(model=>decisionResults[model.id]).map(model=>{const result=decisionResults[model.id];return <tr key={model.id}><td>{model.name}</td><td>{result.request_path}</td><td>{result.no_match?'일치 없음':result.prefix}</td><td>{result.duration_ms} ms</td></tr>;})}</tbody></table></div></div>}
      {platform?.os==='darwin' && <details className="settings-block colima-panel collapsible-panel"><summary>Colima 설정</summary><div className="block-heading"><p>기본 프로필의 CPU와 메모리를 관리합니다.</p><button className="button-secondary" disabled={busy || !!modelStatus?.busy} onClick={()=>void refreshColima()}>새로고침</button></div><ActionFeedback feedback={feedback.colima} title="Colima 설정"/>{colima ? <><div className="colima-facts"><span>상태 <strong>{colima.status==='Running'?'실행 중':colima.status==='Stopped'?'중지':colima.status}</strong></span><span>CPU <strong>{colima.cpus}개</strong></span><span>메모리 <strong>{(colima.memory/1073741824).toFixed(1)} GiB</strong></span><span>디스크 <strong>{(colima.disk/1073741824).toFixed(0)} GiB</strong></span></div>{colima.status !== 'Running' && <div className="colima-start"><p>Colima가 중지되어 모델을 실행할 수 없습니다. 기존 CPU·메모리 설정으로 먼저 시작하세요.</p><button disabled={busy || !!modelStatus?.busy} onClick={()=>void run(async()=>{await call('ModelAction','start-colima');setModelStatus(await call<ModelStatus>('ModelStatus'));},'Colima 시작을 요청했습니다.','colima')}>Colima 시작</button></div>}<p>{modelName} 앱 권장 할당: 메모리 {modelInfo.memory} GiB 정도{colima.host_memory ? ` · Mac 전체 ${(colima.host_memory/1073741824).toFixed(0)} GiB` : ''}. 디스크는 현재 값만 표시합니다.</p><div className="form-grid"><label>변경할 CPU 개수<input type="number" min="1" max="128" step="1" value={colimaCPUs} onChange={e=>setColimaCPUs(e.target.value)}/></label><label>변경할 메모리 (GiB)<input type="number" min="1" max="1024" step="1" value={colimaMemory} onChange={e=>setColimaMemory(e.target.value)}/></label></div><button disabled={busy || !!modelStatus?.busy || !colimaCPUs || !colimaMemory} onClick={async()=>{const cpu=Number(colimaCPUs), memory=Number(colimaMemory);if(!Number.isInteger(cpu)||cpu<1||cpu>128||!Number.isInteger(memory)||memory<1||memory>1024){feedbackError('colima','CPU와 메모리는 1 이상의 정수로 입력하세요.');return;} if(colima.host_memory && memory*1073741824>=colima.host_memory){feedbackError('colima','Mac 전체 메모리보다 작은 값을 입력하세요.');return;} if(cpu===colima.cpus && memory*1073741824===colima.memory){feedbackNotice('colima','현재 설정과 같습니다.');return;} if(!await confirmAction(`기본 Colima 프로필에 CPU ${cpu}개, 메모리 ${memory} GiB를 적용합니다. 재시작 시 실행 중인 Colima 컨테이너가 중지됩니다. 계속하시겠습니까?`))return;void run(async()=>{await call('ConfigureColima',cpu,memory);setModelStatus(await call<ModelStatus>('ModelStatus'));},'Colima 설정 적용을 시작했습니다.','colima');}}>설정 적용</button></> : <p role="status">{colimaError || '설정을 확인 중입니다.'}</p>}</details>}
      {platform?.supported && platform.os!=='darwin' && <details className="settings-block runtime-panel collapsible-panel" open><summary>컨테이너 런타임</summary><div className="block-heading"><p>모델 실행에 사용할 컨테이너 런타임 상태입니다. 이 앱은 Docker나 Podman을 설치·시작하지 않으며 연결 실패 시 다른 런타임으로 자동 전환하지 않습니다.</p><button className="button-secondary" disabled={platformLoading} onClick={()=>void refreshPlatform()}>새로고침</button></div>{!platform.command_found ? <p role="alert">{platform.guidance || '컨테이너 런타임을 찾지 못했습니다. Docker 또는 Podman을 설치한 뒤 새로고침하세요.'}</p> : <><div className="colima-facts"><span>선택 런타임 <strong>{platform.container_runtime}</strong></span><span>선택 근거 <strong>{platform.runtime_source==='environment'?'CONTAINER_RUNTIME 지정':'자동 감지'}</strong></span><span>연결 <strong>{platform.connected?'됨':'안 됨'}</strong></span><span>컨테이너 메모리 <strong>{platform.memory_known ? `${(platform.memory_bytes/1073741824).toFixed(1)} GiB` : '확인 불가'}</strong></span></div>{platform.guidance && <p>{platform.guidance}</p>}{platform.container_runtime==='podman' && !platform.connected && <p>rootless Podman을 사용한다면 사용자 서비스와 소켓 권한을 확인하세요. 확인된 값만 컨테이너 사용 가능 메모리로 표시하며 컴퓨터 전체 메모리로 표시하지 않습니다.</p>}<p>두 런타임이 모두 설치되어 있으면 Docker가 우선 선택되고, <code>CONTAINER_RUNTIME</code>을 지정하면 그 런타임만 사용합니다. 선택을 바꾸려면 앱을 시작하기 전 실행 환경의 값을 설정하세요. 메모리를 확인할 수 없는 상태에서는 모델 준비와 실행이 안내와 함께 중단되지만 상태 확인과 종료는 사용할 수 있습니다.</p></>}</details>}
      {(!platform || platformLoading || !platform.supported) && <div className="settings-block"><div className="block-heading"><div><h3>실행 환경</h3><p>모델 관리는 앱이 실행 중인 운영체제 기준으로 동작합니다.</p></div><button className="button-secondary" disabled={platformLoading} onClick={()=>void refreshPlatform()}>다시 시도</button></div>{platformLoading ? <p role="status">OS 정보를 확인하는 중입니다…</p> : <p role="alert">{platform?.os==='windows'?'Windows의 모델 자동 관리는 아직 지원하지 않습니다. 기본 웹·로컬 LLM 중계는 사용할 수 있습니다.':'OS 정보를 확인할 수 없습니다. macOS로 가정하지 않으며, 확인이 완료된 뒤 모델을 준비·실행할 수 있습니다.'}{platformError ? ` (${platformError})` : ''}</p>}</div>}
      <details className="model-reference"><summary>모델 정보 및 수동 실행 안내</summary><h3>모델 정보</h3><div className="model-facts"><div><span>모델</span><strong>{modelName}</strong></div><div><span>크기</span><strong>{modelInfo.weights}</strong></div><div><span>실행 장치</span><strong>이 앱에서는 CPU 실행</strong></div><div><span>형식</span><strong>Choice · Noul · Score</strong></div></div>
      <h3>CPU에서 실행하기</h3><ol className="model-steps"><li>공식 <a href="https://vllm-sr.ai/docs/model-runtime/get-started/quickstart/" target="_blank" rel="noreferrer">vLLM Semantic Router Quickstart</a>의 요구사항을 확인합니다. Python 3.10 이상, Docker 또는 Podman, 메모리 12 GiB, 여유 디스크 약 9 GB가 필요하다고 안내되어 있습니다.</li><li>터미널에서 아래 설치 스크립트를 실행합니다. 공식 개발 채널 설치 프로그램을 사용합니다.</li><li>터미널에서 아래 실행 스크립트를 시작합니다. 최초 실행 때 이미지와 모델 파일을 내려받습니다.</li></ol>{platform?.supported ? <><p>저장소의 최상위 폴더에서 실행하세요. 아래 명령은 앱과 동일하게 <code>CONTAINER_RUNTIME</code> 규칙을 따릅니다.</p><pre><code>./scripts/{platform.os==='linux'?'linux':'macos'}/model.sh install</code></pre><pre><code>./scripts/{platform.os==='linux'?'linux':'macos'}/model.sh start {selectedModel}</code></pre></> : <p role="status">{platformLoading ? 'OS 정보를 확인하는 중이어서 수동 실행 경로는 잠시 후 표시됩니다.' : 'OS 정보를 확인할 수 없어 수동 실행 경로를 표시하지 않습니다. 위의 다시 시도로 확인하세요.'}</p>}
{platform?.os==='darwin' && <p>macOS 컨테이너는 GPU를 전달하지 않으므로 CPU로 실행됩니다. CPU 실행은 가능하지만 속도는 컴퓨터 사양과 요청 크기에 따라 달라집니다. 공식 문서는 CPU 정밀도를 FP32로 안내합니다.</p>}
      <h3>실행 확인 및 종료</h3><p>실행 터미널에 준비 완료 메시지가 나오는지 확인합니다. 런타임 상태 확인과 종료는 별도 터미널에서 실행합니다.</p>{platform?.supported ? <><pre><code>./scripts/{platform.os==='linux'?'linux':'macos'}/model.sh status</code></pre><pre><code>./scripts/{platform.os==='linux'?'linux':'macos'}/model.sh stop</code></pre></> : <p role="status">OS 정보를 확인할 수 없어 수동 실행 경로를 표시하지 않습니다.</p>}
      <div className="model-next"><strong>다음 연결 단계</strong><p>선택한 모델을 실행하고 서비스 찾기 설정을 저장·적용하면 최초 접속 판단에 사용됩니다. 보안 검사는 아직 연결되지 않았습니다.</p></div>
      <p className="field-help">모델·런타임 지원 내용은 변경될 수 있습니다. 설치 전 <a href={`https://vllm-sr.ai/docs/model-runtime/supported-models/${modelInfo.docs}`} target="_blank" rel="noreferrer">공식 모델 실행 문서</a>에서 최신 요구사항과 명령을 확인하세요.</p></details></section>}
    <RequestMonitoring active={tab==='requests'}/>

  </main>;
}
createRoot(document.getElementById('root')!).render(<App/>);
