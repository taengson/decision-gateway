import type {Config,Mapping} from './configTypes';
export function mappingLabel(m:Mapping,index:number):string{return m.name?.trim()||m.prefix.split('/').filter(Boolean).at(-1)||`새 ${m.type==='api'?'로컬 LLM':'웹'} 서비스 ${index+1}`;}
export function mappingMethod(m:Mapping):'shared'|'port'|'host'{return m.lan_web_port?'port':m.public_host?'host':'shared';}
export function mappingSummary(m:Mapping):string{
 if(m.type==='api')return `공유 경로 · ${m.api_key_vault_ref||m.api_key_file||m.api_key_ref?'API 키 연결':'API 키 없음'}`;
 const method=mappingMethod(m);return [method==='port'?`전용 포트 ${m.lan_web_port}`:method==='host'?'전용 호스트':'공유 주소',m.https?'HTTPS':method==='port'?'HTTP':undefined,m.rewrite_origin?'출처 호환':undefined,m.web_root?'기본 웹앱':undefined].filter(Boolean).join(' · ');
}
export function mappingAccessURL(c:Config,m:Mapping):string{
 let origin:string;try{origin=c.private?.public_origin||`http://${c.listen||'127.0.0.1:4040'}`;new URL(origin);}catch{return '';}
 if(m.type==='api')return origin.replace(/\/$/,'')+m.prefix;
 if(m.lan_web_port){const u=new URL(origin);u.protocol=m.https?'https:':'http:';u.port=String(m.lan_web_port);u.pathname=m.entry_path||'/';return u.href;}
 if(m.public_host){const u=new URL(origin);u.hostname=m.public_host;u.pathname=m.entry_path||'/';return u.href;}
 return origin.replace(/\/$/,'')+m.prefix;
}

export function createMapping(mappings:Mapping[],type:'web'|'api'):Mapping{
 const namespace=type==='web'?'web':'api';
 const conflicts=(path:string)=>mappings.some(m=>m.prefix&&m.prefix!=='/'&&(m.prefix===path||m.prefix.startsWith(path+'/')||path.startsWith(m.prefix+'/')));
 for(let i=1;;i++){
  for(const prefix of [`/${namespace}/service-${i}`,`/${namespace}-service-${i}`]){
   if(!conflicts(prefix))return {type,prefix,target_url:''};
  }
 }
}
