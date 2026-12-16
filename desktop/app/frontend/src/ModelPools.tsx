import React, {useState} from 'react';
import {Call} from '@wailsio/runtime';
import type {Config, ModelPool, PoolAssignment} from './configTypes';
import {mappingAccessURL} from './mappingPresentation';

type CandidateLoad={service:string;alias:string;available:boolean;status:string;running:number;waiting:number};
type LoadCheck={value:CandidateLoad;checkedAt:number};
type AssignmentState={assignments:PoolAssignment[];error?:string;updatedAt?:number};
const formatExpiry=(value?:string)=>value?new Date(value).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit',second:'2-digit'}):'요청 처리 중';

export function ModelPools({config, savedConfig, running, pendingApply, disabled, errors, assignments, resettingPool, onReset, onChange}:{config:Config; savedConfig:Config|null; running:boolean; pendingApply:boolean; disabled:boolean; errors:string[]; assignments:AssignmentState|null; resettingPool:string; onReset:(prefix:string)=>void; onChange:(pools:ModelPool[])=>void}) {
  const [checks,setChecks]=useState<Record<string,LoadCheck>>({});
  const [checking,setChecking]=useState('');
  const [checkError,setCheckError]=useState<Record<string,string>>({});
  const pools = config.model_pools ?? [];
  const poolEdited = JSON.stringify(config.model_pools??[])!==JSON.stringify(savedConfig?.model_pools??[]);
  const options = config.mappings.filter(m=>m.type==='api' && m.active!==false).flatMap(m=>(m.model_aliases??[]).map(a=>({service:m.prefix,alias:a.alias})));
  const update = (i:number, pool:ModelPool) => onChange(pools.map((p,j)=>i===j?pool:p));
  const candidateKey=(candidate:{service:string;alias:string})=>JSON.stringify({candidate,mapping:config.mappings.find(m=>m.prefix===candidate.service)});
  const check=async(pool:ModelPool,i:number,candidate:{service:string;alias:string})=>{
    const key=candidateKey(candidate);
    setCheckError(prev=>({...prev,[key]:''}));
    if(!running){setCheckError(prev=>({...prev,[key]:'Gateway를 시작한 뒤 조회할 수 있습니다.'}));return;}
    const mapping=config.mappings.find(m=>m.prefix===candidate.service);
    const savedMapping=savedConfig?.mappings.find(m=>m.prefix===candidate.service);
    if(pendingApply||!savedMapping||JSON.stringify(mapping)!==JSON.stringify(savedMapping)){
      setCheckError(prev=>({...prev,[key]:'서비스 변경을 저장하고 Gateway에 적용한 뒤 조회할 수 있습니다.'}));return;
    }
    setChecking(key);
    try {
      const value=await Call.ByName('main.Service.CandidateLoad',candidate.service,candidate.alias) as CandidateLoad;
      const next={...checks,[key]:{value,checkedAt:Date.now()}};
      setChecks(next);
      const results=pool.candidates.map(c=>next[candidateKey(c)]?.value);
      if(results.length>0&&results.every(v=>v?.available&&v.status==='unsupported')&&window.confirm('모든 후보가 상태 조회를 지원하지 않습니다. 순환 배정으로 변경하시겠습니까? 변경 후 저장하고 적용해야 합니다.')) update(i,{...pool,selection_method:'round_robin'});
    } catch(e){setCheckError(prev=>({...prev,[key]:String(e).replace(/^RuntimeError:\s*/, '')}));} finally {setChecking('');}
  };
  return <section id="model-pools" tabIndex={-1} className="mapping-detail model-pools"><div className="mapping-detail-heading"><div><h3>로컬 LLM 모델 공통 주소</h3><p>여러 로컬 LLM 서비스의 모델을 하나의 주소에서 선택합니다.</p></div><span className="model-pool-count">{pools.length}개</span></div><div className="model-pools-body">
    <div className="model-pool-intro"><strong>모델 선택 방법</strong><p>auto 요청은 접속 IP별로 모델을 배정하고, 사용 중에는 같은 모델을 유지합니다. 후보의 연결 상태를 확인하고 사용 가능한 모델에 배정합니다. 상태 배정은 후보 상태를 확인하므로 요청이 느려질 수 있습니다.</p></div>
    {(poolEdited || pendingApply || !running)&&<div className="model-pool-notice" role="status"><strong>{poolEdited?'공통 주소가 아직 저장되지 않았습니다':pendingApply?'저장된 설정이 아직 적용되지 않았습니다':'Gateway가 실행 중이 아닙니다'}</strong><p>{poolEdited?'아래의 검사 후 적용 및 시작을 눌러야 클라이언트에서 모델을 불러올 수 있습니다.':pendingApply?'검사 후 적용 및 시작을 눌러 실행 중인 Gateway를 갱신하세요.':'Gateway를 시작한 뒤 클라이언트에서 연결하세요.'}</p></div>}
    {errors.map(error=><p className="mapping-field-error" role="alert" key={error}>{error}</p>)}
    <fieldset disabled={disabled||!!checking} className="model-pool-fields">{pools.length===0&&<div className="model-pool-empty"><strong>등록된 공통 주소가 없습니다</strong><p>로컬 LLM 서비스에 모델 별칭을 등록한 뒤 공통 주소에 추가하세요.</p></div>}{pools.map((pool,i)=><div className="model-pool-card" key={i}><div className="model-pool-card-heading"><div><span>공통 주소 {i+1}</span><h4>{pool.prefix||'새 공통 주소'}</h4></div><button type="button" className="button-danger" onClick={()=>onChange(pools.filter((_,j)=>j!==i))}>삭제</button></div>
      <div className="model-pool-settings-row"><div className="model-pool-setting-field model-pool-prefix-field"><label htmlFor={`pool-prefix-${i}`}>공통 공개 경로</label><input id={`pool-prefix-${i}`} value={pool.prefix} placeholder="/models" onChange={e=>update(i,{...pool,prefix:e.target.value})}/></div><div className="model-pool-setting-field model-pool-affinity"><label htmlFor={`pool-affinity-${i}`}>IP 유지</label><select id={`pool-affinity-${i}`} aria-label={`공통 주소 ${i+1} IP 모델 유지 시간`} value={pool.affinity_minutes??10} onChange={e=>update(i,{...pool,affinity_minutes:Number(e.target.value)})}>{[1,2,3,4,...Array.from({length:11},(_,n)=>(n+1)*5)].map(n=><option value={n} key={n}>{n}분</option>)}</select></div><div className="model-pool-setting-field model-pool-selection"><label htmlFor={`pool-selection-${i}`}>연결 서비스 선택 방법</label><select id={`pool-selection-${i}`} aria-label={`공통 주소 ${i+1} 연결 서비스 선택 방법`} value={pool.selection_method??'health_check'} onChange={e=>update(i,{...pool,selection_method:e.target.value as ModelPool['selection_method']})}><option value="round_robin">순환 배정</option><option value="health_check">상태 배정</option></select></div></div><div className="model-pool-address"><span>클라이언트 서버 URL · 저장 및 적용 후 사용</span><code>{mappingAccessURL(config,{type:'api',prefix:pool.prefix||'/models',target_url:''})}</code><span>모델 목록: {pool.prefix||'/models'}/v1/models · 모델 이름: auto 또는 아래 별칭</span></div><div className="model-pool-candidates-heading"><strong>연결할 로컬 LLM 모델</strong><span>{pool.selection_method==='round_robin'?'사용 가능한 후보를 순서대로 순환 배정합니다':'처리·대기 요청이 적은 모델을 우선합니다'}</span></div>{pool.candidates.length===0&&<p className="model-pool-empty">연결된 모델이 없습니다. 후보를 추가해 주세요.</p>}
      {pool.candidates.map((candidate,j)=>{const value=JSON.stringify(candidate);const valid=options.some(o=>JSON.stringify(o)===value);const key=candidateKey(candidate);const checkResult=checks[key];const load=checkResult?.value;const error=checkError[key];const stateMode=(pool.selection_method??'health_check')!=='round_robin';return <React.Fragment key={value}><div className={`model-pool-candidate${stateMode?' has-status-check':''}`}>

        <span className="model-pool-order">{j+1}</span><select aria-label={`공통 주소 ${i+1} 후보 모델 ${j+1}`} value={value} onChange={e=>update(i,{...pool,candidates:pool.candidates.map((c,k)=>k===j?JSON.parse(e.target.value):c)})}>
          {!valid&&<option value={value}>선택 필요 또는 삭제된 별칭: {candidate.service} {candidate.alias}</option>}
          {options.map(o=><option key={JSON.stringify(o)} value={JSON.stringify(o)}>{o.service} · {o.alias}</option>)}
        </select><span className="model-pool-default"/>
        <button type="button" className="button-secondary" aria-label={`후보 모델 ${j+1} 위로 이동`} title="위로 이동" disabled={j===0} onClick={()=>{const next=[...pool.candidates];[next[j-1],next[j]]=[next[j],next[j-1]];update(i,{...pool,candidates:next});}}>↑</button>
        <button type="button" className="button-secondary" aria-label={`후보 모델 ${j+1} 아래로 이동`} title="아래로 이동" disabled={j===pool.candidates.length-1} onClick={()=>{const next=[...pool.candidates];[next[j],next[j+1]]=[next[j+1],next[j]];update(i,{...pool,candidates:next});}}>↓</button>
        {stateMode&&<button type="button" className="button-secondary model-pool-test-button" aria-label={`후보 모델 ${j+1} 상태 조회`} title="모델 상태 조회" disabled={!valid} onClick={()=>void check(pool,i,candidate)}>{checking===key?'…':'✓'}</button>}
        <button type="button" className="button-secondary" aria-label={`후보 모델 ${j+1} 삭제`} title="모델 삭제" onClick={()=>update(i,{...pool,candidates:pool.candidates.filter((_,k)=>k!==j)})}>×</button>
      </div>{stateMode&&(load||error)&&<div className="model-pool-load-result" role="status">{error?error:load&&<>{load.status==='ok'?`처리 ${load.running} · 대기 ${load.waiting}`:load.status==='unsupported'?'상태 조회 미지원':load.status==='unavailable'?'연결 확인 실패':`상태 조회 실패 (${load.status})`} · {new Date(checkResult!.checkedAt).toLocaleTimeString()}</>}</div>}</React.Fragment>})}
      <button type="button" className="button-secondary" onClick={()=>update(i,{...pool,candidates:[...pool.candidates,options.find(o=>!pool.candidates.some(c=>c.alias===o.alias))??{service:'',alias:''}]})}>후보 추가</button>
      <div className="model-pool-assignment"><div className="model-pool-assignment-heading"><div><strong>현재 IP 배정</strong><span>{assignments?.updatedAt?`조회 ${new Date(assignments.updatedAt).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit',second:'2-digit'})}`:'실행 중인 설정 기준'}</span></div><button type="button" className="button-secondary" disabled={!running||disabled||!!poolEdited||pendingApply||!!resettingPool} onClick={()=>onReset(pool.prefix)}>{resettingPool===pool.prefix?'초기화 중':'배정 초기화'}</button></div>
        {!running?<p>Gateway를 실행하면 배정 현황을 확인할 수 있습니다.</p>:pendingApply?<p>저장된 설정이 아직 적용되지 않아 현재 배정을 이 설정과 연결할 수 없습니다. 적용 후 확인하세요.</p>:poolEdited?<p>저장하지 않은 공통 주소 변경이 있습니다. 저장 및 적용 후 실행 중인 배정을 확인할 수 있습니다.</p>:assignments?.error?<p className="model-pool-assignment-error" role="alert">배정 현황을 갱신하지 못했습니다. {assignments.error}{assignments.updatedAt&&<span> 마지막 조회 {new Date(assignments.updatedAt).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit',second:'2-digit'})}</span>}</p>:!assignments?<p>IP 배정 현황을 불러오는 중입니다.</p>:assignments.assignments.filter(a=>a.pool===pool.prefix).length===0?<p>현재 배정된 IP가 없습니다.</p>:<div className="model-pool-assignment-list"><div className="model-pool-assignment-row model-pool-assignment-labels"><span>클라이언트 IP</span><span>배정 모델</span><span>상태 · 만료</span></div>{assignments.assignments.filter(a=>a.pool===pool.prefix).map(a=><div className="model-pool-assignment-row" key={`${a.pool}-${a.client_ip}`}><code>{a.client_ip}</code><span>{a.service} · {a.alias}{a.fallback&&<small> · 상태 조회 불가로 순환 배정</small>}</span><span>{a.reset_pending?'요청 종료 후 초기화':a.active_requests>0?`요청 ${a.active_requests}건 진행 중`:formatExpiry(a.expires_at)}</span></div>)}</div>}
      </div>
    </div>)}<button type="button" className="button-secondary" onClick={()=>onChange([...pools,{prefix:'',candidates:[]}])}>공통 주소 추가</button></fieldset></div>
  </section>;
}
