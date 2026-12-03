import {useEffect,useMemo,useState} from 'react';
import {Call} from '@wailsio/runtime';
import {groupUsage,networkStorageKey,normalizeNetwork,readNetworks,isUsageService,usageAxisMaximum,usageColors,usageServiceLabel,usageRange,usageTotals} from './usageHistory';
import type {NetworkGroup,Unit,UsageHour} from './usageHistory';
import './monitoring-history.css';
type Status={enabled:boolean;dropped:number;error?:string;path?:string};
type Result={hours:UsageHour[];status:Status};
const cleanError=(e:unknown)=>String(e).replace(/^(RuntimeError|Error):\s*/,'');
const timeLabel=(hour:string,unit:Unit)=>unit==='day'?hour.slice(11,13)+'시':hour.slice(5,10).replace('-','/');
function UsageChart({hours,services,unit,label,colors}:{hours:UsageHour[];services:string[];unit:Unit;label:(s:string)=>string;colors:Record<string,string>}){
 const [hover,setHover]=useState<number|null>(null);
 useEffect(()=>setHover(null),[hours,services]);
 const width=840,height=260,left=48,right=18,top=20,bottom=32,w=width-left-right,h=height-top-bottom;
 const maximum=hours.reduce((max,hour)=>services.reduce((m,s)=>Math.max(m,hour.services[s]||0),max),1);
 const max=usageAxisMaximum(maximum);
 const x=(i:number)=>left+i*w/Math.max(1,hours.length-1),y=(n:number)=>top+h-n*h/max;
 const active=hover==null?null:hours[hover];
 return <div className="usage-chart-wrap" onMouseLeave={()=>setHover(null)}><svg className="history-chart" viewBox={`0 0 ${width} ${height}`} role="group" aria-label="서비스별 사용량">
 <title>서비스별 사용량</title>
 {[0,.25,.5,.75,1].map(v=><g key={v}><line x1={left} x2={width-right} y1={y(max*v)} y2={y(max*v)} className={v===0?'usage-baseline':'usage-grid'}/><text x={left-12} y={y(max*v)+4} textAnchor="end">{(max*v).toLocaleString()}</text></g>)}
 {services.map(s=><g key={s}><polyline points={hours.map((hour,i)=>`${x(i)},${y(hour.services[s]||0)}`).join(' ')} fill="none" stroke={colors[s]} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" vectorEffect="non-scaling-stroke"/>{hours.map((hour,i)=>hour.services[s]>0?<circle key={hour.hour} cx={x(i)} cy={y(hour.services[s])} r={2.5} fill={colors[s]} stroke="white" strokeWidth={1.2}/>:null)}</g>)}
 {hours.map((hour,i)=>{const step=w/Math.max(1,hours.length-1);return <g key={hour.hour}>
 {(i===0||i===hours.length-1||i%Math.max(1,Math.ceil(hours.length/6))===0)&&<text x={x(i)} y={height-7} textAnchor="middle">{timeLabel(hour.hour,unit)}</text>}
 <rect x={Math.max(left,x(i)-step/2)} y={top} width={Math.min(width-right,x(i)+step/2)-Math.max(left,x(i)-step/2)} height={h} fill="transparent" tabIndex={0} role="button" aria-label={`${timeLabel(hour.hour,unit)} · ${services.map(s=>`${label(s)} ${(hour.services[s]||0).toLocaleString()}건`).join(' · ')}`} onMouseEnter={()=>setHover(i)} onFocus={()=>setHover(i)} onBlur={()=>setHover(null)} onClick={()=>setHover(i)} onKeyDown={e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();setHover(i);}}}/>
 </g>;})}
 {active&&hover!=null&&<g pointerEvents="none"><line x1={x(hover)} x2={x(hover)} y1={top} y2={top+h} stroke="#c4cdd1" strokeDasharray="3 4"/>{services.map(s=><circle key={s} cx={x(hover)} cy={y(active.services[s]||0)} r={4} fill={colors[s]} stroke="white" strokeWidth={2}/>)}</g>}
 </svg>{active&&hover!=null&&<div className={`usage-tooltip ${hover<hours.length/2?'at-right':'at-left'}`} aria-live="polite"><strong>{timeLabel(active.hour,unit)} <small>UTC</small></strong>{services.map(s=><span key={s}><i style={{background:colors[s]}}/><span>{label(s)}</span><b>{(active.services[s]||0).toLocaleString()}<small>건</small></b></span>)}</div>}</div>;
}
export function MonitoringHistory(){
 const [unit,setUnit]=useState<Unit>('day'),[date,setDate]=useState(()=>new Date().toISOString().slice(0,10)),[data,setData]=useState<Result|null>(null),[error,setError]=useState(''),[loading,setLoading]=useState(false),[opening,setOpening]=useState(false),[revision,setRevision]=useState(0);
 const [networks,setNetworks]=useState<NetworkGroup[]>(()=>{try{return readNetworks(localStorage.getItem(networkStorageKey));}catch{return [];}}),[network,setNetwork]=useState(''),[networkName,setNetworkName]=useState(''),[cidr,setCidr]=useState(''),[networkError,setNetworkError]=useState('');
 const [hidden,setHidden]=useState<Set<string>>(()=>new Set()),[names,setNames]=useState<Record<string,string>>({});
 const range=useMemo(()=>usageRange(date,unit),[unit,date]);
 useEffect(()=>{let live=true;Call.ByName('main.Service.Saved').then(v=>{if(live)setNames(Object.fromEntries(((v as {mappings?:{prefix:string;name?:string}[]}).mappings||[]).map(m=>[m.prefix,m.name?.trim()||m.prefix])));}).catch(()=>{});return()=>{live=false;};},[]);
 useEffect(()=>{setData(null);setError('');if(!range){setLoading(false);return;}let live=true;setLoading(true);Call.ByName('main.Service.UsageHistory',{...range,network}).then(v=>{if(live)setData(v as Result);}).catch(e=>{if(live)setError(cleanError(e));}).finally(()=>{if(live)setLoading(false);});return()=>{live=false;};},[range,network,revision]);
 const totals=useMemo(()=>usageTotals(data?.hours||[]),[data]);
 const visible=useMemo(()=>totals.filter(([s])=>!hidden.has(s)),[totals,hidden]);
 const services=useMemo(()=>visible.map(([s])=>s),[visible]);
 const grouped=useMemo(()=>groupUsage(data?.hours||[],unit),[data,unit]);
 const total=visible.reduce((n,[,count])=>n+count,0),used=visible.filter(([s])=>isUsageService(s)),top=used[0];
 const colors=useMemo(()=>usageColors([...Object.keys(names),...totals.map(([s])=>s)]),[names,totals]);
 const label=(s:string)=>usageServiceLabel(s,names[s]);
 const toggle=(service:string)=>setHidden(old=>{const next=new Set(old);if(next.has(service))next.delete(service);else next.add(service);return next;});
 const saveNetworks=(next:NetworkGroup[])=>{try{localStorage.setItem(networkStorageKey,JSON.stringify(next));setNetworks(next);setNetworkError('');return true;}catch{setNetworkError('대역 설정을 저장하지 못했습니다. 앱의 저장 공간을 확인하세요.');return false;}};
 const addNetwork=()=>{const normalized=normalizeNetwork(cidr);if(!networkName.trim()||!normalized){setNetworkError('이름과 IPv4 대역을 입력하세요. 예: 사무실 · 192.168.10.0/24');return;}if(networks.some(n=>n.cidr===normalized)){setNetworkError('이미 등록된 네트워크 대역입니다.');return;}if(networks.length>=32){setNetworkError('네트워크 대역은 최대 32개까지 등록할 수 있습니다.');return;}if(saveNetworks([...networks,{name:networkName.trim().slice(0,40),cidr:normalized}])){setNetwork(normalized);setNetworkName('');setCidr('');}};
 const removeNetwork=(value:string)=>{if(saveNetworks(networks.filter(n=>n.cidr!==value))&&network===value)setNetwork('');};
 const openFolder=async()=>{setOpening(true);try{await Call.ByName('main.Service.OpenHistoryFolder');}catch(e){setError(cleanError(e));}finally{setOpening(false);}};
 return <div className="monitor-panel history-panel"><div className="monitor-panel-heading"><div><h3>사용량</h3><p>서비스별 이용 현황을 확인하세요.</p></div><button type="button" className="button-secondary" disabled={loading||!range} onClick={()=>setRevision(v=>v+1)}>새로고침</button></div>
 <div className="monitor-toolbar usage-filters"><label>기간<select value={unit} onChange={e=>setUnit(e.target.value as Unit)}><option value="day">일</option><option value="week">주</option><option value="month">월</option></select></label><label>날짜<input type="date" value={date} onChange={e=>setDate(e.target.value)}/></label><label>네트워크<select value={network} onChange={e=>setNetwork(e.target.value)}><option value="">전체 네트워크</option>{networks.map(n=><option key={n.cidr} value={n.cidr}>{n.name} · {n.cidr}</option>)}</select></label></div>
 <details className="usage-network-settings"><summary>네트워크 대역 관리{networks.length>0?` · ${networks.length}개`:''}</summary><p className="field-help">직접 연결한 IP로 구분합니다. 프록시·NAT 뒤의 요청은 같은 주소로 보일 수 있습니다. 조회용 설정이며 접속 허용 정책을 변경하지 않습니다.</p>
 <form className="usage-network-form" onSubmit={e=>{e.preventDefault();addNetwork();}}><label>대역 이름<input value={networkName} onChange={e=>setNetworkName(e.target.value)} placeholder="사무실" maxLength={40} required/></label><label>IPv4 대역<input value={cidr} onChange={e=>setCidr(e.target.value)} placeholder="192.168.10.0/24" maxLength={32} required/></label><button type="submit">대역 추가</button></form>
 {networkError&&<p className="error" role="alert">{networkError}</p>}
 <div className="usage-network-list">{networks.map(n=><div key={n.cidr}><span><strong>{n.name}</strong> <code>{n.cidr}</code></span><button type="button" className="text-button" aria-label={`${n.name} 대역 삭제`} onClick={()=>removeNetwork(n.cidr)}>삭제</button></div>)}</div></details>
 {!range&&<p role="alert" className="error">조회할 날짜를 선택하세요.</p>}{loading&&<p role="status">사용량을 불러오는 중입니다.</p>}{error&&<p className="error" role="alert">{error}</p>}
 {data&&!loading&&<><div className="history-metrics"><div><span>{visible.length!==totals.length?'선택 요청':'전체 요청'}</span><strong>{total.toLocaleString()}<small>건</small></strong></div><div><span>사용 서비스</span><strong>{used.length}<small>개</small></strong></div><div><span>최다 사용</span><strong className="usage-top-service" title={top?`${label(top[0])} · ${top[0]}`:undefined}>{top?label(top[0]):'—'}</strong><small className="usage-top-count">{top?`${top[1].toLocaleString()}건`: '기록 없음'}</small></div></div>
 <div className="history-chart-heading"><div><h3>사용 추이</h3><p>{network?networks.find(n=>n.cidr===network)?.name:'전체 네트워크'}<span>·</span>{unit==='day'?'시간별':'일별'}<span>·</span>UTC</p></div><div className="usage-selection-actions"><button type="button" onClick={()=>setHidden(new Set())}>전체</button><span>/</span><button type="button" onClick={()=>setHidden(new Set(totals.map(([s])=>s)))}>해제</button></div></div>
 <div className="usage-service-toggles" role="group" aria-label="그래프에 표시할 서비스">{totals.map(([s,count])=><button key={s} type="button" aria-pressed={!hidden.has(s)} title={`${label(s)} · ${count.toLocaleString()}건${s?` · ${s}`:''}`} onClick={()=>toggle(s)}><i style={{background:colors[s]}}/><span>{label(s)}</span></button>)}</div>
 {totals.length===0?<p className="history-empty">이 기간에 저장된 요청이 없습니다.</p>:services.length===0?<p className="history-empty">표시할 서비스를 선택하세요.</p>:<UsageChart hours={grouped} services={services} unit={unit} label={label} colors={colors}/>}
 <div className="usage-chart-footer"><span>단위: 요청 수</span><details className="usage-about"><summary>집계 안내</summary><p>서비스 버튼은 표시만 변경하며 실행·수집은 유지됩니다. 요청 수에는 이미지·CSS·API 호출이 포함되어 방문·대화 횟수와 다릅니다. 기록이 없는 구간의 수집 여부는 확인할 수 없습니다. 그래프는 마우스 또는 Tab 키로 조회할 수 있습니다.</p></details></div>
 <div className="history-file"><div><strong>상세 기록</strong><p>개별 요청은 로그에서 확인하세요.</p></div><button type="button" className="button-secondary" title={data.status.path} disabled={!data.status.enabled||opening} onClick={()=>void openFolder()}>{opening?'여는 중…':'로그 폴더 열기'}<span aria-hidden="true"> ↗</span></button></div>
 {(data.status.error||data.status.dropped>0)&&<p className="monitor-warning" role="alert">저장 누락 {data.status.dropped}건{data.status.error?` · ${data.status.error}`:''}</p>}</>}
 </div>;
}
