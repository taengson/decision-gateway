import {useEffect,useState} from 'react';
import type {Mapping} from './configTypes';
import {MappingCheck} from './MappingCheck';
import {entryPageProposal} from './servicePorts';

type Props={mapping:Mapping;rootOwner?:{prefix:string;index:number};gatewayHTTPS:boolean;disabled:boolean;onChange:(m:Mapping)=>void;onShowOwner:(index:number)=>void;entryError?:string;index:number;gatewayListen:string;publicOrigin?:string;hostError?:string};
export function WebMappingOptions({mapping:m,rootOwner,gatewayHTTPS,disabled,onChange,onShowOwner,entryError,index}:Props){
 const [entryOpen,setEntryOpen]=useState(false);
 useEffect(()=>{if(entryError)setEntryOpen(true);},[entryError]);
 const proposal=entryPageProposal(m);
 return <>
  <details className="mapping-setting-section" open={entryOpen} onToggle={e=>setEntryOpen(e.currentTarget.open)}>
   <summary>시작 화면 <span>{m.entry_path||'서버 기본 화면'}</span></summary>
   <div><label>시작 페이지 <span className="optional-label">선택</span><input id={`mapping-entry-${index}`} placeholder="예: /VO00 또는 /frame_sk.jsp" value={m.entry_path??''} aria-invalid={!!entryError} onChange={e=>onChange({...m,entry_path:e.target.value})}/>{entryError&&<span className="mapping-field-error" role="alert">{entryError}</span>}</label><p className="field-help">처음 열 화면의 경로입니다. 이미지·CSS를 가져올 서버 기준 주소와 구분합니다.</p>
   {proposal&&<div className="entry-proposal"><strong>기준 주소에 화면 경로가 포함되어 있나요?</strong><p>서버: {proposal.target_url}<br/>시작 화면: {proposal.entry_path}</p><button type="button" className="button-secondary" onClick={()=>onChange({...m,...proposal})}>시작 페이지 분리</button><p className="field-help">이미지·CSS가 서버 루트 경로를 사용하면 분리하세요. 서비스 전체가 하위 경로에 설치된 경우 기존 기준 주소를 유지합니다.</p></div>}</div>
  </details>
  <details className="mapping-setting-section"><summary>로그인 호환 <span>{m.rewrite_origin?'출처 호환 사용 중':'기본'}</span></summary><div><label className="check-label"><input type="checkbox" checked={!!m.rewrite_origin} onChange={e=>onChange({...m,rewrite_origin:e.target.checked})}/> 로그인 요청 출처 호환</label><p className="field-help">직접 접속은 로그인되지만 Gateway에서는 출처 검사로 거부되는 경우 사용합니다. Gateway에서 보낸 요청의 Origin·Referer를 원본 서버에 맞춥니다.</p></div></details>
  <details className="mapping-setting-section"><summary>대표 주소의 기본 웹앱 <span>{m.web_root?'사용 중':'사용 안 함'}</span></summary><div><label>Gateway 기본 웹앱(루트)<select value={m.web_root?'on':'off'} onChange={e=>onChange({...m,web_root:e.target.value==='on'})}><option value="off">사용 안 함</option><option value="on" disabled={!m.web_root&&!!rootOwner}>사용</option></select></label><p className="field-help">대표 주소의 /에서 열 기본 서비스입니다. 한 서비스만 지정할 수 있으며 전용 포트를 쓰는 데 필수는 아닙니다.</p>{rootOwner&&!m.web_root&&<div className="root-occupied"><p><strong>{rootOwner.prefix}</strong>이(가) 기본 웹앱입니다.</p><button type="button" className="text-button" onClick={()=>onShowOwner(rootOwner.index)}>사용 중인 서비스 보기 →</button></div>}{m.active===false&&m.web_root&&<p className="field-help">비활성 상태에서도 기본 웹앱 선택은 예약됩니다.</p>}</div></details>
  <MappingCheck mapping={m} gatewayHTTPS={gatewayHTTPS||!!m.https} rootOwner={rootOwner?.prefix} disabled={disabled} onChooseRoot={()=>onChange({...m,web_root:true})}/>
 </>;
}
