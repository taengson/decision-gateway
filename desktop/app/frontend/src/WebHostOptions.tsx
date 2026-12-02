import {useEffect,useRef,useState} from 'react';
import {Call} from '@wailsio/runtime';
import type {Mapping} from './configTypes';

type Props={mapping:Mapping;index:number;gatewayListen:string;gatewayHTTPS:boolean;publicOrigin?:string;error?:string;onChange:(m:Mapping)=>void};
type HostResult={state:string;message:string;url:string;checked_at:string};
export function WebHostOptions({mapping:m,index,gatewayListen,gatewayHTTPS,publicOrigin,error,onChange}:Props) {
 let port='4040';try{port=publicOrigin?new URL(publicOrigin).port||'443':new URL(`http://${gatewayListen||'127.0.0.1:4040'}`).port||'80';}catch{}
 const https=gatewayHTTPS,host=m.public_host??'';
 const signature=JSON.stringify({host,port,https,listen:gatewayListen,prefix:m.prefix,target_url:m.target_url,entry_path:m.entry_path,web_root:!!m.web_root,active:m.active??true});const latest=useRef(signature);latest.current=signature;
 const [pending,setPending]=useState(false),[result,setResult]=useState<{signature:string;value:HostResult}|null>(null);
 const mounted=useRef(true);useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;};},[]);
 const check=async()=>{const snapshot=signature;setPending(true);try{const value=await Call.ByName('main.Service.CheckWebHost',{host,prefix:m.prefix,port,https,listen:gatewayListen,target_url:m.target_url,entry_path:m.entry_path??'',web_root:!!m.web_root,active:m.active}) as HostResult;if(mounted.current&&latest.current===snapshot)setResult({signature:snapshot,value});}catch{if(mounted.current&&latest.current===snapshot)setResult({signature:snapshot,value:{state:'error',message:'이름 확인 결과를 읽지 못했습니다.',url:'',checked_at:''}});}finally{if(mounted.current)setPending(false);}};
 let suggested=(m.prefix.split('/').filter(Boolean).at(-1)??`service-${index+1}`).toLowerCase().replace(/[^a-z0-9-]/g,'-').replace(/^-+|-+$/g,'');if(!suggested)suggested=`service-${index+1}`;
 let suffix='localhost';try{if(publicOrigin)suffix=new URL(publicOrigin).hostname;}catch{}
 const url=host?`${https?'https':'http'}://${host}:${port}/`:'';
 return <div className="web-host-settings"><label>전용 Gateway 호스트명 <span className="optional-label">선택</span><input id={`mapping-host-${index}`} value={host} placeholder="예: jira.localhost" aria-invalid={!!error} aria-describedby={error?`mapping-host-error-${index}`:undefined} onChange={e=>onChange({...m,public_host:e.target.value})}/>{error&&<span className="mapping-field-error" role="alert" id={`mapping-host-error-${index}`}>{error}</span>}</label>
 <p className="field-help">서비스마다 다른 Gateway 이름으로 접속하면 각 웹앱이 자기 루트 / 를 사용합니다. 대상 서버의 호스트명이 아니라 Gateway에 연결할 이름입니다.</p>
 {!host&&<button type="button" className="text-button" onClick={()=>onChange({...m,public_host:`${suggested}.${suffix}`})}>전용 호스트명 제안: {suggested}.{suffix}</button>}
 {host&&m.https&&<p className="field-help">HTTPS 접속을 사용하는 서비스입니다. 위에 표시된 IP와 전용 포트의 HTTPS 접속 주소를 사용하세요.</p>}
 {host&&!m.https&&<><div className="web-host-address"><strong>전용 접속 주소</strong><code>{url}</code><button type="button" className="button-secondary" disabled={pending} onClick={()=>void check()}>{pending?'확인 중…':'이름·Gateway 확인'}</button></div><p className="field-help">{host.toLowerCase().endsWith('.localhost')?'이 PC용 .localhost 주소입니다. 브라우저가 이 이름을 처리하지 못하면 로컬 hosts에 등록해야 합니다. 다른 PC에서 접속하려면 Gateway를 가리키는 별도 DNS 이름을 사용하세요.':'이름이 Gateway 주소로 해석되도록 클라이언트의 DNS 또는 hosts 설정이 필요합니다.'}{https&&' Gateway 인증서에도 이 호스트명이 포함되어야 합니다.'}</p>
 {result&&<p className={`host-check-message ${result.value.state==='ready'?'ready':''}`} role="status">{result.signature!==signature?'입력값이 변경되었습니다. 이름 확인을 다시 실행하세요.':result.value.message}</p>}
 {result?.value.state==='ready'&&result.signature===signature&&<a className="text-button" href={result.value.url} target="_blank" rel="noreferrer">전용 주소 열기 →</a>}
 <p className="field-help">{m.lan_web_port?'서비스 포트를 사용 중이면 공개 경로 접속은 포트 주소로 이동합니다.':'저장·적용 후 기존 공개 경로의 GET/HEAD 접속은 전용 주소로 이동합니다.'} 기존 로그인 세션은 새 주소에서 다시 확인해야 합니다.</p></>}
 </div>;
}
