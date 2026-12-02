import {useEffect, useId, useRef, useState} from 'react';
import {Call} from '@wailsio/runtime';
import type {Mapping} from './configTypes';

type Finding={code:string;level:string;message:string};
type Result={checked_at:string;connection:string;http_status?:number;page:string;redirects:number;redirect_stop?:string;auth:string[];root_references:number;external_references:number;frames:number;scripts:boolean;limited:boolean;findings:Finding[];duration_ms:number};
type Props={mapping:Mapping;gatewayHTTPS:boolean;rootOwner?:string;disabled:boolean;onChooseRoot:()=>void};
const call=<T,>(method:string,...args:unknown[]):Promise<T>=>Call.ByName(`main.Service.${method}`,...args);
const connections:Record<string,string>={not_checked:'미검사',ok:'연결 성공',dns_failed:'DNS 확인 실패',tls_failed:'TLS 검증 실패',connect_failed:'연결 실패',connect_timeout:'연결 시간 초과',response_timeout:'응답 시간 초과',request_failed:'요청 실패',timeout:'시간 초과',cancelled:'취소됨'};
const pages:Record<string,string>={not_checked:'미검사',authentication_required:'인증 필요',access_denied:'접근 거부',not_found:'페이지 없음',server_response_error:'오류 응답',redirect_review:'주소 이동 확인 필요',response_received:'응답 수신'};

export function MappingCheck({mapping,gatewayHTTPS,rootOwner,disabled,onChooseRoot}:Props) {
 const componentID=useId().replace(/[^a-zA-Z0-9_-]/g,'');
 // Construct the RPC payload explicitly: opaque key references aren't needed.
 const input={target_url:mapping.target_url,entry_path:mapping.entry_path??'',type:mapping.type??'web',public_host:mapping.public_host??'',web_root:!!mapping.web_root,gateway_https:gatewayHTTPS};
 const signature=JSON.stringify({input,rootOwner,prefix:mapping.prefix});
 const latest=useRef(signature);latest.current=signature;
 const serial=useRef(0),request=useRef(''),alive=useRef(true);
 const [pending,setPending]=useState(false),[error,setError]=useState(''),[result,setResult]=useState<{value:Result;signature:string}|null>(null);
 const area=useRef<HTMLDivElement>(null);
 const cancel=()=>{const id=request.current;if(!id)return;request.current='';setPending(false);void call('CancelMappingCheck',id).catch(()=>{});};
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;const id=request.current;request.current='';if(id)void call('CancelMappingCheck',id).catch(()=>{});};},[]);
 useEffect(()=>{cancel();setError('');},[signature]);
 const run=async()=>{
  if(pending||disabled)return;
  const id=`mapping_${componentID}_${++serial.current}`,snapshot=signature;
  request.current=id;setPending(true);setError('');
  try {const value=await call<Result>('CheckMappingDraft',{id,input});if(alive.current&&request.current===id&&latest.current===snapshot){setResult({value,signature:snapshot});}}
  catch(e){if(alive.current&&request.current===id&&latest.current===snapshot)setError(String(e).replace(/^RuntimeError:\s*/,''));}
  finally {if(alive.current&&request.current===id){request.current='';setPending(false);}}
 };
 const stale=!!result&&result.signature!==signature;
 useEffect(()=>{if(error||result&&!stale){area.current?.scrollIntoView({behavior:'smooth',block:'nearest'});area.current?.focus({preventScroll:true});}},[error,result]);
 const r=result?.value,isAPI=mapping.type==='api';
 return <div className="mapping-check" ref={area} tabIndex={-1} aria-label="연결 및 웹 호환성 검사">
  <div className="mapping-check-actions"><button type="button" className="button-secondary" disabled={disabled||pending} onClick={()=>void run()}>{pending?'검사 중…':isAPI?'연결 검사':'연결·웹 호환성 검사'}</button>{pending&&<button type="button" className="text-button" onClick={cancel}>취소</button>}<span className="field-help">저장 전 입력값 · API 키 없이 검사</span></div>
  {error&&<p className="error" role="alert">{error}</p>}
  {r&&<div className={`mapping-check-result ${stale?'stale':''}`} aria-live="polite">
   <div className="mapping-check-heading"><strong>{stale?'설정이 변경되었습니다 · 재검사 필요':'검사 결과'}</strong><span>{new Date(r.checked_at).toLocaleTimeString()} · {r.duration_ms} ms</span></div>
   <div className="mapping-check-metrics"><div><span>접속</span><strong>{connections[r.connection]??'확인 불가'}</strong></div><div><span>페이지·인증</span><strong>{r.http_status?`${r.http_status} · ${pages[r.page]??'확인 필요'}`:isAPI?'API 응답 검사 안 함':'미검사'}</strong></div>{!isAPI&&<div><span>경로 호환</span><strong>{r.root_references?`루트 주소 참조 ${r.root_references}개`:'정적 분석만 제공'}</strong></div>}</div>
   {!!r.auth.length&&<p className="field-help">서버가 알린 인증 방식: {r.auth.join(', ')} · 로그인은 검사하지 않았습니다.</p>}
   {r.findings.map(f=><p key={f.code} className={`check-finding ${f.level}`}><span>{f.level==='warning'?'확인 필요':f.level==='error'?'오류':'안내'}</span>{f.message}</p>)}
   {!!r.redirects&&<p className="field-help">같은 출처의 주소 이동 {r.redirects}회 확인</p>}
   {!!r.root_references&&!mapping.web_root&&!mapping.public_host&&!mapping.lan_web_port&&<div className="mapping-check-advice"><strong>Gateway 기본 웹앱 설정 검토</strong>{rootOwner?<p>현재 {rootOwner}이(가) 루트를 사용 중입니다. 두 앱의 루트 요청을 동시에 구분할 수 없어 자동 전환하지 않습니다.</p>:<><p>기본 웹앱으로 선택할 수 있습니다. 정적 단서에 따른 제안이며 전체 사이트 동작을 보장하지 않습니다.</p><button type="button" disabled={disabled||stale||pending} onClick={onChooseRoot}>기본 웹앱으로 선택</button></>}</div>}
   {r.limited&&<p className="field-help">시간·용량 제한 또는 읽기 실패로 일부만 검사했습니다.</p>}
   <p className="field-help">편집 중 주소에 직접 접속한 비인증 검사입니다. 실행 중인 Gateway·저장 설정·보관함은 변경하지 않습니다.{stale?' 위 결과는 이전 입력값의 결과입니다.':''}</p>
  </div>}
 </div>;
}
