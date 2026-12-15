import {useEffect,useState,type ReactNode} from 'react';
import type {Config,Mapping} from './configTypes';
import {mappingLabel,mappingSummary} from './mappingPresentation';
import './mapping-workspace.css';

type Props={config:Config;savedConfig:Config|null;selected:number;keys:number[];busy:boolean;pendingApply:boolean;issueIndexes:number[];onSelect:(index:number)=>void;onAdd:(kind:'web'|'api')=>void;renderEditor:(mapping:Mapping,index:number)=>ReactNode;renderPools:ReactNode;poolError:boolean};
export function MappingWorkspace({config,savedConfig,selected,keys,busy,pendingApply,issueIndexes,onSelect,onAdd,renderEditor,renderPools,poolError}:Props){
 const [showPools,setShowPools]=useState(false);
 useEffect(()=>{if(poolError){setShowPools(true);setGroups(g=>({...g,api:true}));}},[poolError]);
 const [groups,setGroups]=useState({web:true,api:true});
 const kind=config.mappings[selected]?.type==='api'?'api':'web';
 useEffect(()=>{setGroups(g=>({...g,[kind]:true}));},[selected,kind]);
 return <div className="mapping-workspace">
  <div className="mapping-workspace-heading"><div><h3>서비스 매핑 <span className="count">{config.mappings.length}</span></h3><p>왼쪽에서 서비스를 선택해 설정합니다. 편집한 내용은 서비스를 바꿔도 유지됩니다.</p></div><span className="mapping-workspace-state">{pendingApply?'저장 설정 적용 대기':'서비스별 접속 설정'}</span></div>
  <div className="mapping-workspace-columns">
   <aside className="mapping-sidebar" aria-label="서비스 목록">
    {(['web','api'] as const).map(type=>{
     const items=config.mappings.map((m,index)=>({m,index})).filter(({m})=>(m.type==='api'?'api':'web')===type);
     return <div className="mapping-group" key={type}>
      <div className="mapping-group-heading"><button type="button" className="mapping-group-toggle" aria-expanded={groups[type]} aria-controls={`mapping-list-${type}`} onClick={()=>setGroups(g=>({...g,[type]:!g[type]}))}><span aria-hidden="true">{groups[type]?'▾':'▸'}</span> {type==='web'?'웹 서비스':'로컬 LLM 서비스'} <span>{items.length}</span></button><button type="button" className="mapping-group-add" disabled={busy} aria-label={type==='web'?'웹 서비스 추가':'로컬 LLM 서비스 추가'} onClick={()=>{setShowPools(false);onAdd(type);}}>＋ 추가</button></div>
      <div id={`mapping-list-${type}`} hidden={!groups[type]} className="mapping-service-list">
       {type==='api'&&<button type="button" className={`mapping-service-item model-pool-nav${showPools?' selected':''}`} aria-pressed={showPools} onClick={()=>setShowPools(true)}><span className="mapping-service-name">모델 공통 주소 <span className="model-pool-count">{config.model_pools?.length??0}</span></span><span className="mapping-service-summary">로컬 LLM 모델 연결</span>{poolError&&<span className="mapping-service-change invalid">설정 확인 필요</span>}</button>}
       {items.map(({m,index})=>{
        const saved=savedConfig?.mappings.find(item=>item.prefix===m.prefix);
        const edited=!saved||JSON.stringify(saved)!==JSON.stringify(m);
        return <button type="button" className={`mapping-service-item${!showPools&&index===selected?' selected':''}`} key={keys[index]} aria-pressed={!showPools&&index===selected} onClick={()=>{setShowPools(false);onSelect(index);}}>
         <span className="mapping-service-name">{mappingLabel(m,index)}<span className={`mapping-service-dot${m.active===false?' disabled':''}`} aria-label={m.active===false?'사용 안 함':'사용'}/></span>
         <span className="mapping-service-path">{m.prefix||'공개 경로 미입력'}</span>
         <span className="mapping-service-summary">{mappingSummary(m)}</span>
         {(edited||issueIndexes.includes(index))&&<span className={`mapping-service-change${issueIndexes.includes(index)?' invalid':''}`}>{issueIndexes.includes(index)?'설정 확인 필요':'저장 전 변경'}</span>}
        </button>;
       })}

       {!items.length&&<p className="mapping-group-empty">{type==='web'?'웹 서비스':'로컬 LLM 서비스'}가 없습니다.</p>}
      </div>
     </div>;
    })}
   </aside>
   <div className="mapping-editor-pane" aria-label="선택한 서비스 설정">
    {showPools?renderPools:config.mappings[selected]?renderEditor(config.mappings[selected],selected):<div className="empty-state"><strong>첫 서비스를 추가하세요</strong><p>브라우저로 사용하는 서비스는 웹 서비스, 모델 클라이언트가 호출할 LLM 서버는 로컬 LLM 서비스로 추가합니다.</p><div className="mapping-empty-actions"><button disabled={busy} onClick={()=>onAdd('web')}>웹 서비스 추가</button><button disabled={busy} className="button-secondary" onClick={()=>onAdd('api')}>로컬 LLM 서비스 추가</button></div></div>}
   </div>
  </div>
 </div>;
}
