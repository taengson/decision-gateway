import {useEffect,useState} from 'react';
import {Call} from '@wailsio/runtime';
import './haproxy-web.css';

type WebService={name:string;listen:string;target:string;mode:string};
type View={running:boolean;services:WebService[]|null;error:string};
const call=<T,>(method:string,...args:unknown[])=>Call.ByName(`main.Service.${method}`,...args) as Promise<T>;
function accessURL(service:WebService){let path='/';try{if(service.target.includes('://')){const u=new URL(service.target);path=u.pathname+u.search;}}catch{/* 입력 검증은 저장 시 수행 */}return `http://${service.listen}${path}`;}

export function HAProxyPanel(){
 const [services,setServices]=useState<WebService[]>([]);
 const [saved,setSaved]=useState('[]');
 const [view,setView]=useState<View|null>(null);
 const [error,setError]=useState('');
 const [notice,setNotice]=useState('');
 const [busy,setBusy]=useState(false);
 const [loaded,setLoaded]=useState(false);
 const [selected,setSelected]=useState(0);
 const refresh=()=>call<View>('HAProxyStatus').then(setView).catch(()=>setError('HAProxy 상태를 읽지 못했습니다.'));
 useEffect(()=>{let active=true;void call<WebService[]>('LoadWebServices').then(value=>{if(active){const list=value||[];setServices(list);setSaved(JSON.stringify(list));setLoaded(true);}}).catch(e=>{if(active)setError(String(e));});void refresh();const id=setInterval(()=>void refresh(),1500);return()=>{active=false;clearInterval(id);};},[]);
 const update=(index:number,change:Partial<WebService>)=>setServices(current=>current.map((v,i)=>i===index?{...v,...change}:v));
 const save=async()=>{setBusy(true);setError('');setNotice('');try{await call('SaveWebServices',services);setSaved(JSON.stringify(services));setNotice(view?.running?'저장했습니다. 실행 중인 연결을 중지하고 다시 시작하면 반영됩니다.':'웹 서비스를 저장했습니다.');}catch(e){setError(String(e));}finally{setBusy(false);}};
 const start=async()=>{setBusy(true);setError('');setNotice('');try{await call('StartWebServices');await refresh();}catch(e){setError(String(e));}finally{setBusy(false);}};
 const stop=async()=>{setBusy(true);setError('');try{await call('StopHAProxy');await refresh();}catch(e){setError(String(e));}finally{setBusy(false);}};
 const dirty=JSON.stringify(services)!==saved;
 const pending=view?.running&&JSON.stringify(view.services||[])!==saved;
 return <section className="settings"><div className="page-heading"><div><h2>웹 서비스</h2><p>서비스를 등록하고 HAProxy로 각각의 포트에 연결합니다.</p></div><span className="edit-status">{view?.running?'HAProxy 실행 중':'HAProxy 중지'}</span></div>
 <div className="web-workspace"><aside className="web-list" aria-label="웹 서비스 목록"><div className="web-list-header"><strong>서비스 <span>{services.length}</span></strong><button className="button-secondary" disabled={busy||!loaded} onClick={()=>{setSelected(services.length);setServices(current=>[...current,{name:'',listen:`127.0.0.1:${18082+current.length}`,target:'',mode:'http'}]);}}>＋ 추가</button></div>
 {services.map((service,index)=><button type="button" key={index} className={`web-list-item${selected===index?' selected':''}`} aria-pressed={selected===index} onClick={()=>setSelected(index)}><strong>{service.name||`웹 서비스 ${index+1}`}</strong><span>{service.listen||'수신 주소 미입력'}</span></button>)}
 {!services.length&&<p className="field-help">등록된 서비스가 없습니다.</p>}</aside>
 <div className="web-detail">{services[selected]?(()=>{const service=services[selected],index=selected;return <div className="web-editor"><div className="web-editor-heading"><h3>{service.name||`웹 서비스 ${index+1}`}</h3><button className="button-danger" disabled={busy} onClick={()=>{setServices(current=>current.filter((_,i)=>i!==index));setSelected(Math.max(0,index-1));}}>서비스 삭제</button></div>
 <div className="web-editor-fields"><label>서비스 이름<input value={service.name} disabled={busy} onChange={e=>update(index,{name:e.target.value})}/></label>
 <label>수신 IP와 포트<input value={service.listen} disabled={busy} onChange={e=>update(index,{listen:e.target.value})} placeholder="127.0.0.1:18082"/></label>
 <label className="web-target">연결할 웹 주소 또는 서버 IP와 포트<input value={service.target} disabled={busy} onChange={e=>update(index,{target:e.target.value,...(/^https?:\/\//i.test(e.target.value)?{mode:'http'}:{})})} placeholder="https://example.com/path 또는 192.168.20.242:12200"/></label>
 <label className="web-target">전달 방식<select value={service.mode} disabled={busy} onChange={e=>update(index,{mode:e.target.value})}><option value="http">HTTP 웹 서비스 (HTTPS 서버 포함)</option><option value="tcp">TCP 통과 (IP와 포트)</option></select></label></div></div>;})():<div className="web-editor web-empty">서비스를 추가하고 연결할 주소를 입력하세요.</div>}</div></div>
 <div className="actions web-actions"><button disabled={busy||!loaded||!dirty} onClick={()=>void save()}>웹 설정 저장</button><button disabled={busy||!loaded||!!view?.running||dirty||!services.length} onClick={()=>void start()}>저장된 웹 서비스 시작</button><button className="button-secondary" disabled={busy||!view?.running} onClick={()=>void stop()}>웹 서비스 중지</button></div>
 {dirty&&<p role="status">변경한 설정을 저장한 후 시작할 수 있습니다.</p>}{pending&&<p role="status">저장된 설정과 실행 중인 연결이 다릅니다. 중지 후 다시 시작하세요.</p>}
 {(error||view?.error)&&<p role="alert">{error||view?.error}</p>}{notice&&<p role="status">{notice}</p>}
 {view?.running&&<div className="web-running"><strong>실행 중인 웹 연결</strong><div>{(view.services||[]).map((service,index)=><p key={index}><span>{service.name}</span> {service.mode==='http'?<a href={accessURL(service)} target="_blank" rel="noreferrer">{accessURL(service)}</a>:service.listen}</p>)}</div></div>}
 <p className="field-help">127.0.0.1은 이 컴퓨터에서만 접속합니다. HTTPS 서버의 인증서는 검증하지만 브라우저에서 HAProxy까지는 HTTP입니다. 로그인·쿠키·리다이렉트는 서비스별로 확인해야 합니다. 설정은 이 컴퓨터에 저장되며 앱을 종료하면 중계가 중지됩니다.</p></section>;
}
