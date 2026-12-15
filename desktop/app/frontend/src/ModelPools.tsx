import React from 'react';
import type {Config, ModelPool} from './configTypes';
import {mappingAccessURL} from './mappingPresentation';

export function ModelPools({config, savedConfig, running, pendingApply, disabled, errors, onChange}:{config:Config; savedConfig:Config|null; running:boolean; pendingApply:boolean; disabled:boolean; errors:string[]; onChange:(pools:ModelPool[])=>void}) {
  const pools = config.model_pools ?? [];
  const poolEdited = JSON.stringify(config.model_pools??[])!==JSON.stringify(savedConfig?.model_pools??[]);
  const options = config.mappings.filter(m=>m.type==='api' && m.active!==false).flatMap(m=>(m.model_aliases??[]).map(a=>({service:m.prefix,alias:a.alias})));
  const update = (i:number, pool:ModelPool) => onChange(pools.map((p,j)=>i===j?pool:p));
  return <section id="model-pools" tabIndex={-1} className="mapping-detail model-pools"><div className="mapping-detail-heading"><div><h3>로컬 LLM 모델 공통 주소</h3><p>여러 로컬 LLM 서비스의 모델을 하나의 주소에서 선택합니다.</p></div><span className="model-pool-count">{pools.length}개</span></div><div className="model-pools-body">
    <div className="model-pool-intro"><strong>모델 선택 방법</strong><p>활성 로컬 LLM 서비스의 별칭을 직접 선택하거나 auto를 사용합니다. auto는 첫 번째 후보를 선택합니다.</p><p>서버 상태 확인과 장애 시 자동 전환은 지원하지 않습니다.</p></div>
    {(poolEdited || pendingApply || !running)&&<div className="model-pool-notice" role="status"><strong>{poolEdited?'공통 주소가 아직 저장되지 않았습니다':pendingApply?'저장된 설정이 아직 적용되지 않았습니다':'Gateway가 실행 중이 아닙니다'}</strong><p>{poolEdited?'아래의 검사 후 적용 및 시작을 눌러야 클라이언트에서 모델을 불러올 수 있습니다.':pendingApply?'검사 후 적용 및 시작을 눌러 실행 중인 Gateway를 갱신하세요.':'Gateway를 시작한 뒤 클라이언트에서 연결하세요.'}</p></div>}
    {errors.map(error=><p className="mapping-field-error" role="alert" key={error}>{error}</p>)}
    <fieldset disabled={disabled} className="model-pool-fields">{pools.length===0&&<div className="model-pool-empty"><strong>등록된 공통 주소가 없습니다</strong><p>로컬 LLM 서비스에 모델 별칭을 등록한 뒤 공통 주소에 추가하세요.</p></div>}{pools.map((pool,i)=><div className="model-pool-card" key={i}><div className="model-pool-card-heading"><div><span>공통 주소 {i+1}</span><h4>{pool.prefix||'새 공통 주소'}</h4></div><button type="button" className="button-danger" onClick={()=>onChange(pools.filter((_,j)=>j!==i))}>삭제</button></div>
      <label>공통 공개 경로<input value={pool.prefix} placeholder="/models" onChange={e=>update(i,{...pool,prefix:e.target.value})}/></label>
      <div className="model-pool-address"><span>클라이언트 서버 URL · 저장 및 적용 후 사용</span><code>{mappingAccessURL(config,{type:'api',prefix:pool.prefix||'/models',target_url:''})}</code><span>모델 목록: {pool.prefix||'/models'}/v1/models · 모델 이름: auto 또는 아래 별칭</span></div><div className="model-pool-candidates-heading"><strong>연결할 로컬 LLM 모델</strong><span>첫 후보가 auto의 대상입니다</span></div>{pool.candidates.length===0&&<p className="model-pool-empty">연결된 모델이 없습니다. 후보를 추가해 주세요.</p>}
      {pool.candidates.map((candidate,j)=>{const value=JSON.stringify(candidate);const valid=options.some(o=>JSON.stringify(o)===value);return <div className="model-pool-candidate" key={j}>
        <span className="model-pool-order">{j+1}</span><label><span className="model-pool-candidate-title">{j===0?'자동 선택 모델':`후보 모델 ${j+1}`} {j===0&&<span className="model-pool-auto">auto</span>}</span><select value={value} onChange={e=>update(i,{...pool,candidates:pool.candidates.map((c,k)=>k===j?JSON.parse(e.target.value):c)})}>
          {!valid&&<option value={value}>선택 필요 또는 삭제된 별칭: {candidate.service} {candidate.alias}</option>}
          {options.map(o=><option key={JSON.stringify(o)} value={JSON.stringify(o)}>{o.service} · {o.alias}</option>)}
        </select></label>
        <button type="button" className="button-secondary" disabled={j===0} onClick={()=>{const next=[...pool.candidates];[next[j-1],next[j]]=[next[j],next[j-1]];update(i,{...pool,candidates:next});}}>↑ 순서 변경</button>
        <button type="button" className="button-secondary" onClick={()=>update(i,{...pool,candidates:pool.candidates.filter((_,k)=>k!==j)})}>삭제</button>
      </div>})}
      <button type="button" className="button-secondary" onClick={()=>update(i,{...pool,candidates:[...pool.candidates,options.find(o=>!pool.candidates.some(c=>c.alias===o.alias))??{service:'',alias:''}]})}>후보 추가</button>
    </div>)}<button type="button" className="button-secondary" onClick={()=>onChange([...pools,{prefix:'',candidates:[]}])}>공통 주소 추가</button></fieldset></div>
  </section>;
}
