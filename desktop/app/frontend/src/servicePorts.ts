import type {Mapping} from './configTypes';

// Reserve configured ports, including inactive mappings, and never renumber them.
export function assignServicePorts(listen:string,mappings:Mapping[],index?:number):Mapping[] {
 let base:number;
 try{base=Number(new URL(`http://${listen}`).port||80);}catch{throw new Error('수신 주소와 포트를 확인하세요.');}
 if(!Number.isInteger(base)||base<1||base>65535)throw new Error('수신 주소와 포트를 확인하세요.');
 const used=new Set(mappings.map(m=>m.lan_web_port).filter((p):p is number=>!!p));used.add(base);
 let port=base+1;
 return mappings.map((m,i)=>{
  if(m.type==='api'||m.lan_web_port||(index!==undefined&&index!==i))return m;
  while(port<=65535&&used.has(port))port++;
  if(port>65535)throw new Error('사용할 포트가 부족합니다. 수신 포트를 확인하세요.');
  used.add(port);
  return {...m,lan_web_port:port++};
 });
}

// A non-root URL can be an entry page rather than the upstream's resource base.
// Offer this as an explicit edit; subpath deployments must retain their base.
export function entryPageProposal(mapping:Mapping):{target_url:string;entry_path:string}|null {
 try{
  const u=new URL(mapping.target_url);
  if(mapping.type!=='api'&&!mapping.entry_path&&/^https?:$/.test(u.protocol)&&u.pathname!=='/'&&!u.search&&!u.hash&&!u.username&&!u.password)
   return {target_url:u.origin,entry_path:u.pathname};
 }catch{}
 return null;
}
