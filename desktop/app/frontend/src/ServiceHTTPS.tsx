import {useEffect,useRef,useState} from 'react';
import {Call} from '@wailsio/runtime';
import type {Config,Mapping,ServiceTLS} from './configTypes';

type Props={config:Config;mapping:Mapping;index:number;disabled:boolean;onChange:(m:Mapping)=>void};
export function ServiceHTTPS({config,mapping:m,index,disabled,onChange}:Props) {
 const [pending,setPending]=useState(false),[error,setError]=useState('');
 const latest=useRef({config,m});latest.current={config,m};
 const alive=useRef(true);useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);
 const enable=async()=>{
  const snapshot=JSON.stringify({listen:config.listen,m});
  setPending(true);setError('');
  try {
   const https=await Call.ByName('main.Service.PrepareServiceHTTPS',config,index) as ServiceTLS;
   if(alive.current&&snapshot===JSON.stringify({listen:latest.current.config.listen,m:latest.current.m}))onChange({...latest.current.m,https});
  } catch(e){if(alive.current)setError(String(e).replace(/^RuntimeError:\s*/,''));}
  finally{if(alive.current)setPending(false);}
 };
 const update=(key:keyof ServiceTLS,value:string)=>onChange({...m,https:{...m.https!,[key]:value}});
 return <div className="service-https">
  <label className="check-label"><input type="checkbox" checked={!!m.https} disabled={disabled||pending} onChange={e=>{if(e.target.checked)void enable();else{setError('');onChange({...m,https:undefined});}}}/> HTTPS 접속 허용</label>
  <p className="field-help">{pending?'인증서를 준비하고 있습니다…':'이 서비스의 전용 포트를 HTTPS로 전환합니다. 저장·적용 후 표시된 HTTPS 주소로 접속하세요.'}</p>
  {error&&<p className="mapping-field-error" role="alert">{error}</p>}
  {m.https&&<>
   <p className="field-help">기존 인증서를 사용할 수 있으면 재사용하고, 없으면 자동 생성합니다. 사설 인증서를 쓰는 경우 각 접속 PC에서 인증기관을 신뢰하도록 설치해야 합니다.</p>
   {m.https.ca_file&&<p className="field-help">접속 PC에 설치할 인증기관 인증서: <code className="certificate-path">{m.https.ca_file}</code></p>}
   <details><summary>인증서 설정</summary><div className="form-grid">
    <label>인증서 파일<input value={m.https.cert_file} onChange={e=>update('cert_file',e.target.value)}/></label>
    <label>개인키 파일<input value={m.https.key_file} onChange={e=>update('key_file',e.target.value)}/></label>
    <label>인증기관 인증서 파일 · 선택<input value={m.https.ca_file??''} onChange={e=>update('ca_file',e.target.value)}/></label>
   </div><p className="field-help">다른 인증서를 사용하려면 Gateway 수신 IP를 포함하는 인증서와 해당 개인키의 파일 경로를 입력하세요.</p></details>
  </>}
 </div>;
}
