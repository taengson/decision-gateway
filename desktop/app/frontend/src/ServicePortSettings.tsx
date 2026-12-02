import {useState} from 'react';
import type {Config,Mapping} from './configTypes';
import {assignServicePorts} from './servicePorts';

type Props={config:Config;mapping:Mapping;index:number;errors:string[];onChange:(m:Mapping)=>void};
export function ServicePortSettings({config,mapping:m,index,errors,onChange}:Props){
 const [error,setError]=useState('');
 const create=()=>{
  try{const next=assignServicePorts(config.listen??'127.0.0.1:4040',config.mappings,index);onChange(next[index]);setError('');}
  catch(e){setError(e instanceof Error?e.message:String(e));}
 };
 const change=(value:string)=>{
  const port=value===''?undefined:Number(value);
  onChange({...m,lan_web_port:port,...(!port?{https:undefined}:{})});setError('');
 };
 let host='';try{host=new URL(`http://${config.listen}`).hostname;}catch{}
 return <div className="service-port">
  <label>다른 PC용 포트<input id={`mapping-port-${index}`} type="number" min="1" max="65535" value={m.lan_web_port??''} placeholder="포트 번호 입력 또는 자동 생성" onChange={e=>change(e.target.value)}/></label>
  {m.lan_web_port?<><div className="service-port-address"><span>접속 주소</span><code>{m.https?'https':'http'}://{host}:{m.lan_web_port}/</code></div><button type="button" className="text-button" onClick={()=>change('')}>포트 사용 해제</button></>:<><p className="field-help">전용 호스트명 없이 서비스 포트를 만들 수 있습니다. 저장·적용한 뒤 해당 포트 주소로 접속하세요.</p><button type="button" className="button-secondary" onClick={create}>서비스 포트 만들기</button></>}
  {[...errors,...(error?[error]:[])].map((message,i)=><span key={i} className="mapping-field-error" role="alert">{message}</span>)}
 </div>;
}
