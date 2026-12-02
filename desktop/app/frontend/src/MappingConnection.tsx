import {useState} from 'react';
import type {Config,Mapping} from './configTypes';
import {assignServicePorts} from './servicePorts';
import {mappingAccessURL,mappingMethod} from './mappingPresentation';
import {ServicePortSettings} from './ServicePortSettings';
import {ServiceHTTPS} from './ServiceHTTPS';
import {WebHostOptions} from './WebHostOptions';

type Props={config:Config;mapping:Mapping;index:number;disabled:boolean;portErrors:string[];hostError?:string;onChange:(mapping:Mapping)=>void};
export function MappingConnection({config,mapping:m,index,disabled,portErrors,hostError,onChange}:Props){
 const [error,setError]=useState('');
 const method=mappingMethod(m);
 const select=(next:'shared'|'port'|'host')=>{
  if(next===method)return;setError('');
  if(next==='shared'){onChange({...m,lan_web_port:undefined,https:undefined,public_host:undefined});return;}
  if(next==='host'){
   const stem=(m.prefix.split('/').filter(Boolean).at(-1)||'service').toLowerCase().replace(/[^a-z0-9-]/g,'-').replace(/^-+|-+$/g,'')||'service';
   onChange({...m,lan_web_port:undefined,https:undefined,public_host:m.public_host||`${stem}.localhost`});return;
  }
  try{onChange(assignServicePorts(config.listen||'127.0.0.1:4040',config.mappings,index)[index]);}catch(e){setError(e instanceof Error?e.message:String(e));}
 };
 const url=mappingAccessURL(config,m);
 return <div className="mapping-connection">
  <h4>접속 방식</h4>
  <div className="mapping-methods" role="group" aria-label="웹 서비스 접속 방식">
   {([{value:'shared',label:'공유 주소'},{value:'port',label:'전용 포트'},{value:'host',label:'전용 호스트'}] as const).map(item=><button type="button" key={item.value} aria-pressed={method===item.value} disabled={disabled||(item.value==='port'&&(!config.lan_http||!!config.private))} onClick={()=>select(item.value)}>{item.label}</button>)}
  </div>
  <p className="field-help">{method==='shared'?'대표 포트의 공개 경로로 접속합니다. 하위 경로에서 정상 동작하는 웹앱에 사용하세요.':method==='port'?'이 웹앱이 루트 경로를 사용할 수 있도록 전용 포트로 접속합니다. 포트가 달라도 같은 IP의 쿠키는 공유될 수 있습니다.':'서비스별 이름으로 접속합니다. 접속 PC의 DNS 또는 hosts 설정이 필요하며 .localhost는 해당 PC 자신을 가리킵니다.'}</p>
  {!config.lan_http&&!config.private&&<p className="field-help">전용 포트는 공통 수신 설정에서 사설망 접속을 허용한 뒤 선택할 수 있습니다.</p>}
  {method==='port'&&<><ServicePortSettings config={config} mapping={m} index={index} errors={portErrors} onChange={onChange}/><ServiceHTTPS config={config} mapping={m} index={index} disabled={disabled} onChange={onChange}/></>}
  {method==='host'&&<WebHostOptions mapping={m} index={index} gatewayListen={config.listen||'127.0.0.1:4040'} gatewayHTTPS={!!config.private} publicOrigin={config.private?.public_origin} error={hostError} onChange={onChange}/>}
  {error&&<p className="mapping-field-error" role="alert">{error}</p>}
  {url&&<div className="mapping-access"><span>사용자가 접속할 주소 <small>저장·적용 후 사용</small></span><code>{url}</code></div>}
 </div>;
}
