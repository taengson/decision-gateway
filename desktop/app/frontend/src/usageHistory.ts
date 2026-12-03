export type UsageHour={hour:string;services:Record<string,number>};
export type NetworkGroup={name:string;cidr:string};
export type Unit='day'|'week'|'month';
export const networkStorageKey='decision-gateway.usage-networks.v1';
export function normalizeNetwork(value:string):string|null {
 const match=/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/.exec(value.trim());
 if(!match)return null;
 const parts=match.slice(1,5).map(Number),bits=Number(match[5]);
 if(parts.some(n=>n>255)||bits>32)return null;
 const address=parts.reduce((n,v)=>n*256+v,0),size=2**(32-bits),base=Math.floor(address/size)*size;
 return `${[24,16,8,0].map(shift=>Math.floor(base/2**shift)%256).join('.')}/${bits}`;
}
export function readNetworks(raw:string|null):NetworkGroup[]{
 try{const value:unknown=JSON.parse(raw||'[]');if(!Array.isArray(value))return [];const seen=new Set<string>();return value.flatMap(item=>{if(!item||typeof item.name!=='string'||typeof item.cidr!=='string')return [];const cidr=normalizeNetwork(item.cidr),name=item.name.trim().slice(0,40);if(!cidr||!name||seen.has(cidr))return [];seen.add(cidr);return [{name,cidr}];}).slice(0,32);}catch{return [];}
}
export function usageRange(date:string,unit:Unit){
 if(!/^\d{4}-\d{2}-\d{2}$/.test(date))return null;
 const base=new Date(date+'T00:00:00Z');if(Number.isNaN(base.valueOf())||base.toISOString().slice(0,10)!==date)return null;
 let end:Date;
 if(unit==='week'){base.setUTCDate(base.getUTCDate()-((base.getUTCDay()+6)%7));end=new Date(base);end.setUTCDate(end.getUTCDate()+7);}
 else if(unit==='month'){base.setUTCDate(1);end=new Date(base);end.setUTCMonth(end.getUTCMonth()+1);}
 else{end=new Date(base);end.setUTCDate(end.getUTCDate()+1);}
 return {start:base.toISOString(),hours:(end.valueOf()-base.valueOf())/3600000};
}
export function groupUsage(hours:UsageHour[],unit:Unit):UsageHour[]{
 if(unit==='day')return hours;
 const days=new Map<string,UsageHour>();
 for(const hour of hours){const key=hour.hour.slice(0,10);let day=days.get(key);if(!day){day={hour:key+'T00:00:00Z',services:{}};days.set(key,day);}for(const [service,count]of Object.entries(hour.services))day.services[service]=(day.services[service]||0)+count;}
 return [...days.values()];
}
export function usageTotals(hours:UsageHour[]){
 const totals=new Map<string,number>();for(const hour of hours)for(const [service,count]of Object.entries(hour.services))totals.set(service,(totals.get(service)||0)+count);
 return [...totals].filter(([,count])=>count>0).sort((a,b)=>b[1]-a[1]||a[0].localeCompare(b[0]));
}
const colors=['#397b63','#527fbe','#ad6c42','#8862ad','#ad5473','#43868b','#79823a','#6c7590'];
export function serviceColor(service:string){let hash=0;for(const c of service)hash=(Math.imul(hash,31)+c.charCodeAt(0))>>>0;return colors[hash%colors.length];}

const serviceNames:Record<string,string>={confluence:'Confluence',groupware:'그룹웨어',mail:'메일',openwebui:'Open WebUI',webui:'Open WebUI',jira:'Jira',mybee:'myBee',qwen:'Qwen'};
export function isUsageService(service:string){return !!service&&service!=='Gateway / 서비스 미지정';}
export function usageServiceLabel(service:string,name?:string){
 if(!isUsageService(service))return '미지정';
 const custom=name?.trim();if(custom&&custom!==service)return custom;
 const leaf=service.split('/').filter(Boolean).at(-1)||service;
 return serviceNames[leaf.toLowerCase()]||leaf;
}
// Resolve palette collisions over the complete catalog, including hidden series.
export function usageColors(services:string[]){
 const result:Record<string,string>={},used=new Set<string>();
 for(const service of [...new Set(services)].sort()){
  let index=colors.indexOf(serviceColor(service));
  for(let n=0;n<colors.length&&used.has(colors[index]);n++)index=(index+1)%colors.length;
  result[service]=colors[index];used.add(colors[index]);
 }
 return result;
}
export function usageAxisMaximum(value:number){
 if(value<=4)return 4;
 const scale=10**Math.floor(Math.log10(value/4));
 return Math.ceil(value/4/scale)*scale*4;
}
