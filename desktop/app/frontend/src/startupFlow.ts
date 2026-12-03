import type {Config} from './configTypes';
export type StartupStep='settings'|'vault'|'model'|'gateway';
export type StepState={state:'idle'|'running'|'waiting'|'ready'|'skipped'|'error';message:string};
export type StartupView={state:string;pending_apply:boolean;saved_version?:string};
type ModelState={busy:boolean;failed:boolean;summary?:string};
type Availability={reachable:boolean;models:string[]};
export type Prerequisites={os:string;supported:boolean;runtime_installed:boolean;connected:boolean;container_runtime:string;container_context?:string;memory_known:boolean;model_ready:boolean;running_model:string;guidance?:string};
type RPC=<T>(method:string,...args:unknown[])=>Promise<T>;
// On the Colima path, recheck connectivity at execution time even if a probe
// just succeeded. The script reuses the VM and does not reinstall the runtime.
export function modelStartAction(p:Prerequisites):'start'|'prepare-start'{
 return p.os==='darwin'&&p.container_runtime==='docker'&&p.container_context==='colima'?'prepare-start':p.runtime_installed&&p.connected?'start':'prepare-start';
}
export class StartupCancelled extends Error{}
export type StartupOptions={call:RPC;progress:(step:StartupStep,value:StepState)=>void;unlock:()=>Promise<void>;confirm:(message:string)=>Promise<boolean>;snapshot?:(config:Config)=>void;signal?:AbortSignal;wait?:()=>Promise<void>;now?:()=>number;restart?:boolean};
const active=(view:StartupView)=>view.state==='running';
export async function startSavedConfiguration(options:StartupOptions):Promise<Config>{
 const {call,progress,unlock,confirm,signal}=options;
 const now=options.now??Date.now;
 const wait=options.wait??(()=>new Promise<void>((resolve,reject)=>{
  const abort=()=>{clearTimeout(timer);reject(new StartupCancelled('시작 흐름이 취소되었습니다.'));};
  const timer=setTimeout(()=>{signal?.removeEventListener('abort',abort);resolve();},1500);
  signal?.addEventListener('abort',abort,{once:true});
 }));
 const check=()=>{if(signal?.aborted)throw new StartupCancelled('시작 흐름이 취소되었습니다.');};
 let step:StartupStep='settings';
 const update=(next:StartupStep,state:StepState['state'],message:string)=>{step=next;progress(next,{state,message});};
 try{
  check();update('settings','running','저장된 설정 확인 중');
  const config=await call<Config>('Saved');
  if(!config.mappings?.length)throw new Error('먼저 서비스 설정을 등록하고 저장하세요.');
  await call('Check',config);check();options.snapshot?.(config);
  update('settings','ready',`저장된 서비스 ${config.mappings.length}개 확인`);
  const initial=await call<StartupView>('ViewState');
  const restart=active(initial)&&(initial.pending_apply||!!options.restart);
  let restartConfirmed=false;
  if(restart){restartConfirmed=await confirm('저장된 설정으로 Gateway를 재시작합니다. 중계가 잠시 중단됩니다. 계속하시겠습니까?');if(!restartConfirmed)throw new StartupCancelled('재시작을 취소했습니다.');}
  const needsVault=(!active(initial)||restart)&&config.mappings.some(m=>m.active!==false&&!!m.api_key_vault_ref);
  if(needsVault){
   update('vault','running','API 키 보관함 상태 확인 중');
   const vault=await call<{exists:boolean;unlocked:boolean}>('VaultState');
   if(!vault.exists)throw new Error('저장된 서비스에 API 키가 필요하지만 보관함이 없습니다. API 키 보관함에서 키를 다시 등록하세요.');
   if(!vault.unlocked){update('vault','waiting','비밀번호 입력 대기');await unlock();check();}
   const verified=await call<{unlocked:boolean}>('VaultState');
   if(!verified.unlocked)throw new Error('보관함이 잠겨 있어 시작할 수 없습니다.');
   update('vault','ready','잠금 해제됨');
  }else update('vault','skipped',active(initial)&&!restart?'실행 중인 Gateway의 키 사용 유지':'보관함 키를 사용하는 활성 서비스 없음');
  const unchanged=async()=>{check();if(JSON.stringify(await call<Config>('Saved'))!==JSON.stringify(config))throw new Error('진행 중 저장된 설정이 변경되었습니다. 저장 설정으로 시작을 다시 실행하세요.');};
  await unchanged();
  if(config.decision?.enabled){
   const model=config.decision.model||'vllm-sr/Vela-2.0-0.8B';
   update('model','running',`${model.split('/').at(-1)} 동작 확인 중`);
   let availability=await call<Availability>('ModelAvailability');
   const ready=()=>availability.reachable&&availability.models.includes(model);
   const waitModel=async()=>{
    const deadline=now()+2*60*60*1000+60000;
    let responseDeadline:number|undefined;
    while(true){
     check();const status=await call<ModelState>('ModelStatus');
     if(status.failed&&!status.busy)throw new Error(status.summary||'모델 준비에 실패했습니다. 모델 관리에서 실행 내용을 확인하세요.');
     availability=await call<Availability>('ModelAvailability');
     if(!status.busy&&ready())return;
     if(!status.busy&&!ready()){responseDeadline??=now()+30000;if(now()>responseDeadline)throw new Error('모델 작업은 끝났지만 저장된 모델의 응답을 확인하지 못했습니다. 모델 관리에서 확인하세요.');}else responseDeadline=undefined;
     if(now()>deadline)throw new Error('모델 준비 대기 시간이 초과되었습니다. 모델 관리에서 상태를 확인하세요.');
     await wait();
    }
   };
   if(!ready()){
    const status=await call<ModelState>('ModelStatus');
    if(status.busy){update('model','running','진행 중인 모델 작업 완료 대기');await waitModel();}
    else{
     if(availability.reachable&&availability.models.length)throw new Error('다른 모델이 실행 중입니다. 모델 관리에서 종료하거나 저장된 모델 설정을 확인하세요.');
     const p=await call<Prerequisites>('ModelPrerequisites',model);check();
     if(!p.model_ready){
      if(!p.supported)throw new Error(p.guidance||'이 환경에서는 모델을 시작할 수 없습니다.');
      if(p.running_model)throw new Error(`다른 모델 ${p.running_model}이 실행 중입니다. 모델 관리에서 확인하세요.`);
      const colima=p.os==='darwin'&&p.container_runtime==='docker'&&p.container_context==='colima'&&!p.connected;
      if(!p.connected&&!colima)throw new Error(p.guidance||'컨테이너 런타임을 먼저 시작하세요.');
      if(p.os==='linux'&&p.connected&&!p.memory_known)throw new Error(p.guidance||'런타임 메모리를 확인할 수 없습니다.');
      if(!p.runtime_installed&&!await confirm('의사결정 모델 실행에 필요한 vllm-sr 런타임을 설치한 뒤 모델을 준비합니다. 계속하시겠습니까?'))throw new StartupCancelled('모델 설치를 취소했습니다.');
      check();update('model','running',colima?'Colima 시작 및 모델 준비 중':'모델 준비 및 실행 중');
      await call('ModelActionForModel',modelStartAction(p),model);
     }
     await waitModel();
    }
   }
   update('model','ready',`${model.split('/').at(-1)} 응답 확인`);
  }else update('model','skipped','저장 설정에서 서비스 찾기 사용 안 함');
  await unchanged();update('gateway','running','Gateway 동작 확인 중');
  let view=await call<StartupView>('ViewState');
  if(view.state==='starting'||view.state==='checking'||view.state==='stopping')throw new Error('Gateway의 다른 시작·중지 작업이 진행 중입니다. 완료 후 다시 시도하세요.');
  if(active(view)&&(view.pending_apply||options.restart)){if(!restartConfirmed&&!await confirm('저장된 설정을 적용하려면 Gateway 재시작이 필요합니다. 계속하시겠습니까?'))throw new StartupCancelled('재시작을 취소했습니다.');await call('Apply',config,true);}
  else if(!active(view))await call('Start');
  const deadline=now()+30000;
  while(true){
   check();view=await call<StartupView>('ViewState');
   if(active(view)&&!view.pending_apply)break;
   if(['start_failed','exited','recovery_failed'].includes(view.state))throw new Error('Gateway가 시작되지 않았습니다. 서비스 설정과 요청 모니터링을 확인하세요.');
   if(now()>deadline)throw new Error('Gateway 수신 준비를 확인하지 못했습니다. 설정과 실행 상태를 확인하세요.');
   await wait();
  }
  if(config.decision?.enabled){const a=await call<Availability>('ModelAvailability');if(!a.reachable||!a.models.includes(config.decision.model||'vllm-sr/Vela-2.0-0.8B')){step='model';throw new Error('Gateway 시작 후 모델 응답이 끊겼습니다. 모델 관리에서 확인하세요.');}}
  update('gateway','ready','저장된 설정으로 수신 준비 완료');
  return config;
 }catch(error){
  if(!(error instanceof StartupCancelled))progress(step,{state:'error',message:error instanceof Error?error.message:String(error)});
  throw error;
 }
}
